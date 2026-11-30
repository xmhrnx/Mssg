// Package relay is an optional store-and-forward mailbox for when two
// contacts are never online at the same time. Peers still talk
// directly; only when a contact can't be reached do small frames (text
// messages and receipts) go to the contact's mailbox, signed by the
// sender and sealed to the recipient, so the relay sees nothing but an
// opaque blob addressed to a peer ID.
package relay

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"

	"filippo.io/edwards25519"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	"golang.org/x/crypto/nacl/box"
)

// MaxEnvelope bounds a sealed envelope.
const MaxEnvelope = 64 << 10

const signContext = "mssg-relay-envelope/v1\x00"

// inner is what's sealed: the frame, who sent it and their signature
// over it and the recipient, so it can't be replayed to someone else.
type inner struct {
	From  string `json:"from"`
	Frame []byte `json:"frame"`
	Sig   []byte `json:"sig"`
}

func signedBytes(to string, frame []byte) []byte {
	b := make([]byte, 0, len(signContext)+len(to)+1+len(frame))
	b = append(b, signContext...)
	b = append(b, to...)
	b = append(b, 0)
	return append(b, frame...)
}

// Seal signs frame with the sender's key and encrypts it to the
// recipient's peer ID.
func Seal(from crypto.PrivKey, to peer.ID, frame []byte) ([]byte, error) {
	fromID, err := peer.IDFromPrivateKey(from)
	if err != nil {
		return nil, err
	}
	sig, err := from.Sign(signedBytes(to.String(), frame))
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(inner{From: fromID.String(), Frame: frame, Sig: sig})
	if err != nil {
		return nil, err
	}
	pub, err := curvePublic(to)
	if err != nil {
		return nil, err
	}
	sealed, err := box.SealAnonymous(nil, plain, pub, rand.Reader)
	if err != nil {
		return nil, err
	}
	if len(sealed) > MaxEnvelope {
		return nil, fmt.Errorf("relay: envelope of %d bytes is too large", len(sealed))
	}
	return sealed, nil
}

// ErrBadEnvelope is returned for envelopes that don't open or verify.
var ErrBadEnvelope = errors.New("relay: envelope failed to open or verify")

// Open decrypts an envelope with the recipient's key and checks the
// sender's signature, returning who sent it and the frame.
func Open(self crypto.PrivKey, sealed []byte) (peer.ID, []byte, error) {
	selfID, err := peer.IDFromPrivateKey(self)
	if err != nil {
		return "", nil, err
	}
	pub, priv, err := curveKeys(self)
	if err != nil {
		return "", nil, err
	}
	plain, ok := box.OpenAnonymous(nil, sealed, pub, priv)
	if !ok {
		return "", nil, ErrBadEnvelope
	}
	var in inner
	if err := json.Unmarshal(plain, &in); err != nil {
		return "", nil, ErrBadEnvelope
	}
	from, err := peer.Decode(in.From)
	if err != nil {
		return "", nil, ErrBadEnvelope
	}
	sender, err := from.ExtractPublicKey()
	if err != nil {
		return "", nil, ErrBadEnvelope
	}
	valid, err := sender.Verify(signedBytes(selfID.String(), in.Frame), in.Sig)
	if err != nil || !valid {
		return "", nil, ErrBadEnvelope
	}
	return from, in.Frame, nil
}

// curvePublic converts a peer's Ed25519 key to X25519 for sealing.
func curvePublic(id peer.ID) (*[32]byte, error) {
	pk, err := id.ExtractPublicKey()
	if err != nil {
		return nil, fmt.Errorf("relay: %s has no embedded key: %w", id, err)
	}
	if pk.Type() != crypto.Ed25519 {
		return nil, fmt.Errorf("relay: %s doesn't use an Ed25519 key", id)
	}
	raw, err := pk.Raw()
	if err != nil {
		return nil, err
	}
	p, err := new(edwards25519.Point).SetBytes(raw)
	if err != nil {
		return nil, err
	}
	var out [32]byte
	copy(out[:], p.BytesMontgomery())
	return &out, nil
}

// curveKeys converts this device's Ed25519 key pair to X25519.
func curveKeys(k crypto.PrivKey) (*[32]byte, *[32]byte, error) {
	if k.Type() != crypto.Ed25519 {
		return nil, nil, fmt.Errorf("relay: only Ed25519 identities can use a mailbox")
	}
	raw, err := k.Raw() // seed || public key
	if err != nil {
		return nil, nil, err
	}
	h := sha512.Sum512(raw[:32])
	var priv [32]byte
	copy(priv[:], h[:32])
	priv[0] &= 248
	priv[31] &= 127
	priv[31] |= 64
	id, err := peer.IDFromPrivateKey(k)
	if err != nil {
		return nil, nil, err
	}
	pub, err := curvePublic(id)
	if err != nil {
		return nil, nil, err
	}
	return pub, &priv, nil
}
