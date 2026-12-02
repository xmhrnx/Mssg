// Package messenger is the app's engine: it owns the identity, the
// libp2p node and the store, and sends and receives messages, receipts,
// profiles, call signaling and files with contacts. Messages to offline
// contacts wait in an outbox and go out once both are online.
package messenger

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/p2p"
	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// InviteProtocol is the one protocol strangers may reach: redeeming an
// invite code.
const InviteProtocol = "/mssg/invite/1.0.0"

// Events receive what happens, on the service's goroutines.
type Events struct {
	ContactsChanged func()
	// Message reports a new or changed message.
	Message func(m store.Message)
	// MessageDeleted reports a message removed from this device.
	MessageDeleted func(peer, id string)
	Typing         func(peer string)
	// Call reports call signaling from one of a contact's devices.
	Call func(peer, device string, c wire.Call)
	// DevicesChanged reports a change to the account's devices or to
	// its profile, made on another device.
	DevicesChanged func()
	// Unlinked reports that another device removed this one from the
	// account.
	Unlinked func()
	// InviteRedeemed reports a contact who redeemed this device's code.
	InviteRedeemed func(c store.Contact)
	// Incoming reports a message from a contact, for notifications.
	Incoming func(c store.Contact, m store.Message)
	// RelayStatus reports a change in the mailbox connection.
	RelayStatus func()
	Logf        func(format string, args ...any)
}

// Options configure the service.
type Options struct {
	Store   *store.Store
	DataDir string
	// DHTServer makes this node serve the DHT (desktops).
	DHTServer bool
	Events    Events
	// Node overrides the libp2p configuration (tests).
	Node *p2p.Config
}

// Service is the running messenger.
type Service struct {
	st     *store.Store
	priv   crypto.PrivKey
	node   *p2p.Node
	ev     Events
	attDir string

	ctx    context.Context
	cancel context.CancelFunc

	mu sync.Mutex
	// acct is the account key, shared by the account's devices; priv is
	// this device's own. Before an account exists acct is nil.
	acct        crypto.PrivKey
	acctID      string
	ownDevices  store.DeviceList
	deviceIndex map[peer.ID]string // contacts' devices → their account
	ownIndex    map[peer.ID]bool   // this account's devices
	profile     store.Profile
	settings    store.Settings
	active      string // the open chat
	delivery    map[string]bool
	backoff     map[string]time.Time
	downloads   map[string]bool
	typingAt    map[string]time.Time

	kick    chan struct{}
	refresh chan struct{}
	reached []string // contacts reached since the presence loop last looked

	relayWake   chan struct{}
	relayStates map[string]RelayState
	closeOnce   sync.Once
	redeemMu    sync.Mutex
}

// New opens the identity (creating one on first run) and starts the node.
func New(ctx context.Context, opt Options) (*Service, error) {
	priv, err := loadIdentity(opt.Store)
	if err != nil {
		return nil, err
	}
	prof, err := opt.Store.Profile()
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	set, err := opt.Store.Settings()
	if err != nil {
		return nil, err
	}
	s := &Service{
		st:          opt.Store,
		ev:          opt.Events,
		attDir:      filepath.Join(opt.DataDir, "attachments"),
		profile:     prof,
		settings:    set,
		delivery:    map[string]bool{},
		backoff:     map[string]time.Time{},
		downloads:   map[string]bool{},
		typingAt:    map[string]time.Time{},
		kick:        make(chan struct{}, 1),
		refresh:     make(chan struct{}, 1),
		relayWake:   make(chan struct{}, 1),
		relayStates: map[string]RelayState{},
		priv:        priv,
	}
	if s.ev.Logf == nil {
		s.ev.Logf = func(string, ...any) {}
	}
	if err := os.MkdirAll(s.attDir, 0o700); err != nil {
		return nil, fmt.Errorf("attachments folder: %w", err)
	}
	cs, err := s.st.Contacts()
	if err != nil {
		return nil, err
	}
	cfg := p2p.Config{}
	if opt.Node != nil {
		cfg = *opt.Node
	}
	cfg.PrivateKey = priv
	cfg.Port = opt.Store.ListenPort()
	cfg.DHTServer = opt.DHTServer
	cfg.IsContact = s.isContact
	cfg.OnConnectedness = s.onConnectedness
	cfg.Logf = s.ev.Logf
	s.node, err = p2p.Start(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := s.loadAccount(); err != nil {
		s.node.Close()
		return nil, err
	}
	if s.HasAccount() {
		if err := s.ensureDeviceList(""); err != nil {
			s.node.Close()
			return nil, err
		}
	}
	s.refreshDeviceIndex()
	for _, c := range cs {
		if id, err := peer.Decode(c.PeerID); err == nil {
			s.node.AddAddrs(id, c.Addrs)
		}
		for _, d := range devicesOfContact(c) {
			s.restoreAddrs(d)
		}
	}
	for _, d := range s.siblings() {
		s.restoreAddrs(d)
	}
	if p := s.node.Port(); p != 0 && p != cfg.Port {
		if err := s.st.SaveListenPort(p); err != nil {
			s.ev.Logf("save port: %v", err)
		}
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	// Message streams check the sender themselves: a contact's newly
	// linked device proves itself with the account's device list.
	s.node.SetOpenHandler(wire.MsgProtocol, s.handleMsgStream)
	s.node.SetHandler(wire.FileProtocol, s.handleFileStream)
	s.node.SetOpenHandler(InviteProtocol, s.handleInviteStream)
	s.recoverOutbox()
	go s.outboxLoop()
	go s.presenceLoop()
	go s.relayLoop()
	return s, nil
}

func loadIdentity(st *store.Store) (crypto.PrivKey, error) {
	raw, err := st.Identity()
	if err == nil {
		return crypto.UnmarshalPrivateKey(raw)
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		return nil, err
	}
	raw, err = crypto.MarshalPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	return priv, st.SaveIdentity(raw)
}

// Close stops the service.
func (s *Service) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.cancel()
		err = s.node.Close()
	})
	return err
}

