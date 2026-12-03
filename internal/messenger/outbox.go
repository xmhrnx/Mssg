package messenger

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// queue stores a frame for every device of an account (a contact, or
// with this account's ID its other devices), each copy under id@device,
// and wakes the outbox. An item with the same ID replaces the waiting
// one (a newer profile, say).
func (s *Service) queue(id, account string, f wire.Frame) {
	for _, d := range s.devicesOf(account) {
		s.queueDevice(id+"@"+d, d, f)
	}
}

// queueSiblings sends a frame to this account's other devices.
func (s *Service) queueSiblings(id string, f wire.Frame) {
	for _, d := range s.siblings() {
		s.queueDevice(id+"@"+d, d, f)
	}
}

// syncSiblings tells this account's other devices what changed here.
func (s *Service) syncSiblings(id string, sy *wire.Sync) {
	s.queueSiblings(id, wire.Frame{Type: wire.TSync, Sync: sy})
}

// prove attaches the account's signed device list to a frame, so the
// receiver can tell a linked device speaks for the account.
func (s *Service) prove(f *wire.Frame) {
	if f.Devices == nil {
		f.Devices = s.ownDeviceList()
	}
}

// dequeueMessage drops every queued copy of a message.
func (s *Service) dequeueMessage(id string) {
	s.st.Dequeue("msg:" + id)
	s.st.DequeuePrefix("msg:" + id + "@")
}

// queueDevice queues a frame for one device.
func (s *Service) queueDevice(id, peerID string, f wire.Frame) {
	s.prove(&f)
	b, err := json.Marshal(f)
	if err != nil {
		s.ev.Logf("queue %s: %v", id, err)
		return
	}
	if err := s.st.Enqueue(store.OutboxItem{ID: id, Peer: peerID, Frame: b, Queued: time.Now()}); err != nil {
		s.ev.Logf("queue %s: %v", id, err)
		return
	}
	s.mu.Lock()
	delete(s.backoff, peerID)
	s.mu.Unlock()
	s.Kick()
}

func (s *Service) outboxLoop() {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		s.flushOutbox()
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		case <-s.kick:
		}
	}
}

func (s *Service) flushOutbox() {
	items, err := s.st.Outbox("")
	if err != nil {
		s.ev.Logf("outbox: %v", err)
		return
	}
	byPeer := map[string]bool{}
	for _, it := range items {
		byPeer[it.Peer] = true
	}
	now := time.Now()
	for p := range byPeer {
		s.mu.Lock()
		busy := s.delivery[p]
		wait := s.backoff[p].After(now)
		if !busy && !wait {
			s.delivery[p] = true
		}
		s.mu.Unlock()
		if !busy && !wait {
			go s.deliverTo(p)
		}
	}
}

// deliverTo sends a peer's queued frames in order, backing off when the
// peer can't be reached.
func (s *Service) deliverTo(peerID string) {
	defer func() {
		s.mu.Lock()
		delete(s.delivery, peerID)
		s.mu.Unlock()
	}()
	id, err := peer.Decode(peerID)
	if err != nil {
		return
	}
	// A contact who isn't connected may take a minute to find, or be
	// off: leave the mail in their mailbox first, then try directly.
	if !s.node.Connected(id) {
		s.relayPending(peerID)
	}
	for {
		items, err := s.st.Outbox(peerID)
		if err != nil || len(items) == 0 {
			return
		}
		it := items[0]
		var f wire.Frame
		if err := json.Unmarshal(it.Frame, &f); err != nil {
			s.st.Dequeue(it.ID)
			continue
		}
		ctx, cancel := context.WithTimeout(s.ctx, 60*time.Second)
		reply, err := s.exchange(ctx, id, f)
		cancel()
		if err != nil && reply.Type == wire.TError {
			if ok, _ := s.st.UpdateQueued(it, nil); ok {
				s.refused(peerID, f, reply.Error)
			}
			continue
		}
		if err != nil {
			s.ev.Logf("deliver to %s: %v", id.ShortString(), err)
			next := it
			next.Attempts++
			s.st.UpdateQueued(it, &next)
			delay := min(30*time.Second, time.Duration(1<<min(it.Attempts, 6))*2*time.Second)
			s.mu.Lock()
			s.backoff[peerID] = time.Now().Add(delay)
			s.mu.Unlock()
			s.relayPending(peerID)
			s.markUnsent(peerID)
			return
		}
		// Delivered even if the item changed meanwhile: what arrived
		// is what was sent. A newer frame under the same ID stays queued.
		s.st.UpdateQueued(it, nil)
		s.delivered(peerID, f, reply)
	}
}

