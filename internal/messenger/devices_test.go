package messenger

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// newBlankPeer is a device without an account, as on first start.
func newBlankPeer(t *testing.T) (*Service, *recorder) {
	t.Helper()
	dir := t.TempDir()
	key, _ := store.NewKey()
	testKeys.Store(dir, key)
	st, err := store.Open(filepath.Join(dir, "db"), key)
	if err != nil {
		t.Fatal(err)
	}
	return startPeer(t, st, dir)
}

func connect(t *testing.T, a, b *Service) {
	t.Helper()
	card, err := a.MyCard()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.AddFromCard(card); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "handshake", func() bool {
		c, err := b.st.Contact(a.ID())
		return err == nil && c.Confirmed
	})
}

// link adds dev to owner's account the way the wormhole would.
func link(t *testing.T, owner, dev *Service) {
	t.Helper()
	req := wire.LinkRequest{Device: dev.DeviceID(), Name: "Laptop", Addrs: dev.node.Addrs()}
	b, err := owner.linkBundle(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := dev.adoptAccount(b); err != nil {
		t.Fatal(err)
	}
	if err := owner.commitLink(req, b.Devices); err != nil {
		t.Fatal(err)
	}
}

func TestLinkedDevices(t *testing.T) {
	alice, _ := newPeer(t, "Alice")
	bob, bobRec := newPeer(t, "Bob")
	laptop, _ := newBlankPeer(t)
	if laptop.HasAccount() {
		t.Fatal("a blank device has an account")
	}
	connect(t, alice, bob)
	before, err := bob.SendText(alice.ID(), "before the laptop")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first message", func() bool {
		_, err := alice.st.Message(before.ID)
		return err == nil
	})

	link(t, alice, laptop)
	if laptop.ID() != alice.ID() || laptop.DeviceID() == alice.DeviceID() {
		t.Fatalf("laptop account %s device %s", laptop.ID(), laptop.DeviceID())
	}
	if laptop.Profile().Name != "Alice" {
		t.Fatalf("laptop profile %+v", laptop.Profile())
	}
	if _, err := laptop.st.Contact(bob.ID()); err != nil {
		t.Fatal("laptop has no contact:", err)
	}
	waitFor(t, "history on the laptop", func() bool {
		_, err := laptop.st.Message(before.ID)
		return err == nil
	})
	waitFor(t, "bob to learn the laptop", func() bool {
		return len(bob.devicesOf(alice.ID())) == 2
	})

	// Bob's message reaches both of Alice's devices.
	m, _ := bob.SendText(alice.ID(), "to both")
	waitFor(t, "phone and laptop", func() bool {
		a, e1 := alice.st.Message(m.ID)
		l, e2 := laptop.st.Message(m.ID)
		return e1 == nil && e2 == nil && a.Peer == bob.ID() && l.Peer == bob.ID()
	})

	// The laptop writes as Alice; the phone sees it as sent.
	out, err := laptop.SendText(bob.ID(), "from the laptop")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "bob gets it from alice", func() bool {
		got, err := bob.st.Message(out.ID)
		return err == nil && got.Peer == alice.ID() && !got.Outgoing
	})
	waitFor(t, "phone gets the sent copy", func() bool {
		got, err := alice.st.Message(out.ID)
		return err == nil && got.Outgoing && got.Peer == bob.ID()
	})
	bob.SetActiveChat(alice.ID())
	waitFor(t, "read on the phone", func() bool {
		got, err := alice.st.Message(out.ID)
		return err == nil && got.Status == store.StatusRead
	})

	// A file the laptop sent downloads on the phone from the laptop.
	data := bytes.Repeat([]byte("x"), 100_000)
	fm, err := laptop.SendFile(bob.ID(), bytes.NewReader(data), FileMeta{Name: "a.bin"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "file record on the phone", func() bool {
		_, err := alice.st.Message(fm.ID)
		return err == nil
	})
	go alice.Download(fm.ID)
	waitFor(t, "phone downloads from the laptop", func() bool {
		got, err := alice.st.Message(fm.ID)
		return err == nil && got.Attachment.State == store.TransferDone
	})
	_ = bobRec

	// Removing the laptop tells it, and Bob stops sending to it.
	unlinked := make(chan struct{})
	laptop.ev.Unlinked = func() { close(unlinked) }
	if err := alice.RemoveDevice(laptop.DeviceID()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "laptop told", func() bool {
		select {
		case <-unlinked:
			return true
		default:
			return false
		}
	})
	waitFor(t, "bob forgets the laptop", func() bool {
		return len(bob.devicesOf(alice.ID())) == 1
	})
}

// TestLinkThroughWormhole links a device the way the app does. Needs a
// wormhole server: MSSG_WORMHOLE_URL.
func TestLinkThroughWormhole(t *testing.T) {
	if os.Getenv("MSSG_WORMHOLE_URL") == "" {
		t.Skip("set MSSG_WORMHOLE_URL to a wormhole mailbox server")
	}
	alice, _ := newPeer(t, "Alice")
	laptop, _ := newBlankPeer(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	wait, err := laptop.StartLink(ctx, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	req, err := alice.ReadLinkRequest(ctx, wait.Code)
	if err != nil {
		t.Fatal(err)
	}
	if req.Name != "Laptop" || req.Device != laptop.DeviceID() {
		t.Fatalf("request %+v", req)
	}
	if err := alice.ApproveLink(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := <-wait.Done; err != nil {
		t.Fatal(err)
	}
	if laptop.ID() != alice.ID() || len(alice.OwnDevices().Devices) != 2 {
		t.Fatalf("laptop %s alice %s devices %d", laptop.ID(), alice.ID(), len(alice.OwnDevices().Devices))
	}
}