// ID is the account's permanent ID, what contacts know this user by;
// empty before the device has an account.
func (s *Service) ID() string { return s.AccountID() }

// Store exposes the database for reads.
func (s *Service) Store() *store.Store { return s.st }

// Profile returns this device's profile.
func (s *Service) Profile() store.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.profile
}

// Settings returns the current settings.
func (s *Service) Settings() store.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// SaveSettings stores new settings.
func (s *Service) SaveSettings(set store.Settings) error {
	if err := s.st.SaveSettings(set); err != nil {
		return err
	}
	s.mu.Lock()
	s.settings = set
	s.mu.Unlock()
	return nil
}

// SetProfile saves the profile and sends it to every contact.
func (s *Service) SetProfile(name string, avatar []byte) error {
	s.mu.Lock()
	p := store.Profile{Name: name, Avatar: avatar, Rev: time.Now().UnixMilli()}
	s.profile = p
	s.mu.Unlock()
	if err := s.st.SaveProfile(p); err != nil {
		return err
	}
	return s.broadcastProfile()
}

// broadcastProfile sends the profile, with this device's mailbox, to
// every confirmed contact.
func (s *Service) broadcastProfile() error {
	s.mu.Lock()
	s.profile.Rev = max(s.profile.Rev+1, time.Now().UnixMilli())
	p := s.profile
	s.mu.Unlock()
	if err := s.st.SaveProfile(p); err != nil {
		return err
	}
	cs, err := s.st.Contacts()
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.Confirmed {
			s.queue("profile:"+c.PeerID, c.PeerID, wire.Frame{Type: wire.TProfile, Profile: s.wireProfile()})
		}
	}
	s.syncSiblings("sync-profile", &wire.Sync{Profile: s.wireProfile(), Relays: s.Settings().Relays, SetRelays: true})
	return nil
}

func (s *Service) wireProfile() *wire.Profile {
	p := s.Profile()
	wp := &wire.Profile{Name: p.Name, Avatar: p.Avatar, Rev: p.Rev, Relays: s.ownRelays()}
	// Always the list, so contacts also learn when it shrinks to one.
	if l := s.OwnDevices(); len(l.Devices) > 0 {
		wp.Devices = &l
	}
	return wp
}

// isContact reports a device of a contact, or another device of this
// account: the peers allowed on the chat protocols.
func (s *Service) isContact(p peer.ID) bool {
	account, self := s.accountOf(p)
	return account != "" || self
}

func (s *Service) addContact(c store.Contact) error {
	if c.Devices != nil && !verifyDevices(c.PeerID, c.Devices) {
		c.Devices = nil
	}
	if err := s.st.PutContact(c); err != nil {
		return err
	}
	s.refreshDeviceIndex()
	// The connection may predate the contact (an invite redeemed over
	// it), so no connection event will say they're online.
	for _, d := range devicesOfContact(c) {
		if id, err := peer.Decode(d); err == nil && s.node != nil && s.node.Connected(id) {
			go s.onConnectedness(id, true)
		}
	}
	s.emitContacts()
	return nil
}

