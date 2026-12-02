package messenger

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// MaxTextRunes bounds a text message.
const MaxTextRunes = 8000

// SendText sends a text message (emoji included) to a contact.
func (s *Service) SendText(peerID, text string) (store.Message, error) {
	text = strings.TrimSpace(text)
	return s.send(store.Message{Peer: peerID, Kind: store.KindText, Text: clip(text, MaxTextRunes)})
}

// send stores an outgoing message and queues it.
func (s *Service) send(m store.Message) (store.Message, error) {
	m.ID = newID()
	m.Outgoing = true
	m.Time = time.Now()
	m.Status = store.StatusPending
	m.FromDevice = s.DeviceID()
	if err := s.st.AddMessage(&m); err != nil {
		return m, err
	}
	s.emitMessage(m)
	s.emitContacts()
	s.queue("msg:"+m.ID, m.Peer, wire.Frame{Type: wire.TMessage, Message: toWire(m)})
	s.syncSiblings("sync-sent:"+m.ID, &wire.Sync{Peer: m.Peer, Sent: toWire(m)})
	return m, nil
}

func toWire(m store.Message) *wire.Message {
	wm := &wire.Message{ID: m.ID, Time: m.Time.UnixMilli(), Kind: m.Kind, Text: m.Text, Call: m.Call}
	if a := m.Attachment; a != nil {
		c := *a
		c.Path, c.Received, c.State = "", 0, store.TransferNone
		wm.Attachment = &c
	}
	return wm
}

// AddCallLog records a call in the conversation, on this side only:
// each side logs the call it saw.
func (s *Service) AddCallLog(peerID string, outgoing bool, info store.CallInfo) (store.Message, error) {
	m := store.Message{
		ID: newID(), Peer: peerID, Outgoing: outgoing, Time: time.Now(),
		Kind: store.KindCall, Call: &info, Status: store.StatusRead,
	}
	if !outgoing && info.Missed {
		m.Status = store.StatusDelivered
	}
	if err := s.st.AddMessage(&m); err != nil {
		return m, err
	}
	if !outgoing && info.Missed {
		s.st.UpdateContact(peerID, func(c *store.Contact) { c.Unread++ })
	}
	s.emitMessage(m)
	s.emitContacts()
	return m, nil
}

// Messages returns a page of a conversation, oldest first.
func (s *Service) Messages(peerID string, before uint64, limit int) ([]store.Message, error) {
	return s.st.Messages(peerID, before, limit)
}

// MarkRead marks a conversation read and tells the contact, if read
// receipts are on.
func (s *Service) MarkRead(peerID string) {
	c, err := s.st.Contact(peerID)
	if err != nil {
		return
	}
	msgs, err := s.st.Messages(peerID, 0, 200)
	if err != nil {
		return
	}
	var ids []string
	for _, m := range msgs {
		if !m.Outgoing && m.Status < store.StatusRead {
			if u, err := s.st.UpdateMessage(m.ID, func(m *store.Message) { m.Status = store.StatusRead }); err == nil {
				s.emitMessage(u)
			}
			if m.Kind != store.KindCall {
				ids = append(ids, m.ID)
			}
		}
	}
	if c.Unread != 0 {
		s.st.UpdateContact(peerID, func(c *store.Contact) { c.Unread = 0 })
		s.emitContacts()
	}
	if len(ids) > 0 {
		s.syncSiblings("sync-read:"+ids[0], &wire.Sync{Peer: peerID, Read: ids})
	}
	s.sendReceipts(peerID, ids)
}

func (s *Service) sendReceipts(peerID string, ids []string) {
	if len(ids) == 0 || !s.Settings().ReadReceipts {
		return
	}
	s.queue("read:"+newID(), peerID, wire.Frame{Type: wire.TRead, IDs: ids})
}

