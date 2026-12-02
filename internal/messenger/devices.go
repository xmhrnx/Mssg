package messenger

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/store"
)

// An account is a key; each device has a key of its own, and the
// account signs the list of its devices. Contacts send to every device
// on the list. The device that created the account uses the account key
// for itself too, so its ID is the account's.

const deviceListContext = "mssg-devices/v1\x00"

func deviceListBytes(l store.DeviceList) []byte {
	l.Sig = nil
	b, _ := json.Marshal(l)
	return append([]byte(deviceListContext), b...)
}

// signDevices signs a device list with the account key.
func signDevices(acct crypto.PrivKey, l store.DeviceList) (store.DeviceList, error) {
	sig, err := acct.Sign(deviceListBytes(l))
	l.Sig = sig
	return l, err
}

// verifyDevices checks a device list was signed by the account it names.
func verifyDevices(account string, l *store.DeviceList) bool {
	if l == nil || l.Account != account || len(l.Devices) == 0 || len(l.Devices) > 16 {
		return false
	}
	id, err := peer.Decode(account)
	if err != nil {
		return false
	}
	pub, err := id.ExtractPublicKey()
	if err != nil {
		return false
	}
	ok, err := pub.Verify(deviceListBytes(*l), l.Sig)
	return err == nil && ok
}

// HasAccount reports whether this device belongs to an account yet.
func (s *Service) HasAccount() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acct != nil
}

// AccountID is the account's ID: what contacts know this user by.
func (s *Service) AccountID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acctID
}

// DeviceID is this device's own ID.
func (s *Service) DeviceID() string { return s.node.ID().String() }

// CreateAccount makes this device the first device of a new account.
func (s *Service) CreateAccount(name string, avatar []byte, deviceName string) error {
	if s.HasAccount() {
		return s.SetProfile(name, avatar)
	}
	raw, err := crypto.MarshalPrivateKey(s.priv)
	if err != nil {
		return err
	}
	if err := s.st.SaveAccount(raw); err != nil {
		return err
	}
	if err := s.setAccount(s.priv); err != nil {
		return err
	}
	if err := s.ensureDeviceList(deviceName); err != nil {
		return err
	}
	return s.SetProfile(name, avatar)
}

// loadAccount reads the account key; an install from before accounts
// had devices uses its own key.
func (s *Service) loadAccount() error {
	raw, err := s.st.Account()
	if errors.Is(err, store.ErrNotFound) {
		if p, perr := s.st.Profile(); perr == nil && p.Name != "" {
			raw, err = crypto.MarshalPrivateKey(s.priv)
			if err == nil {
				err = s.st.SaveAccount(raw)
			}
		} else {
			return nil // a new device: no account yet
		}
	}
	if err != nil {
		return err
	}
	k, err := crypto.UnmarshalPrivateKey(raw)
	if err != nil {
		return err
	}
	return s.setAccount(k)
}

func (s *Service) setAccount(k crypto.PrivKey) error {
	id, err := peer.IDFromPrivateKey(k)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.acct, s.acctID = k, id.String()
	s.mu.Unlock()
	return nil
}

// ensureDeviceList makes sure this device is on the account's list.
func (s *Service) ensureDeviceList(name string) error {
	l, err := s.st.Devices()
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if l.Has(s.DeviceID()) && l.Account == s.AccountID() {
		s.setOwnDevices(l)
		return nil
	}
	if l.Account != s.AccountID() {
		l = store.DeviceList{Account: s.AccountID()}
	}
	l.Devices = append(l.Devices, store.Device{ID: s.DeviceID(), Name: name, Added: time.Now().Unix()})
	return s.saveOwnDevices(l)
}

// saveOwnDevices signs, stores and applies a new version of the list.
func (s *Service) saveOwnDevices(l store.DeviceList) error {
	s.mu.Lock()
	acct := s.acct
	s.mu.Unlock()
	if acct == nil {
		return errors.New("no account")
	}
	l.Rev = max(l.Rev+1, time.Now().UnixMilli())
	signed, err := signDevices(acct, l)
	if err != nil {
		return err
	}
	if err := s.st.SaveDevices(signed); err != nil {
		return err
	}
	s.setOwnDevices(signed)
	return nil
}