// syncContact sends a contact, as this device has it, to the account's
// other devices.
func (s *Service) syncContact(peerID string) {
	c, err := s.st.Contact(peerID)
	if err != nil {
		return
	}
	c.Unread, c.InviteToken = 0, ""
	s.syncSiblings("sync-contact:"+peerID, &wire.Sync{Peer: peerID, Contact: &c})
}

func (s *Service) onConnectedness(p peer.ID, online bool) {
	if !online {
		return
	}
	device := p.String()
	account, self := s.accountOf(p)
	if self || account != "" {
		if addrs := s.node.KnownAddrs(p); len(addrs) > 0 {
			s.st.SaveDeviceAddrs(device, addrs)
		}
	}
	if !self && account != "" {
		_, err := s.st.UpdateContact(account, func(c *store.Contact) {
			c.LastSeen = time.Now()
			if addrs := s.node.KnownAddrs(p); len(addrs) > 0 && device == account {
				c.Addrs = addrs
			}
		})
		if err != nil {
			s.ev.Logf("update contact: %v", err)
		}
	}
	s.mu.Lock()
	delete(s.backoff, device)
	s.mu.Unlock()
	s.Kick()
	go s.resumeDownloads(device)
}

// restoreAddrs gives the node a device's last known addresses.
func (s *Service) restoreAddrs(device string) {
	if id, err := peer.Decode(device); err == nil {
		if addrs := s.st.DeviceAddrs(device); len(addrs) > 0 {
			s.node.AddAddrs(id, addrs)
		}
	}
}

// Online reports whether any of a contact's devices is connected now.
func (s *Service) Online(peerID string) bool {
	for _, d := range s.devicesOf(peerID) {
		if s.deviceOnline(d) {
			return true
		}
	}
	return false
}

func (s *Service) deviceOnline(device string) bool {
	id, err := peer.Decode(device)
	return err == nil && s.node.Connected(id)
}

// Contacts returns all contacts.
func (s *Service) Contacts() ([]store.Contact, error) { return s.st.Contacts() }

// SetNickname sets what this user calls a contact; empty goes back to
// the name they chose.
func (s *Service) SetNickname(peerID, nickname string) error {
	_, err := s.st.UpdateContact(peerID, func(c *store.Contact) { c.Nickname = clip(strings.TrimSpace(nickname), 64) })
	if err == nil {
		s.emitContacts()
	}
	return err
}

// DeleteContact removes a contact, the conversation and its files, on
// every device of the account.
func (s *Service) DeleteContact(peerID string) error {
	if err := s.deleteContact(peerID); err != nil {
		return err
	}
	s.syncSiblings("sync-contact:"+peerID, &wire.Sync{Peer: peerID, Removed: true})
	return nil
}

func (s *Service) deleteContact(peerID string) error {
	devices := s.devicesOf(peerID)
	var files []string
	for before := uint64(0); ; {
		page, err := s.st.Messages(peerID, before, 500)
		if err != nil {
			return err
		}
		for _, m := range page {
			if m.Attachment != nil {
				files = append(files, m.ID)
			}
		}
		if len(page) < 500 {
			break
		}
		before = page[0].Seq
	}
	if err := s.st.DeleteContact(peerID); err != nil {
		return err
	}
	for _, id := range files {
		s.removeAttachment(id)
	}
	s.refreshDeviceIndex()
	for _, d := range devices {
		if id, err := peer.Decode(d); err == nil {
			for _, c := range s.node.Host.Network().ConnsToPeer(id) {
				c.Close()
			}
		}
	}
	s.emitContacts()
	return nil
}

// SetActiveChat tells the service which conversation is on screen, so
// its messages count as read as they arrive.
func (s *Service) SetActiveChat(peerID string) {
	s.mu.Lock()
	s.active = peerID
	s.mu.Unlock()
	if peerID != "" {
		go s.MarkRead(peerID) // database writes: off the caller's goroutine
	}
}

func (s *Service) emitContacts() {
	if s.ev.ContactsChanged != nil {
		s.ev.ContactsChanged()
	}
}

func (s *Service) emitMessage(m store.Message) {
	if s.ev.Message != nil {
		s.ev.Message(m)
	}
}

// Kick asks the outbox to try delivering now.
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}