// SendTyping tells a connected contact that the user is typing, at most
// every few seconds. It's dropped when the contact is offline.
func (s *Service) SendTyping(peerID string) {
	s.mu.Lock()
	if time.Since(s.typingAt[peerID]) < 3*time.Second {
		s.mu.Unlock()
		return
	}
	s.typingAt[peerID] = time.Now()
	s.mu.Unlock()
	for _, d := range s.devicesOf(peerID) {
		if !s.deviceOnline(d) {
			continue
		}
		go func() {
			ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			defer cancel()
			s.sendNow(ctx, d, wire.Frame{Type: wire.TTyping})
		}()
	}
}

// SendCall sends a call signaling frame right away: to one device, or
// with device empty to every device of the contact (a call rings on
// all of them). It fails only if no device took it.
func (s *Service) SendCall(ctx context.Context, peerID, device string, c wire.Call) error {
	f := wire.Frame{Type: wire.TCall, Call: &c}
	if device != "" {
		return s.sendNow(ctx, device, f)
	}
	devices := s.devicesOf(peerID)
	errs := make(chan error, len(devices))
	for _, d := range devices {
		go func() { errs <- s.sendNow(ctx, d, f) }()
	}
	var err error
	for range devices {
		e := <-errs
		if e == nil {
			return nil // the rest finish on their own
		}
		err = e
	}
	return err
}

// Devices lists a contact's devices.
func (s *Service) Devices(peerID string) []string { return s.devicesOf(peerID) }

// DeleteForMe marks a message deleted on this device; Restore brings
// it back. Its content and file stay until the conversation is cleared.
func (s *Service) DeleteForMe(id string) error {
	return s.setHidden(id, true)
}

// Restore undoes DeleteForMe.
func (s *Service) Restore(id string) error {
	return s.setHidden(id, false)
}

func (s *Service) setHidden(id string, hidden bool) error {
	m, err := s.st.UpdateMessage(id, func(m *store.Message) { m.Hidden = hidden })
	if err != nil {
		return err
	}
	s.emitMessage(m)
	s.emitContacts()
	return nil
}

// DeleteForEveryone withdraws a message this device sent: it's removed
// from the contact's phone too (through the mailbox if they're off),
// leaving a note on both that it was deleted.
func (s *Service) DeleteForEveryone(id string) error {
	m, err := s.st.Message(id)
	if err != nil {
		return err
	}
	if !m.Outgoing || m.Kind == store.KindCall {
		return errors.New("only your own messages can be deleted for everyone")
	}
	s.dequeueMessage(id)
	s.tombstone(id)
	s.queue("delete:"+id, m.Peer, wire.Frame{Type: wire.TDelete, IDs: []string{id}})
	s.syncSiblings("sync-delete:"+id, &wire.Sync{Peer: m.Peer, Deleted: []string{id}})
	return nil
}

// tombstone empties a message, keeping a note that it was deleted.
func (s *Service) tombstone(id string) {
	m, err := s.st.UpdateMessage(id, func(m *store.Message) {
		m.Deleted, m.Unsent = true, false
		m.Kind, m.Text, m.Attachment = store.KindText, "", nil
	})
	if err == nil {
		s.removeAttachment(id)
		s.emitMessage(m)
		s.emitContacts()
	}
}

// withdrawn handles a contact deleting their messages for everyone.
func (s *Service) withdrawn(from string, ids []string) {
	for _, id := range ids {
		if m, err := s.st.Message(id); err == nil && m.Peer == from && !m.Outgoing {
			s.tombstone(id)
		}
	}
}

// ClearConversation deletes every message with a contact, and the
// files, from this device.
func (s *Service) ClearConversation(peerID string) error {
	for {
		page, err := s.st.Messages(peerID, 0, 500)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			if err := s.st.DeleteMessage(m.ID); err != nil {
				return err
			}
			s.dequeueMessage(m.ID)
			s.removeAttachment(m.ID)
		}
	}
	if s.ev.MessageDeleted != nil {
		s.ev.MessageDeleted(peerID, "")
	}
	s.emitContacts()
	return nil
}
