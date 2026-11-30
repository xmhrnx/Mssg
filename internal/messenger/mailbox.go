package messenger

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/relay"
	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// The mailbox relay carries what a contact needs while their device is
// off: text messages, the record of a file offer (never its bytes),
// receipts, profiles and invite handshakes. Everything still goes
// directly whenever both are online; the relay only picks up the slack.

const relayPoll = 25 * time.Second

var relayHTTP = &http.Client{Timeout: relayPoll + 20*time.Second}

// RelayStatus describes this device's mailbox for the settings screen.
type RelayStatus struct {
	URL     string
	From    string // the contact it was adopted from, if any
	OK      bool
	Err     string
	Checked time.Time
}

// RelayStatus reports how fetching from the mailbox is going.
func (s *Service) RelayStatus() RelayStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.relayStatus
	st.URL, st.From = s.settings.RelayURL, s.settings.RelayFrom
	return st
}

// SetRelay sets this device's mailbox (empty to turn it off) and tells
// contacts where to leave messages.
func (s *Service) SetRelay(url, token string) error {
	set := s.Settings()
	set.RelayURL, set.RelayToken, set.RelayFrom = strings.TrimRight(strings.TrimSpace(url), "/"), strings.TrimSpace(token), ""
	if err := s.SaveSettings(set); err != nil {
		return err
	}
	s.relayChanged()
	return s.broadcastProfile()
}

func (s *Service) ownRelay() *wire.Relay {
	set := s.Settings()
	if set.RelayURL == "" {
		return nil
	}
	return &wire.Relay{URL: set.RelayURL, Token: set.RelayToken}
}

// learnRelay records a contact's mailbox and, if this device has none,
// adopts it: two people talking mostly share one relay, and the one who
// runs it shouldn't have to set up the other's phone.
func (s *Service) learnRelay(peerID, name string, r *wire.Relay) {
	if r == nil || r.URL == "" {
		return
	}
	s.st.UpdateContact(peerID, func(c *store.Contact) { c.RelayURL, c.RelayToken = r.URL, r.Token })
	set := s.Settings()
	if set.RelayURL != "" {
		return
	}
	set.RelayURL, set.RelayToken, set.RelayFrom = r.URL, r.Token, name
	if err := s.SaveSettings(set); err != nil {
		s.ev.Logf("adopt relay: %v", err)
		return
	}
	s.relayChanged()
	if err := s.broadcastProfile(); err != nil {
		s.ev.Logf("broadcast profile: %v", err)
	}
}

// relayChanged restarts the fetch loop's long poll with new settings.
func (s *Service) relayChanged() {
	s.mu.Lock()
	if s.relayCancel != nil {
		s.relayCancel()
	}
	s.mu.Unlock()
	select {
	case s.relayWake <- struct{}{}:
	default:
	}
}

// relayable reports whether a frame may travel through a mailbox.
func relayable(f wire.Frame) bool {
	switch f.Type {
	case wire.TMessage, wire.TRead, wire.TDelivered, wire.TProfile, wire.TContactRequest:
		return true
	}
	return false
}

// relayFor picks the mailbox to leave frames for a peer in: theirs, or
// this device's own when they haven't said (they likely share it).
func (s *Service) relayFor(peerID string) *relay.Client {
	if c, err := s.st.Contact(peerID); err == nil && c.RelayURL != "" {
		return &relay.Client{URL: c.RelayURL, Token: c.RelayToken, HTTP: relayHTTP}
	}
	if r := s.ownRelay(); r != nil {
		return &relay.Client{URL: r.URL, Token: r.Token, HTTP: relayHTTP}
	}
	return nil
}

// relayPending leaves a peer's queued frames in their mailbox after a
// direct delivery failed. Messages stay queued for direct delivery too
// (the receiver drops duplicates); receipts and profiles are done.
func (s *Service) relayPending(peerID string) {
	rc := s.relayFor(peerID)
	if rc == nil {
		return
	}
	to, err := peer.Decode(peerID)
	if err != nil {
		return
	}
	items, err := s.st.Outbox(peerID)
	if err != nil {
		return
	}
	for _, it := range items {
		if it.Relayed {
			continue
		}
		var f wire.Frame
		if json.Unmarshal(it.Frame, &f) != nil || !relayable(f) {
			continue
		}
		sealed, err := s.sealFrame(to, f)
		if err != nil {
			s.ev.Logf("seal %s: %v", it.ID, err)
			continue
		}
		ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
		err = rc.Deposit(ctx, to, sealed)
		cancel()
		if err != nil {
			s.ev.Logf("relay %s: %v", it.ID, err)
			return
		}
		if f.Type == wire.TMessage {
			it.Relayed = true
			s.st.Enqueue(it)
			if m, err := s.st.UpdateMessage(f.Message.ID, func(m *store.Message) {
				if m.Status < store.StatusSent {
					m.Status = store.StatusSent
				}
			}); err == nil {
				s.emitMessage(m)
			}
		} else {
			s.st.Dequeue(it.ID)
		}
	}
}

