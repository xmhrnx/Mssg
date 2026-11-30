package messenger

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/p2p"
	"github.com/xmhrnx/mssg/internal/relay"
	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

type recorder struct {
	mu       sync.Mutex
	msgs     map[string]store.Message
	redeemed chan store.Contact
}

func newPeer(t *testing.T, name string) (*Service, *recorder) {
	return newPeerIn(t, name, t.TempDir())
}

var testKeys sync.Map // dir -> database key, so a peer can restart

func newPeerIn(t *testing.T, name, dir string) (*Service, *recorder) {
	t.Helper()
	key, _ := store.NewKey()
	testKeys.Store(dir, key)
	st, err := store.Open(filepath.Join(dir, "db"), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveProfile(store.Profile{Name: name, Rev: 1}); err != nil {
		t.Fatal(err)
	}
	return startPeer(t, st, dir)
}

func reopenPeer(t *testing.T, dir string) (*Service, *recorder) {
	t.Helper()
	key, _ := testKeys.Load(dir)
	st, err := store.Open(filepath.Join(dir, "db"), key.([]byte))
	if err != nil {
		t.Fatal(err)
	}
	return startPeer(t, st, dir)
}

func startPeer(t *testing.T, st *store.Store, dir string) (*Service, *recorder) {
	t.Helper()
	rec := &recorder{msgs: map[string]store.Message{}, redeemed: make(chan store.Contact, 1)}
	s, err := New(context.Background(), Options{
		Store: st, DataDir: dir,
		Node: &p2p.Config{Bootstrap: []peer.AddrInfo{}, NoMDNS: true},
		Events: Events{
			Message: func(m store.Message) {
				rec.mu.Lock()
				rec.msgs[m.ID] = m
				rec.mu.Unlock()
			},
			InviteRedeemed: func(c store.Contact) { rec.redeemed <- c },
			Logf:           t.Logf,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); st.Close() })
	return s, rec
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestHandshakeMessagesAndFiles(t *testing.T) {
	alice, _ := newPeer(t, "Alice")
	bob, bobRec := newPeer(t, "Bob")

	card, err := alice.MyCard()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.AddFromCard(card); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "alice to know bob", func() bool {
		_, err := alice.st.Contact(bob.ID())
		return err == nil
	})
	got, _ := alice.st.Contact(bob.ID())
	if got.Name != "Bob" || !got.Confirmed {
		t.Fatalf("alice's contact: %+v", got)
	}
	waitFor(t, "bob's contact confirmed", func() bool {
		c, err := bob.st.Contact(alice.ID())
		return err == nil && c.Confirmed && c.Name == "Alice"
	})

	m, err := bob.SendText(alice.ID(), "hello 👋")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "delivery", func() bool {
		bobRec.mu.Lock()
		defer bobRec.mu.Unlock()
		return bobRec.msgs[m.ID].Status == store.StatusDelivered
	})
	in, err := alice.st.Message(m.ID)
	if err != nil || in.Text != "hello 👋" || in.Outgoing {
		t.Fatalf("alice got %+v, %v", in, err)
	}
	alice.SetActiveChat(bob.ID())
	waitFor(t, "read receipt", func() bool {
		bobRec.mu.Lock()
		defer bobRec.mu.Unlock()
		return bobRec.msgs[m.ID].Status == store.StatusRead
	})

	data := bytes.Repeat([]byte("mssg-file-"), 300_000) // 3 MB: past auto-download for files
	fm, err := alice.SendFile(bob.ID(), bytes.NewReader(data), FileMeta{Name: "../notes.bin"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "file offer", func() bool {
		_, err := bob.st.Message(fm.ID)
		return err == nil
	})
	go bob.Download(fm.ID)
	waitFor(t, "download", func() bool {
		bm, err := bob.st.Message(fm.ID)
		return err == nil && bm.Attachment.State == store.TransferDone
	})
	bm, _ := bob.st.Message(fm.ID)
	if filepath.Base(bm.Attachment.Path) != "notes.bin" {
		t.Fatalf("path %q", bm.Attachment.Path)
	}
	b, err := os.ReadFile(bm.Attachment.Path)
	if err != nil || !bytes.Equal(b, data) {
		t.Fatalf("downloaded file differs: %v", err)
	}
}

func TestOfflineQueue(t *testing.T) {
	alice, _ := newPeer(t, "Alice")
	bob, bobRec := newPeer(t, "Bob")
	card, _ := alice.MyCard()
	bob.AddFromCard(card)
	waitFor(t, "handshake", func() bool {
		c, err := bob.st.Contact(alice.ID())
		return err == nil && c.Confirmed
	})
	// Alice goes away: Bob's message waits in the outbox.
	aliceID := alice.ID()
	alice.Close()
	m, _ := bob.SendText(aliceID, "are you there?")
	time.Sleep(time.Second)
	bobRec.mu.Lock()
	status := bobRec.msgs[m.ID].Status
	bobRec.mu.Unlock()
	if status != store.StatusPending {
		t.Fatalf("status %v", status)
	}
	items, _ := bob.st.Outbox(aliceID)
	if len(items) == 0 {
		t.Fatal("not queued")
	}
}

func TestInviteTokenSingleUse(t *testing.T) {
	alice, _ := newPeer(t, "Alice")
	card, _ := alice.MyCard()
	ok, _ := alice.st.TakeInvite(card.Token)
	if !ok {
		t.Fatal("fresh token rejected")
	}
	ok, _ = alice.st.TakeInvite(card.Token)
	if ok {
		t.Fatal("token accepted twice")
	}
}

// TestMailboxRelay: Bob is offline when Alice writes; her text and a
// file offer wait in the relay, Bob gets both when he comes up without
// Alice, and the file downloads directly once Alice is back.
func TestMailboxRelay(t *testing.T) {
	srv, err := relay.NewServer(filepath.Join(t.TempDir(), "relay.db"), relay.ServerOptions{Token: "family"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(func() { ts.Close(); srv.Close() })

	aliceDir := t.TempDir()
	alice, aliceRec := newPeerIn(t, "Alice", aliceDir)
	if err := alice.SetRelay(relay.Link{URL: ts.URL, Token: "family"}); err != nil {
		t.Fatal(err)
	}
	bobDir := t.TempDir()
	bob, _ := newPeerIn(t, "Bob", bobDir)
	card, _ := alice.MyCard()
	if card.Relay == nil || card.Relay.URL != ts.URL {
		t.Fatalf("card relay %+v", card.Relay)
	}
	bob.AddFromCard(card)
	waitFor(t, "handshake", func() bool {
		c, err := alice.st.Contact(bob.ID())
		return err == nil && c.Confirmed && c.RelayURL == ts.URL
	})
	if got := bob.Settings().RelayFrom; got != "Alice" {
		t.Fatalf("bob didn't adopt the relay: %q", got)
	}
	bobID := bob.ID()
	bob.Close()
	bob.st.Close()

	text, _ := alice.SendText(bobID, "call me when you see this ❤️")
	data := bytes.Repeat([]byte("photo"), 200_000)
	file, _ := alice.SendFile(bobID, bytes.NewReader(data), FileMeta{Name: "beach.jpg", MIME: "image/jpeg"})
	waitFor(t, "relayed", func() bool {
		aliceRec.mu.Lock()
		defer aliceRec.mu.Unlock()
		return aliceRec.msgs[text.ID].Status == store.StatusSent && aliceRec.msgs[file.ID].Status == store.StatusSent
	})

	// Alice goes offline too; Bob comes back and reads his mailbox.
	alice.Close()
	alice.st.Close()
	bob2, _ := reopenPeer(t, bobDir)
	waitFor(t, "text from the relay", func() bool {
		m, err := bob2.st.Message(text.ID)
		return err == nil && m.Text == text.Text
	})
	offer, err := bob2.st.Message(file.ID)
	if err != nil || offer.Attachment == nil || offer.Attachment.Size != int64(len(data)) || offer.Attachment.State == store.TransferDone {
		t.Fatalf("file offer: %+v %v", offer.Attachment, err)
	}

	// Alice comes back: the file comes straight from her device, and
	// she learns both arrived.
	alice2, _ := reopenPeer(t, aliceDir)
	waitFor(t, "direct download", func() bool {
		m, err := bob2.st.Message(file.ID)
		return err == nil && m.Attachment.State == store.TransferDone
	})
	got, _ := bob2.st.Message(file.ID)
	if b, _ := os.ReadFile(got.Attachment.Path); !bytes.Equal(b, data) {
		t.Fatal("downloaded file differs")
	}
	waitFor(t, "delivered", func() bool {
		m, err := alice2.st.Message(text.ID)
		return err == nil && m.Status >= store.StatusDelivered
	})
}

func TestAdoptedRelayFollowsItsSource(t *testing.T) {
	alice, _ := newPeer(t, "Alice")
	bob, _ := newPeer(t, "Bob")
	alice.SetRelay(relay.Link{URL: "https://one.example:8443", Token: "a"})
	card, _ := alice.MyCard()
	bob.AddFromCard(card)
	if got := bob.Settings().RelayURL; got != "https://one.example:8443" {
		t.Fatalf("adopted %q", got)
	}
	bob.learnRelay(alice.ID(), "Alice", &wire.Relay{URL: "https://two.example:8443", Token: "b", Pin: "p"})
	if set := bob.Settings(); set.RelayURL != "https://two.example:8443" || set.RelayPin != "p" {
		t.Fatalf("didn't follow: %+v", set)
	}
	bob.learnRelay("someone-else", "Eve", &wire.Relay{URL: "https://eve.example"})
	if got := bob.Settings().RelayURL; got != "https://two.example:8443" {
		t.Fatalf("taken over by another contact: %q", got)
	}
}

// TestUnsentRetriedOnReopen: with the contact off and no working relay
// the message shows as not sent; once the contact is back it's sent,
// and a message stored without its outbox entry is recovered.
func TestUnsentRetriedOnReopen(t *testing.T) {
	aliceDir, bobDir := t.TempDir(), t.TempDir()
	alice, aliceRec := newPeerIn(t, "Alice", aliceDir)
	bob, _ := newPeerIn(t, "Bob", bobDir)
	// A relay that's down: deposits fail.
	alice.SetRelay(relay.Link{URL: "https://127.0.0.1:1", Token: "x"})
	card, _ := alice.MyCard()
	bob.AddFromCard(card)
	waitFor(t, "handshake", func() bool {
		c, err := alice.st.Contact(bob.ID())
		return err == nil && c.Confirmed
	})
	bobID := bob.ID()
	bob.Close()
	bob.st.Close()

	m, _ := alice.SendText(bobID, "are you there?")
	waitFor(t, "marked unsent", func() bool {
		aliceRec.mu.Lock()
		defer aliceRec.mu.Unlock()
		got := aliceRec.msgs[m.ID]
		return got.Unsent && got.Status == store.StatusPending
	})
	// The app stopped between storing a message and queueing it.
	lost := store.Message{ID: "lost-1", Peer: bobID, Outgoing: true, Time: time.Now(), Kind: store.KindText, Text: "second", Status: store.StatusPending}
	alice.st.AddMessage(&lost)
	alice.Close()
	alice.st.Close()

	// Both apps open again.
	bob2, _ := reopenPeer(t, bobDir)
	alice2, _ := reopenPeer(t, aliceDir)
	alice2.Refresh()
	for _, id := range []string{m.ID, "lost-1"} {
		waitFor(t, "delivered "+id, func() bool {
			got, err := alice2.st.Message(id)
			return err == nil && got.Status >= store.StatusDelivered && !got.Unsent
		})
		if _, err := bob2.st.Message(id); err != nil {
			t.Fatalf("bob missing %s", id)
		}
	}
}