// delivered records what a peer's reply to a queued frame means.
func (s *Service) delivered(device string, f wire.Frame, reply wire.Frame) {
	peerID := s.accountFor(device)
	switch f.Type {
	case wire.TMessage:
		before, _ := s.st.Message(f.Message.ID)
		m, err := s.st.UpdateMessage(f.Message.ID, func(m *store.Message) {
			m.Unsent = false
			if m.Status < store.StatusDelivered {
				m.Status = store.StatusDelivered
			}
		})
		if err == nil {
			s.emitMessage(m)
			if before.Status < store.StatusDelivered && m.Peer == peerID {
				s.syncSiblings("sync-delivered:"+m.ID, &wire.Sync{Peer: m.Peer, Delivered: []string{m.ID}})
			}
		}
	case wire.TContactRequest:
		if reply.Type != wire.TContactOK {
			return
		}
		if reply.Profile != nil && reply.Profile.Devices != nil {
			s.learnDevices(peerID, reply.Profile.Devices)
		}
		c, err := s.st.UpdateContact(peerID, func(c *store.Contact) {
			c.Confirmed = true
			c.InviteToken = ""
			if p := reply.Profile; p != nil && p.Rev >= c.Rev {
				c.Name, c.Avatar, c.Rev = p.Name, p.Avatar, p.Rev
			}
		})
		if err != nil {
			s.ev.Logf("confirm contact: %v", err)
		} else {
			if reply.Profile != nil {
				s.learnRelays(peerID, c.Name, reply.Profile.Relays)
			}
			s.syncContact(peerID)
		}
		s.emitContacts()
	}
}

// markUnsent flags the peer's queued messages that reached neither
// them nor their mailbox, so the conversation shows they're not sent.
func (s *Service) markUnsent(peerID string) {
	items, err := s.st.Outbox(peerID)
	if err != nil {
		return
	}
	for _, it := range items {
		var f wire.Frame
		if it.Relayed || json.Unmarshal(it.Frame, &f) != nil || f.Type != wire.TMessage || f.Message == nil {
			continue
		}
		m, err := s.st.UpdateMessage(f.Message.ID, func(m *store.Message) {
			if m.Status == store.StatusPending {
				m.Unsent = true
			}
		})
		if err == nil && m.Unsent {
			s.emitMessage(m)
		}
	}
}

// RetryNow sends a contact's waiting messages right away, skipping the
// pause after failed attempts.
func (s *Service) RetryNow(peerID string) {
	s.mu.Lock()
	delete(s.backoff, peerID)
	s.mu.Unlock()
	s.Kick()
}

// recoverOutbox queues again any outgoing message that was never
// confirmed but has no outbox entry (the app stopped between storing
// and queueing it).
func (s *Service) recoverOutbox() {
	cs, err := s.st.Contacts()
	if err != nil {
		return
	}
	items, err := s.st.Outbox("")
	if err != nil {
		return
	}
	queued := map[string]bool{}
	for _, it := range items {
		queued[it.ID] = true
	}
	for _, c := range cs {
		msgs, err := s.st.Messages(c.PeerID, 0, 500)
		if err != nil {
			continue
		}
		for _, m := range msgs {
			mine := m.FromDevice == "" || m.FromDevice == s.DeviceID()
			if mine && m.Outgoing && m.Kind != store.KindCall && m.Status == store.StatusPending && !queuedPrefix(queued, "msg:"+m.ID) {
				s.queue("msg:"+m.ID, m.Peer, wire.Frame{Type: wire.TMessage, Message: toWire(m)})
			}
		}
	}
}

func queuedPrefix(queued map[string]bool, prefix string) bool {
	for id := range queued {
		if id == prefix || strings.HasPrefix(id, prefix+"@") {
			return true
		}
	}
	return false
}

// refused records a frame the peer turned down for good.
func (s *Service) refused(device string, f wire.Frame, reason string) {
	peerID := s.accountFor(device)
	s.ev.Logf("%s refused %s: %s", device, f.Type, reason)
	switch f.Type {
	case wire.TMessage:
		if m, err := s.st.UpdateMessage(f.Message.ID, func(m *store.Message) { m.Status = store.StatusFailed }); err == nil {
			s.emitMessage(m)
		}
	case wire.TContactRequest:
		s.st.UpdateContact(peerID, func(c *store.Contact) { c.InviteToken = "" })
		s.emitContacts()
	}
}

// exchange sends one frame on a new stream and reads the reply.
func (s *Service) exchange(ctx context.Context, p peer.ID, f wire.Frame) (wire.Frame, error) {
	proto := wire.MsgProtocol
	if f.Type == wire.TContactRequest {
		proto = InviteProtocol
	}
	s.prove(&f)
	st, err := s.node.NewStream(ctx, p, proto)
	if err != nil {
		return wire.Frame{}, err
	}
	defer st.Close()
	if dl, ok := ctx.Deadline(); ok {
		st.SetDeadline(dl)
	}
	if err := wire.Write(st, f); err != nil {
		st.Reset()
		return wire.Frame{}, err
	}
	var reply wire.Frame
	if err := wire.Read(bufio.NewReader(st), &reply); err != nil {
		st.Reset()
		return wire.Frame{}, err
	}
	if reply.Type == wire.TError {
		return reply, fmt.Errorf("peer refused: %s", reply.Error)
	}
	return reply, nil
}

// sendNow sends a frame without queueing it, for calls and typing.
func (s *Service) sendNow(ctx context.Context, peerID string, f wire.Frame) error {
	id, err := peer.Decode(peerID)
	if err != nil {
		return err
	}
	_, err = s.exchange(ctx, id, f)
	return err
}
