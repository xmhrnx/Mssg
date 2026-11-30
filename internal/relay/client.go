package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

// Client talks to one relay.
type Client struct {
	URL   string // e.g. https://203.0.113.7:8443
	Token string
	Pin   string // the relay certificate's fingerprint, if self-made
	HTTP  *http.Client
}

// NewClient makes a client for a relay link.
func NewClient(l Link) *Client {
	return &Client{URL: l.URL, Token: l.Token, Pin: l.Pin, HTTP: HTTPClient(l.Pin)}
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return HTTPClient(c.Pin)
}

func (c *Client) url(path string) string { return strings.TrimRight(c.URL, "/") + path }

// Deposit leaves a sealed envelope in a peer's mailbox.
func (c *Client) Deposit(ctx context.Context, to peer.ID, sealed []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/v1/mail/"+to.String()), bytes.NewReader(sealed))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("relay: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

// Fetch returns this device's waiting envelopes after deleting the
// acknowledged ones, holding the request open up to wait for new mail.
func (c *Client) Fetch(ctx context.Context, self crypto.PrivKey, ack []string, wait time.Duration) ([]Envelope, error) {
	fr := FetchRequest{Ack: ack, Wait: int(wait / time.Second)}
	if err := fr.Sign(self); err != nil {
		return nil, err
	}
	body, err := json.Marshal(fr)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/v1/fetch"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("relay: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	var out FetchResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return out.Envelopes, nil
}
