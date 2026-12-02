package messenger

import (
	"bufio"
	"errors"
	"time"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

const streamTimeout = 30 * time.Second

// handleMsgStream answers one frame from a contact's device or from
// another device of this account.
func (s *Service) handleMsgStream(st network.Stream) {
	defer st.Close()
	st.SetDeadline(time.Now().Add(streamTimeout))
	from := st.Conn().RemotePeer()
	var f wire.Frame
	if err := wire.Read(bufio.NewReader(st), &f); err != nil {
		st.Reset()
		return
	}
	reply, known := s.handleFrom(from, f)
	if !known {
		st.Reset() // a stranger, or a device not known yet: try later
		return
	}
	if err := wire.Write(st, reply); err != nil {
		st.Reset()
	}
}

// handleFrom routes a frame by who sent it, reporting false for a
// device that belongs to no contact and not to this account.
func (s *Service) handleFrom(from peer.ID, f wire.Frame) (wire.Frame, bool) {
	account, self := s.accountOf(from)
	if !self && account == "" {
		account, self = s.recognize(from, f.Devices)
	}
	if self {
		return s.handleSelfFrame(from.String(), f), true
	}
	if account == "" {
		return wire.Frame{}, false
	}
	return s.handleFrame(account, from.String(), f), true
}

// recognize checks a signed device list sent by an unknown device: a
// contact's newly linked device, or one of this account's.
func (s *Service) recognize(from peer.ID, l *store.DeviceList) (string, bool) {
	if l == nil || !l.Has(from.String()) {
		return "", false
	}
	if l.Account == s.AccountID() {
		s.learnOwnDevices(l)
	} else if _, err := s.st.Contact(l.Account); err == nil {
		s.learnDevices(l.Account, l)
	}
	return s.accountOf(from)
}

// handleFrame handles a frame from one of a contact's devices.
func (s *Service) handleFrame(from, device string, f wire.Frame) wire.Frame {
	ack := wire.Frame{Type: wire.TAck}
	if f.Devices != nil && f.Devices.Account == from {
		s.learnDevices(from, f.Devices)
	}
	switch f.Type {
	case wire.TMessage:
		if f.Message == nil {
			return errFrame("empty message")
		}
		if err := s.receiveMessage(from, device, *f.Message); err != nil {
			return errFrame("store failed")
		}
	case wire.TRead:
		for _, id := range f.IDs {
			m, err := s.st.UpdateMessage(id, func(m *store.Message) {
				if m.Outgoing && m.Peer == from && m.Status < store.StatusRead {
					m.Status, m.Unsent = store.StatusRead, false
				}
			})
			if err == nil {
				s.emitMessage(m)
			}
		}
	case wire.TTyping:
		if s.ev.Typing != nil {
			s.ev.Typing(from)
		}
	case wire.TProfile:
		if p := f.Profile; p != nil {
			s.applyProfile(from, *p)
		}
	case wire.TDelivered:
		s.markDelivered(from, device, f.IDs)
	case wire.TDelete:
		s.withdrawn(from, f.IDs)
	case wire.TCall:
		if f.Call != nil && s.ev.Call != nil {
			s.ev.Call(from, device, *f.Call)
		}
	case wire.TSync:
		return errFrame("not your device")
	default:
		return errFrame("unknown frame")
	}
	return ack
}

func errFrame(reason string) wire.Frame { return wire.Frame{Type: wire.TError, Error: reason} }

func (s *Service) applyProfile(from string, p wire.Profile) {
	if p.Devices != nil {
		s.learnDevices(from, p.Devices)
	}
	c, err := s.st.UpdateContact(from, func(c *store.Contact) {
		if p.Rev >= c.Rev {
			c.Name, c.Avatar, c.Rev = clip(p.Name, 64), p.Avatar, p.Rev
		}
		// A profile from them means they know us: the handshake is done.
		c.Confirmed = true
	})
	if err == nil {
		s.learnRelays(from, c.Name, p.Relays)
		s.emitContacts()
	}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func (s *Service) receiveMessage(from, device string, wm wire.Message) error {
	m := store.Message{
		ID:         wm.ID,
		Peer:       from,
		FromDevice: device,
		Outgoing:   false,
		Time:       time.UnixMilli(wm.Time),
		Kind:       wm.Kind,
		Text:       wm.Text,
		Call:       wm.Call,
		Status:     store.StatusDelivered, // incoming: delivered means unread
	}
	if m.Time.IsZero() || m.Time.After(time.Now().Add(time.Hour)) {
		m.Time = time.Now()
	}
	if wm.Attachment != nil {
		a := *wm.Attachment
		a.Path, a.Received, a.State = "", 0, store.TransferNone
		m.Attachment = &a
	}
	s.mu.Lock()
	active := s.active == from
	s.mu.Unlock()
	if active {
		m.Status = store.StatusRead
	}
	if err := s.st.AddMessage(&m); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			return nil
		}
		return err
	}
	c, err := s.st.UpdateContact(from, func(c *store.Contact) {
		c.Confirmed = true
		if !active {
			c.Unread++
		}
	})
	if err != nil {
		return err
	}
	s.emitMessage(m)
	s.emitContacts()
	if active {
		s.sendReceipts(from, []string{m.ID})
	} else if s.ev.Incoming != nil {
		s.ev.Incoming(c, m)
	}
	// A file offer from the mailbox waits for the sender to be online;
	// resumeDownloads picks it up then.
	if a := m.Attachment; a != nil && s.autoDownload(m) && s.deviceOnline(device) {
		go s.Download(m.ID)
	}
	return nil
}

