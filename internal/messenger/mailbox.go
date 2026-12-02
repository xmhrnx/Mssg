package messenger

import (
	"context"
	"encoding/json"
	"errors"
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

// RelayState describes one of this device's mailboxes for the settings
// screen.
type RelayState struct {
	Link    relay.Link
	From    string // the contact it was adopted from; empty if added here
	OK      bool
	Err     string
	Checked time.Time
}

// Relays lists this device's mailboxes and how reading them is going.
func (s *Service) Relays() []RelayState {
	set := s.Settings()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RelayState, 0, len(set.Relays))
	for _, r := range set.Relays {
		st := s.relayStates[r.URL]
		st.Link = relay.Link{URL: r.URL, Token: r.Token, Pin: r.Pin}
		st.From = r.From
		out = append(out, st)
	}
	return out
}

// AddRelay adds a mailbox (or updates one with the same address) and
// tells contacts. Relays adopted from a contact stay, as fallbacks.
func (s *Service) AddRelay(l relay.Link) error {
	if l.URL == "" {
		return errors.New("empty relay link")
	}
	set := s.Settings()
	link := store.RelayLink{URL: l.URL, Token: l.Token, Pin: l.Pin}
	replaced := false
	for i, r := range set.Relays {
		if r.URL == l.URL {
			set.Relays[i], replaced = link, true
		}
	}
	if !replaced {
		set.Relays = append(set.Relays, link)
	}
	return s.saveRelays(set)
}

// RemoveRelay removes a mailbox and tells contacts.
func (s *Service) RemoveRelay(url string) error {
	set := s.Settings()
	kept := set.Relays[:0:0]
	for _, r := range set.Relays {
		if r.URL != url {
			kept = append(kept, r)
		}
	}
	set.Relays = kept
	return s.saveRelays(set)
}

func (s *Service) saveRelays(set store.Settings) error {
	if err := s.SaveSettings(set); err != nil {
		return err
	}
	s.relayChanged()
	return s.broadcastProfile()
}

// ownRelays are the mailboxes contacts should use for this device.
func (s *Service) ownRelays() []wire.Relay {
	var out []wire.Relay
	for _, r := range s.Settings().Relays {
		out = append(out, wire.Relay{URL: r.URL, Token: r.Token, Pin: r.Pin})
	}
	return out
}

// learnRelays records a contact's mailboxes and, if this device has
// none of its own, adopts them: two people talking mostly share relays,
// and the one who runs them shouldn't have to set up the other's phone.
// Adopted relays follow the contact they came from when they change.
func (s *Service) learnRelays(peerID, name string, rs []wire.Relay) {
	var valid []store.RelayLink
	for _, r := range rs {
		if l, err := relay.ParseLink(r.URL); err != nil || l.URL != r.URL {
			s.ev.Logf("ignoring relay %q from %s: %v", r.URL, peerID, err)
			continue
		}
		valid = append(valid, store.RelayLink{URL: r.URL, Token: r.Token, Pin: r.Pin})
		if len(valid) == 8 {
			break
		}
	}
	if len(rs) == 0 {
		return // an older peer, or one without relays: keep what we know
	}
	s.st.UpdateContact(peerID, func(c *store.Contact) { c.Relays = valid })
	set := s.Settings()
	for _, r := range set.Relays {
		if r.FromPeer != peerID {
			return // the user's own relays, or another contact's, stay
		}
	}
	adopted := make([]store.RelayLink, len(valid))
	for i, r := range valid {
		r.From, r.FromPeer = name, peerID
		adopted[i] = r
	}
	if sameRelays(set.Relays, adopted) {
		return
	}
	set.Relays = adopted
	if err := s.saveRelays(set); err != nil {
		s.ev.Logf("adopt relays: %v", err)
	}
}

func sameRelays(a, b []store.RelayLink) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].URL != b[i].URL || a[i].Token != b[i].Token || a[i].Pin != b[i].Pin || a[i].From != b[i].From {
			return false
		}
	}
	return true
}

// relayChanged has the fetch loops follow the settings.
func (s *Service) relayChanged() {
	select {
	case s.relayWake <- struct{}{}:
	default:
	}
}

// relayable reports whether a frame may travel through a mailbox.
func relayable(f wire.Frame) bool {
	switch f.Type {
	case wire.TMessage, wire.TRead, wire.TDelivered, wire.TProfile, wire.TContactRequest, wire.TDelete, wire.TSync:
		return true
	}
	return false
}

// relaysFor lists where to leave frames for a device, in order: its
// account's relays, then this device's own (they likely share them).
func (s *Service) relaysFor(device string) []*relay.Client {
	var out []*relay.Client
	seen := map[string]bool{}
	add := func(r store.RelayLink) {
		if !seen[r.URL] {
			seen[r.URL] = true
			out = append(out, relay.NewClient(relay.Link{URL: r.URL, Token: r.Token, Pin: r.Pin}))
		}
	}
	if c, err := s.st.Contact(s.accountFor(device)); err == nil {
		for _, r := range c.Relays {
			add(r)
		}
	}
	for _, r := range s.Settings().Relays {
		add(r)
	}
	return out
}