// sealFrame seals a frame for a mailbox, dropping previews and pictures
// if it would be too large.
func (s *Service) sealFrame(to peer.ID, f wire.Frame) ([]byte, error) {
	for range 2 {
		b, err := json.Marshal(f)
		if err != nil {
			return nil, err
		}
		sealed, err := relay.Seal(s.priv, to, b)
		if err == nil {
			return sealed, nil
		}
		if f.Message != nil && f.Message.Attachment != nil {
			a := *f.Message.Attachment
			a.Thumb = nil
			m := *f.Message
			m.Attachment = &a
			f.Message = &m
		}
		if f.Profile != nil {
			p := *f.Profile
			p.Avatar = nil
			f.Profile = &p
		}
	}
	return nil, errors.New("frame too large for the relay")
}

// relayLoop long-polls this device's mailbox while one is set.
func (s *Service) relayLoop() {
	var ack []string
	backoff := 5 * time.Second
	wait := time.Duration(0) // the first check answers at once, for the status
	for s.ctx.Err() == nil {
		set := s.Settings()
		if set.RelayURL == "" {
			select {
			case <-s.ctx.Done():
				return
			case <-s.relayWake:
			}
			continue
		}
		ctx, cancel := context.WithCancel(s.ctx)
		s.mu.Lock()
		s.relayCancel = cancel
		s.mu.Unlock()
		rc := &relay.Client{URL: set.RelayURL, Token: set.RelayToken, HTTP: relayHTTP}
		envs, err := rc.Fetch(ctx, s.priv, ack, wait)
		changed := ctx.Err() != nil
		cancel()
		wait = relayPoll
		if changed {
			wait = 0
		}
		s.mu.Lock()
		s.relayStatus.Checked = time.Now()
		s.relayStatus.OK = err == nil
		s.relayStatus.Err = ""
		if err != nil && !changed {
			s.relayStatus.Err = err.Error()
		}
		s.mu.Unlock()
		if s.ev.RelayStatus != nil {
			s.ev.RelayStatus()
		}
		if err != nil {
			if s.ctx.Err() != nil {
				return
			}
			if !changed {
				s.ev.Logf("relay fetch: %v", err)
				select {
				case <-s.ctx.Done():
					return
				case <-time.After(backoff):
				case <-s.relayWake:
				}
				backoff = min(2*time.Minute, backoff*2)
			}
			continue
		}
		backoff = 5 * time.Second
		ack = ack[:0]
		for _, e := range envs {
			if s.handleEnvelope(e.Data) {
				ack = append(ack, e.ID)
			}
		}
	}
}

// handleEnvelope opens and handles one mailbox envelope, reporting
// whether it's done with (handled, or unusable for good).
func (s *Service) handleEnvelope(data []byte) bool {
	from, raw, err := relay.Open(s.priv, data)
	if err != nil {
		s.ev.Logf("relay envelope: %v", err)
		return true
	}
	var f wire.Frame
	if json.Unmarshal(raw, &f) != nil {
		return true
	}
	if f.Type == wire.TContactRequest {
		if f.Card != nil {
			s.redeem(from, f)
		}
		return true
	}
	if !s.isContact(from) {
		return true
	}
	reply := s.handleFrame(from.String(), f)
	if reply.Type == wire.TError {
		return reply.Error != "store failed"
	}
	if f.Type == wire.TMessage && f.Message != nil {
		s.queue("delivered:"+f.Message.ID, from.String(), wire.Frame{Type: wire.TDelivered, IDs: []string{f.Message.ID}})
	}
	return true
}

// markDelivered handles a delivery report for messages that went
// through the mailbox: they needn't be sent directly anymore.
func (s *Service) markDelivered(from string, ids []string) {
	for _, id := range ids {
		m, err := s.st.UpdateMessage(id, func(m *store.Message) {
			if m.Outgoing && m.Peer == from && m.Status < store.StatusDelivered {
				m.Status = store.StatusDelivered
			}
		})
		if err == nil && m.Peer == from {
			s.st.Dequeue("msg:" + id)
			s.emitMessage(m)
		}
	}
}

// resumeDownloads fetches a contact's attachments that are waiting,
// once the contact is reachable: offers that came through the mailbox
// while they were offline, and downloads that broke off.
func (s *Service) resumeDownloads(peerID string) {
	msgs, err := s.st.Messages(peerID, 0, 300)
	if err != nil {
		return
	}
	for _, m := range msgs {
		a := m.Attachment
		if m.Outgoing || a == nil || a.State == store.TransferDone {
			continue
		}
		if a.State == store.TransferNone && !s.autoDownload(m) {
			continue
		}
		s.Download(m.ID)
	}
}