func (s *Service) autoDownload(m store.Message) bool {
	limit := int64(s.Settings().AutoDownloadMB) << 20
	switch m.Kind {
	case store.KindImage, store.KindGIF, store.KindAudio, store.KindVideo:
		return m.Attachment.Size <= limit
	}
	return m.Attachment.Size <= 2<<20
}

// handleInviteStream redeems an invite code from a stranger.
func (s *Service) handleInviteStream(st network.Stream) {
	defer st.Close()
	st.SetDeadline(time.Now().Add(streamTimeout))
	from := st.Conn().RemotePeer()
	var f wire.Frame
	if err := wire.Read(bufio.NewReader(st), &f); err != nil || f.Type != wire.TContactRequest || f.Card == nil {
		st.Reset()
		return
	}
	reply := s.redeem(from, f)
	if err := wire.Write(st, reply); err != nil {
		st.Reset()
	}
}

func (s *Service) redeem(from peer.ID, f wire.Frame) wire.Frame {
	if !cardFrom(*f.Card, from) {
		return errFrame("card doesn't match the connection")
	}
	if err := s.acceptRedeemer(from, *f.Card, f.Profile); err != nil {
		return errFrame(err.Error())
	}
	return wire.Frame{Type: wire.TContactOK, Profile: s.wireProfile()}
}

// cardFrom reports whether a card speaks for the device it came from:
// the account's own device, or one on its signed list.
func cardFrom(card wire.Card, from peer.ID) bool {
	if card.PeerID == from.String() {
		return true
	}
	return card.Device == from.String() && verifyDevices(card.PeerID, card.Devices) && card.Devices.Has(card.Device)
}

// acceptRedeemer adds the contact who redeemed this device's invite:
// their card arrived over libp2p, the mailbox, or the return wormhole.
// The card's token proves they got this device's card.
func (s *Service) acceptRedeemer(from peer.ID, card wire.Card, prof *wire.Profile) error {
	s.redeemMu.Lock()
	defer s.redeemMu.Unlock()
	if c, err := s.st.Contact(card.PeerID); err == nil && c.Confirmed {
		// Redeemed already, by another path or an earlier try.
		s.node.AddAddrs(from, card.Addrs)
		return nil
	}
	valid, err := s.st.TakeInvite(card.Token)
	if err != nil {
		return errors.New("store failed")
	}
	if !valid {
		return errors.New("invite expired or already used")
	}
	f := wire.Frame{Card: &card, Profile: prof}
	c := store.Contact{
		PeerID:    card.PeerID,
		Name:      clip(f.Card.Name, 64),
		Addrs:     f.Card.Addrs,
		Added:     time.Now(),
		Confirmed: true,
		Devices:   card.Devices,
	}
	if p := f.Profile; p != nil {
		c.Name, c.Avatar, c.Rev = clip(p.Name, 64), p.Avatar, p.Rev
	}
	if err := s.addContact(c); err != nil {
		return errors.New("store failed")
	}
	s.node.AddAddrs(from, f.Card.Addrs)
	relays := f.Card.Relays
	if len(relays) == 0 && f.Profile != nil {
		relays = f.Profile.Relays
	}
	s.learnRelays(card.PeerID, c.Name, relays)
	// When the request came through the mailbox there's no reply to
	// carry this device's profile; send it on its own.
	s.queue("profile:"+card.PeerID, card.PeerID, wire.Frame{Type: wire.TProfile, Profile: s.wireProfile()})
	s.syncContact(card.PeerID)
	if s.ev.InviteRedeemed != nil {
		s.ev.InviteRedeemed(c)
	}
	s.Kick()
	return nil
}