// deposit leaves a sealed frame in the first of the peer's mailboxes
// that takes it.
func (s *Service) deposit(clients []*relay.Client, to peer.ID, sealed []byte) error {
	var errs []error
	for _, rc := range clients {
		ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
		err := rc.Deposit(ctx, to, sealed)
		cancel()
		if err == nil {
			return nil
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// relayPending leaves a peer's queued frames in their mailbox after a
// direct delivery failed. Messages stay queued for direct delivery too
// (the receiver drops duplicates); receipts and profiles are done.
func (s *Service) relayPending(peerID string) {
	clients := s.relaysFor(peerID)
	if len(clients) == 0 {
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
		if err := s.deposit(clients, to, sealed); err != nil {
			s.ev.Logf("relay %s: %v", it.ID, err)
			return
		}
		if f.Type == wire.TMessage {
			next := it
			next.Relayed = true
			s.st.UpdateQueued(it, &next)
			if m, err := s.st.UpdateMessage(f.Message.ID, func(m *store.Message) {
				m.Unsent = false
				if m.Status < store.StatusSent {
					m.Status = store.StatusSent
				}
			}); err == nil {
				s.emitMessage(m)
			}
		} else {
			s.st.UpdateQueued(it, nil)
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

// relayLoop keeps one fetch loop running per mailbox in the settings.
func (s *Service) relayLoop() {
	running := map[relay.Link]context.CancelFunc{}
	for {
		want := map[relay.Link]bool{}
		for _, r := range s.Settings().Relays {
			want[relay.Link{URL: r.URL, Token: r.Token, Pin: r.Pin}] = true
		}
		for l, cancel := range running {
			if !want[l] {
				cancel()
				delete(running, l)
				s.mu.Lock()
				delete(s.relayStates, l.URL)
				s.mu.Unlock()
			}
		}
		for l := range want {
			if _, ok := running[l]; !ok {
				ctx, cancel := context.WithCancel(s.ctx)
				running[l] = cancel
				go s.fetchLoop(ctx, l)
			}
		}
		select {
		case <-s.ctx.Done():
			return
		case <-s.relayWake:
		}
	}
}

// fetchLoop long-polls one mailbox until ctx ends.
func (s *Service) fetchLoop(ctx context.Context, l relay.Link) {
	rc := relay.NewClient(l)
	var ack []string
	backoff := 5 * time.Second
	wait := time.Duration(0) // the first check answers at once, for the status
	for ctx.Err() == nil {
		envs, err := rc.Fetch(ctx, s.priv, ack, wait)
		if ctx.Err() != nil {
			return
		}
		wait = relayPoll
		s.mu.Lock()
		st := s.relayStates[l.URL]
		st.Checked, st.OK, st.Err = time.Now(), err == nil, ""
		if err != nil {
			st.Err = err.Error()
		}
		s.relayStates[l.URL] = st
		s.mu.Unlock()
		if s.ev.RelayStatus != nil {
			s.ev.RelayStatus()
		}
		if err != nil {
			s.ev.Logf("relay fetch %s: %v", l.URL, err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(2*time.Minute, backoff*2)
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
	reply, known := s.handleFrom(from, f)
	if !known {
		return true // a stranger's: drop it
	}
	if reply.Type == wire.TError {
		return reply.Error != "store failed"
	}
	if f.Type == wire.TMessage && f.Message != nil {
		// To the device that sent it, which stops sending it directly.
		s.queueDevice("delivered:"+f.Message.ID+"@"+from.String(), from.String(), wire.Frame{Type: wire.TDelivered, IDs: []string{f.Message.ID}})
	}
	return true
}

// markDelivered handles a delivery report for messages that went
// through the mailbox: they needn't be sent directly anymore.
func (s *Service) markDelivered(from, device string, ids []string) {
	var synced []string
	for _, id := range ids {
		changed := false
		m, err := s.st.UpdateMessage(id, func(m *store.Message) {
			if m.Outgoing && m.Peer == from {
				m.Unsent = false
			}
			if m.Outgoing && m.Peer == from && m.Status < store.StatusDelivered {
				m.Status, changed = store.StatusDelivered, true
			}
		})
		if err == nil && m.Peer == from {
			s.st.Dequeue("msg:" + id)
			s.st.Dequeue("msg:" + id + "@" + device)
			s.emitMessage(m)
			if changed {
				synced = append(synced, id)
			}
		}
	}
	if len(synced) > 0 {
		s.syncSiblings("sync-delivered:"+synced[0], &wire.Sync{Peer: from, Delivered: synced})
	}
}

// resumeDownloads fetches the attachments a device holds that are
// waiting, once it's reachable: offers that came through the mailbox
// while it was offline, and downloads that broke off.
func (s *Service) resumeDownloads(device string) {
	account := s.accountFor(device)
	if account == s.AccountID() {
		return // another device of this account: files on request only
	}
	msgs, err := s.st.Messages(account, 0, 300)
	if err != nil {
		return
	}
	for _, m := range msgs {
		a := m.Attachment
		if m.Outgoing || a == nil || a.State == store.TransferDone || s.fileSource(m) != device {
			continue
		}
		if a.State == store.TransferNone && !s.autoDownload(m) {
			continue
		}
		s.Download(m.ID)
	}
}