func (s *Service) setOwnDevices(l store.DeviceList) {
	s.mu.Lock()
	s.ownDevices = l
	s.mu.Unlock()
	s.refreshDeviceIndex()
}

// OwnDevices returns the account's devices.
func (s *Service) OwnDevices() store.DeviceList {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ownDevices
}

// ownDeviceList is the signed list to show contacts, nil for an account
// with one device whose ID is the account's (nothing to prove).
func (s *Service) ownDeviceList() *store.DeviceList {
	l := s.OwnDevices()
	if len(l.Devices) == 0 || (len(l.Devices) == 1 && l.Devices[0].ID == l.Account) {
		return nil
	}
	return &l
}

// siblings are this account's other devices.
func (s *Service) siblings() []string {
	var out []string
	l := s.OwnDevices()
	for _, id := range l.IDs() {
		if id != s.DeviceID() {
			out = append(out, id)
		}
	}
	return out
}

// refreshDeviceIndex rebuilds the device → account map from contacts.
func (s *Service) refreshDeviceIndex() {
	cs, err := s.st.Contacts()
	if err != nil {
		return
	}
	idx := map[peer.ID]string{}
	for _, c := range cs {
		for _, d := range devicesOfContact(c) {
			if id, err := peer.Decode(d); err == nil {
				idx[id] = c.PeerID
			}
		}
	}
	own := map[peer.ID]bool{}
	l := s.OwnDevices()
	for _, d := range l.IDs() {
		if id, err := peer.Decode(d); err == nil {
			own[id] = true
		}
	}
	s.mu.Lock()
	s.deviceIndex, s.ownIndex = idx, own
	s.mu.Unlock()
}

// devicesOfContact lists where to send a contact's messages.
func devicesOfContact(c store.Contact) []string {
	if verifyDevices(c.PeerID, c.Devices) {
		return c.Devices.IDs()
	}
	return []string{c.PeerID}
}

// devicesOf lists an account's devices: a contact's, or this account's
// other devices.
func (s *Service) devicesOf(account string) []string {
	if account == s.AccountID() {
		return s.siblings()
	}
	c, err := s.st.Contact(account)
	if err != nil {
		return []string{account}
	}
	return devicesOfContact(c)
}

// accountOf maps a device to its account: a contact's, or "" with self
// set for this account's other devices.
func (s *Service) accountOf(p peer.ID) (account string, self bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ownIndex[p] && p != s.node.ID() {
		return s.acctID, true
	}
	return s.deviceIndex[p], false
}

// learnDevices takes a contact's newer signed device list.
func (s *Service) learnDevices(account string, l *store.DeviceList) bool {
	if !verifyDevices(account, l) {
		return false
	}
	changed := false
	_, err := s.st.UpdateContact(account, func(c *store.Contact) {
		if c.Devices == nil || l.Rev > c.Devices.Rev {
			c.Devices, changed = l, true
		}
	})
	if err == nil && changed {
		s.refreshDeviceIndex()
	}
	return err == nil
}

// learnOwnDevices takes a newer list of this account's devices from a
// sibling.
func (s *Service) learnOwnDevices(l *store.DeviceList) {
	if !verifyDevices(s.AccountID(), l) || l.Rev <= s.OwnDevices().Rev {
		return
	}
	if err := s.st.SaveDevices(*l); err == nil {
		s.setOwnDevices(*l)
		if !l.Has(s.DeviceID()) {
			if s.ev.Unlinked != nil {
				s.ev.Unlinked()
			}
			return
		}
		s.devicesChanged()
	}
}

// accountFor maps a device ID to its account, the ID itself when it
// isn't a known device (an account with one device).
func (s *Service) accountFor(device string) string {
	id, err := peer.Decode(device)
	if err != nil {
		return device
	}
	if account, self := s.accountOf(id); self || account != "" {
		return account
	}
	return device
}
