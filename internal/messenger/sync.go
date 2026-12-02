package messenger

import (
	"errors"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// historyPerContact bounds the history a newly linked device gets.
const historyPerContact = 400

// handleSelfFrame handles a frame from another device of this account.
func (s *Service) handleSelfFrame(device string, f wire.Frame) wire.Frame {
	if f.Devices != nil {
		s.learnOwnDevices(f.Devices)
	}
	switch f.Type {
	case wire.TSync:
		if f.Sync != nil {
			if err := s.applySync(device, *f.Sync); err != nil {
				return errFrame("store failed")
			}
		}
	case wire.TDelete:
		s.tombstoneOwn(f.IDs)
	}
	return wire.Frame{Type: wire.TAck}
}

func (s *Service) applySync(device string, sy wire.Sync) error {
	if c := sy.Contact; c != nil && c.PeerID != "" && c.PeerID != s.AccountID() {
		if err := s.mergeContact(*c); err != nil {
			return err
		}
	}
	if sy.Removed && sy.Peer != "" {
		if err := s.deleteContact(sy.Peer); err != nil {
			return err
		}
	}
	if p := sy.Profile; p != nil {
		s.mu.Lock()
		newer := p.Rev > s.profile.Rev
		if newer {
			s.profile = store.Profile{Name: p.Name, Avatar: p.Avatar, Rev: p.Rev}
		}
		prof := s.profile
		s.mu.Unlock()
		if newer {
			s.st.SaveProfile(prof)
		}
	}
	if sy.SetRelays {
		set := s.Settings()
		if !sameRelays(set.Relays, sy.Relays) {
			set.Relays = sy.Relays
			if err := s.SaveSettings(set); err != nil {
				return err
			}
			s.relayChanged()
		}
	}
	if sy.Sent != nil && sy.Peer != "" {
		s.addPast(sy.Peer, wire.Past{Message: *sy.Sent, Outgoing: true, Status: int(store.StatusSent), From: device})
	}
	for _, id := range sy.Delivered {
		if m, err := s.st.UpdateMessage(id, func(m *store.Message) {
			if m.Outgoing && m.Status < store.StatusDelivered {
				m.Status, m.Unsent = store.StatusDelivered, false
			}
		}); err == nil {
			s.emitMessage(m)
		}
	}
	if len(sy.Read) > 0 {
		s.readElsewhere(sy.Peer, sy.Read)
	}
	s.tombstoneOwn(sy.Deleted)
	for _, p := range sy.History {
		s.addPast(sy.Peer, p)
	}
	if s.ev.DevicesChanged != nil && (sy.Profile != nil || sy.SetRelays) {
		s.ev.DevicesChanged()
	}
	s.emitContacts()
	return nil
}

// mergeContact takes a contact from another device of the account.
func (s *Service) mergeContact(in store.Contact) error {
	if in.Devices != nil && !verifyDevices(in.PeerID, in.Devices) {
		in.Devices = nil
	}
	if _, err := s.st.Contact(in.PeerID); errors.Is(err, store.ErrNotFound) {
		in.InviteToken = ""
		if err := s.addContact(in); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		_, err := s.st.UpdateContact(in.PeerID, func(c *store.Contact) {
			if in.Rev >= c.Rev {
				c.Name, c.Avatar, c.Rev = in.Name, in.Avatar, in.Rev
			}
			if in.Devices != nil && (c.Devices == nil || in.Devices.Rev > c.Devices.Rev) {
				c.Devices = in.Devices
			}
			if len(in.Relays) > 0 {
				c.Relays = in.Relays
			}
			c.Confirmed = c.Confirmed || in.Confirmed
			c.Nickname, c.Muted = in.Nickname, in.Muted
		})
		if err != nil {
			return err
		}
		s.refreshDeviceIndex()
	}
	for _, d := range devicesOfContact(in) {
		if id, err := peer.Decode(d); err == nil {
			s.node.AddAddrs(id, in.Addrs)
			break
		}
	}
	return nil
}

// addPast stores a message another device of the account sent or had.
func (s *Service) addPast(peerID string, p wire.Past) {
	if peerID == "" || p.ID == "" {
		return
	}
	m := store.Message{
		ID: p.ID, Peer: peerID, Outgoing: p.Outgoing, Time: time.UnixMilli(p.Time),
		Kind: p.Kind, Text: p.Text, Call: p.Call, Status: store.Status(p.Status),
		FromDevice: p.From, Hidden: p.Hidden, Deleted: p.Deleted,
	}
	if a := p.Attachment; a != nil {
		c := *a
		c.Path, c.Received, c.State = "", 0, store.TransferNone
		m.Attachment = &c
	}
	if err := s.st.AddMessage(&m); err == nil {
		s.emitMessage(m)
	}
}

// readElsewhere marks messages read on another device as read here.
func (s *Service) readElsewhere(peerID string, ids []string) {
	n := 0
	for _, id := range ids {
		changed := false
		m, err := s.st.UpdateMessage(id, func(m *store.Message) {
			if !m.Outgoing && m.Status < store.StatusRead {
				m.Status, changed = store.StatusRead, true
			}
		})
		if err == nil && changed {
			n++
			s.emitMessage(m)
		}
	}
	if n > 0 {
		s.st.UpdateContact(peerID, func(c *store.Contact) { c.Unread = max(0, c.Unread-n) })
	}
}

// tombstoneOwn handles messages another device of the account deleted
// for everyone.
func (s *Service) tombstoneOwn(ids []string) {
	for _, id := range ids {
		if m, err := s.st.Message(id); err == nil && m.Outgoing && !m.Deleted {
			s.dequeueMessage(id)
			s.tombstone(id)
		}
	}
}

// queueHistory sends a newly linked device the contacts and recent
// conversations, in batches.
func (s *Service) queueHistory(device string) {
	cs, err := s.st.Contacts()
	if err != nil {
		return
	}
	for _, c := range cs {
		cc := c
		cc.InviteToken = "" // the unread count goes along: history follows
		s.queueDevice("sync-contact:"+c.PeerID+"@"+device, device, wire.Frame{Type: wire.TSync, Sync: &wire.Sync{Peer: c.PeerID, Contact: &cc}})
		msgs, err := s.st.Messages(c.PeerID, 0, historyPerContact)
		if err != nil {
			continue
		}
		const batch = 40
		for i := 0; i < len(msgs); i += batch {
			var past []wire.Past
			for _, m := range msgs[i:min(i+batch, len(msgs))] {
				past = append(past, s.toPast(m))
			}
			id := "sync-history:" + c.PeerID + ":" + msgs[i].ID + "@" + device
			s.queueDevice(id, device, wire.Frame{Type: wire.TSync, Sync: &wire.Sync{Peer: c.PeerID, History: past}})
		}
	}
}

// toPast describes a message for another device of the account; its
// file comes from this device when it has it.
func (s *Service) toPast(m store.Message) wire.Past {
	p := wire.Past{Message: *toWire(m), Outgoing: m.Outgoing, Status: int(m.Status), From: m.FromDevice, Hidden: m.Hidden, Deleted: m.Deleted}
	if m.Outgoing && p.From == "" {
		p.From = s.DeviceID()
	}
	if a := m.Attachment; a != nil && a.State == store.TransferDone && a.Path != "" {
		p.From = s.DeviceID()
	}
	return p
}
