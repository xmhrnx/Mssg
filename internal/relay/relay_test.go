package relay

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func testKey(t *testing.T) (crypto.PrivKey, peer.ID) {
	t.Helper()
	k, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := peer.IDFromPrivateKey(k)
	return k, id
}

func TestSealOpen(t *testing.T) {
	alice, aliceID := testKey(t)
	bob, bobID := testKey(t)
	mallory, _ := testKey(t)
	sealed, err := Seal(alice, bobID, []byte("hi mom"))
	if err != nil {
		t.Fatal(err)
	}
	from, frame, err := Open(bob, sealed)
	if err != nil || from != aliceID || string(frame) != "hi mom" {
		t.Fatalf("open: %v %s %q", err, from, frame)
	}
	if _, _, err := Open(mallory, sealed); err == nil {
		t.Fatal("someone else opened it")
	}
	sealed[len(sealed)-1] ^= 1
	if _, _, err := Open(bob, sealed); err == nil {
		t.Fatal("tampered envelope opened")
	}
}

func TestServerRoundTrip(t *testing.T) {
	srv, err := NewServer(filepath.Join(t.TempDir(), "relay.db"), ServerOptions{Token: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()
	alice, _ := testKey(t)
	bob, bobID := testKey(t)
	ctx := context.Background()

	bad := &Client{URL: ts.URL, Token: "wrong"}
	if err := bad.Deposit(ctx, bobID, []byte("x")); err == nil {
		t.Fatal("deposit without the token accepted")
	}
	c := &Client{URL: ts.URL, Token: "secret"}
	sealed, _ := Seal(alice, bobID, []byte("one"))
	if err := c.Deposit(ctx, bobID, sealed); err != nil {
		t.Fatal(err)
	}
	// Someone else can't read Bob's mailbox.
	if _, err := c.Fetch(ctx, alice, nil, 0); err != nil {
		t.Fatal(err)
	}
	envs, err := (&Client{URL: ts.URL}).Fetch(ctx, bob, nil, 0)
	if err != nil || len(envs) != 1 {
		t.Fatalf("fetch: %v %d", err, len(envs))
	}
	// Acknowledged mail is gone; a long poll wakes on new mail.
	done := make(chan []Envelope, 1)
	go func() {
		e, _ := c.Fetch(ctx, bob, []string{envs[0].ID}, 20*time.Second)
		done <- e
	}()
	time.Sleep(300 * time.Millisecond)
	sealed2, _ := Seal(alice, bobID, []byte("two"))
	start := time.Now()
	c.Deposit(ctx, bobID, sealed2)
	select {
	case e := <-done:
		if len(e) != 1 || time.Since(start) > 3*time.Second {
			t.Fatalf("long poll got %d after %s", len(e), time.Since(start))
		}
		_, frame, _ := Open(bob, e[0].Data)
		if string(frame) != "two" {
			t.Fatalf("got %q", frame)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("long poll didn't wake")
	}
}

func TestMailKeepsOrder(t *testing.T) {
	srv, err := NewServer(filepath.Join(t.TempDir(), "relay.db"), ServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()
	alice, _ := testKey(t)
	bob, bobID := testKey(t)
	c := &Client{URL: ts.URL}
	for _, s := range []string{"1", "2", "3", "4", "5"} {
		sealed, _ := Seal(alice, bobID, []byte(s))
		if err := c.Deposit(context.Background(), bobID, sealed); err != nil {
			t.Fatal(err)
		}
	}
	envs, _ := c.Fetch(context.Background(), bob, nil, 0)
	got := ""
	for _, e := range envs {
		_, f, _ := Open(bob, e.Data)
		got += string(f)
	}
	if got != "12345" {
		t.Fatalf("order %q", got)
	}
}

func TestStaleSignatureRejected(t *testing.T) {
	bob, _ := testKey(t)
	var fr FetchRequest
	fr.Sign(bob)
	if err := fr.Verify(time.Now().Add(10 * time.Minute)); err == nil {
		t.Fatal("old request accepted")
	}
	fr.Ack = []string{"x"}
	if err := fr.Verify(time.Now()); err == nil {
		t.Fatal("altered request accepted")
	}
}

func TestLinkRoundTrip(t *testing.T) {
	l := Link{URL: "https://203.0.113.7:8443", Token: "tok-en_1", Pin: "abcDEF_-123"}
	for _, s := range []string{l.String(), l.AppURL()} {
		got, err := ParseLink(s)
		if err != nil || got != l {
			t.Fatalf("%s: %+v %v", s, got, err)
		}
	}
	got, _ := ParseLink("203.0.113.7:8443")
	if got.URL != "https://203.0.113.7:8443" {
		t.Fatal(got.URL)
	}
}

func TestPinnedTLS(t *testing.T) {
	dir := t.TempDir()
	cert, pin, err := SelfCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, pin2, _ := SelfCertificate(dir); pin2 != pin {
		t.Fatal("certificate not kept across restarts")
	}
	srv, _ := NewServer(filepath.Join(dir, "relay.db"), ServerOptions{})
	defer srv.Close()
	ts := httptest.NewUnstartedServer(srv)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	defer ts.Close()
	bob, _ := testKey(t)
	if _, err := NewClient(Link{URL: ts.URL, Pin: pin}).Fetch(context.Background(), bob, nil, 0); err != nil {
		t.Fatalf("pinned fetch: %v", err)
	}
	if _, err := NewClient(Link{URL: ts.URL, Pin: "wrong"}).Fetch(context.Background(), bob, nil, 0); err == nil {
		t.Fatal("wrong pin accepted")
	}
	if _, err := NewClient(Link{URL: ts.URL}).Fetch(context.Background(), bob, nil, 0); err == nil {
		t.Fatal("self-made certificate accepted without a pin")
	}
}

func TestMailboxCapDropsOldestOnly(t *testing.T) {
	srv, err := NewServer(filepath.Join(t.TempDir(), "relay.db"), ServerOptions{MaxPerMailbox: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()
	alice, _ := testKey(t)
	bob, bobID := testKey(t)
	c := &Client{URL: ts.URL}
	for _, s := range []string{"1", "2", "3", "4", "5"} {
		sealed, _ := Seal(alice, bobID, []byte(s))
		if err := c.Deposit(context.Background(), bobID, sealed); err != nil {
			t.Fatal(err)
		}
	}
	envs, _ := c.Fetch(context.Background(), bob, nil, 0)
	got := ""
	for _, e := range envs {
		_, f, _ := Open(bob, e.Data)
		got += string(f)
	}
	if got != "345" {
		t.Fatalf("kept %q", got)
	}
}
