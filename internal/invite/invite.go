// Package invite carries contact cards through a magic wormhole: one
// side gets a short code ("7-guitarist-revenge") and reads it to the
// other, and the PAKE-encrypted rendezvous hands over the card. After
// that the peers talk directly over libp2p and never need it again.
package invite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"strings"

	"github.com/psanford/wormhole-william/wormhole"

	"github.com/xmhrnx/mssg/internal/wire"
)

// AppID keeps this app's codes apart from other wormhole apps.
const AppID = "mssg.app/contact-invite/v1"

// RendezvousEnv names an environment variable that points the app at a
// self-hosted wormhole mailbox server instead of the public one.
const RendezvousEnv = "MSSG_WORMHOLE_URL"

// LinkAppID keeps device-link codes apart from contact invites.
const LinkAppID = "mssg.app/device-link/v1"

func client() *wormhole.Client { return clientFor(AppID) }

func clientFor(appID string) *wormhole.Client {
	return &wormhole.Client{AppID: appID, PassPhraseComponentLength: 2, RendezvousURL: os.Getenv(RendezvousEnv)}
}

// Offer is an invite waiting to be redeemed.
type Offer struct {
	// Code is what the other person types.
	Code string
	// Done reports once the other side read the card, or failed to.
	Done <-chan error
}

// NewReturnCode makes a code for the return wormhole: a random
// nameplate and a long random password, never shown to anyone.
func NewReturnCode() string {
	b := make([]byte, 16)
	rand.Read(b)
	n, _ := rand.Int(rand.Reader, big.NewInt(9_000_000))
	return fmt.Sprintf("%d-%s", 1_000_000+n.Int64(), hex.EncodeToString(b))
}

// Send publishes a card and returns its code, or sends it under code
// when one is given. The wormhole stays open until the other side
// reads it or ctx ends.
func Send(ctx context.Context, card wire.Card, fixed ...string) (Offer, error) {
	return sendJSON(ctx, client(), card, fixed...)
}

// SendLink offers a device-link message (a request, or the account
// sent back) under a code, or under fixed when one is given.
func SendLink(ctx context.Context, v any, fixed ...string) (Offer, error) {
	return sendJSON(ctx, clientFor(LinkAppID), v, fixed...)
}

// ReceiveLink reads a device-link message into v.
func ReceiveLink(ctx context.Context, code string, v any) error {
	b, err := receiveText(ctx, clientFor(LinkAppID), NormalizeCode(code), 8<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("this code isn't for linking a device")
	}
	return nil
}

func sendJSON(ctx context.Context, c *wormhole.Client, v any, fixed ...string) (Offer, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return Offer{}, err
	}
	var opts []wormhole.SendOption
	if len(fixed) > 0 && fixed[0] != "" {
		opts = append(opts, wormhole.WithCode(fixed[0]))
	}
	code, results, err := c.SendText(ctx, string(b), opts...)
	if err != nil {
		return Offer{}, fmt.Errorf("open wormhole: %w", err)
	}
	done := make(chan error, 1)
	go func() {
		select {
		case r, ok := <-results:
			switch {
			case !ok:
				done <- fmt.Errorf("wormhole closed")
			case r.Error != nil:
				done <- r.Error
			default:
				done <- nil
			}
		case <-ctx.Done():
			done <- ctx.Err()
		}
	}()
	return Offer{Code: code, Done: done}, nil
}

// NormalizeCode tidies a typed code: spaces become dashes, case folds.
func NormalizeCode(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	code = strings.Join(strings.Fields(code), "-")
	return code
}

// Receive redeems a code and returns the card it carried.
func Receive(ctx context.Context, code string) (wire.Card, error) {
	code = NormalizeCode(code)
	return receive(ctx, code)
}

// ReceiveReturn waits for the card sent back on a return code.
func ReceiveReturn(ctx context.Context, code string) (wire.Card, error) {
	return receive(ctx, code)
}

func receive(ctx context.Context, code string) (wire.Card, error) {
	b, err := receiveText(ctx, client(), code, 64<<10)
	if err != nil {
		return wire.Card{}, err
	}
	var card wire.Card
	if err := json.Unmarshal(b, &card); err != nil || card.PeerID == "" {
		return wire.Card{}, fmt.Errorf("this code isn't a contact invite")
	}
	return card, nil
}

func receiveText(ctx context.Context, c *wormhole.Client, code string, limit int64) ([]byte, error) {
	if !strings.Contains(code, "-") {
		return nil, fmt.Errorf("a code looks like 7-guitarist-revenge")
	}
	msg, err := c.Receive(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("redeem code: %w", err)
	}
	if msg.Type != wormhole.TransferText {
		msg.Reject()
		return nil, fmt.Errorf("this code isn't from Mssg")
	}
	b, err := io.ReadAll(io.LimitReader(msg, limit))
	if err != nil {
		return nil, fmt.Errorf("read code: %w", err)
	}
	return b, nil
}
