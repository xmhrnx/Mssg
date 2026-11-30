package relay

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

// AuthWindow is how far a fetch request's clock may be from the relay's.
const AuthWindow = 5 * time.Minute

// FetchRequest asks for a mailbox's envelopes, acknowledging (deleting)
// ones already handled. It's signed by the mailbox owner's key.
type FetchRequest struct {
	Peer string   `json:"peer"`
	Time int64    `json:"ts"` // unix seconds
	Ack  []string `json:"ack,omitempty"`
	Wait int      `json:"wait,omitempty"` // seconds to hold the request open for new mail
	Sig  []byte   `json:"sig"`
}

func (r FetchRequest) signed() []byte {
	return []byte("mssg-relay-fetch/v1\n" + r.Peer + "\n" + strconv.FormatInt(r.Time, 10) + "\n" +
		strings.Join(r.Ack, ",") + "\n" + strconv.Itoa(r.Wait))
}

// Sign fills in the request's peer, time and signature.
func (r *FetchRequest) Sign(k crypto.PrivKey) error {
	id, err := peer.IDFromPrivateKey(k)
	if err != nil {
		return err
	}
	r.Peer, r.Time = id.String(), time.Now().Unix()
	r.Sig, err = k.Sign(r.signed())
	return err
}

// Verify checks the signature against the key in the peer ID and the clock.
func (r FetchRequest) Verify(now time.Time) error {
	id, err := peer.Decode(r.Peer)
	if err != nil {
		return fmt.Errorf("bad peer ID")
	}
	pk, err := id.ExtractPublicKey()
	if err != nil {
		return fmt.Errorf("peer ID has no embedded key")
	}
	if d := now.Sub(time.Unix(r.Time, 0)); d > AuthWindow || d < -AuthWindow {
		return fmt.Errorf("clock differs from the relay's by %s", d.Round(time.Second))
	}
	ok, err := pk.Verify(r.signed(), r.Sig)
	if err != nil || !ok {
		return fmt.Errorf("bad signature")
	}
	return nil
}

// Envelope is one stored item.
type Envelope struct {
	ID   string `json:"id"`
	Data []byte `json:"data"`
	At   int64  `json:"at"`
}

// FetchResponse lists the waiting envelopes, oldest first.
type FetchResponse struct {
	Envelopes []Envelope `json:"envelopes"`
}
