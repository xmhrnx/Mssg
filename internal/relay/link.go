package relay

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Link is everything an app needs to use a relay, written as one line
// to paste: https://host:port#t=<token>&p=<pin>.
type Link struct {
	URL   string // https://host:port
	Token string // the access token for leaving mail
	// Pin is the fingerprint of the relay's own certificate, when it
	// made one itself; the app then trusts that certificate and no
	// other. Empty for a relay with a certificate from a public CA.
	Pin string
}

// String writes the link.
func (l Link) String() string {
	frag := url.Values{}
	if l.Token != "" {
		frag.Set("t", l.Token)
	}
	if l.Pin != "" {
		frag.Set("p", l.Pin)
	}
	if len(frag) == 0 {
		return l.URL
	}
	return l.URL + "#" + frag.Encode()
}

// AppScheme is the URL scheme that opens the app; the relay's QR code
// carries its link in it, so scanning it with the phone's camera sets
// the relay up.
const AppScheme = "mssg"

// AppURL is the link as an app link: mssg://relay?u=…&t=…&p=….
func (l Link) AppURL() string {
	q := url.Values{"u": {l.URL}}
	if l.Token != "" {
		q.Set("t", l.Token)
	}
	if l.Pin != "" {
		q.Set("p", l.Pin)
	}
	return AppScheme + "://relay?" + q.Encode()
}

// ParseLink reads a link as the relay prints it, or its app link. A bare
// host:port is taken as https.
func ParseLink(s string) (Link, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Link{}, nil
	}
	if strings.HasPrefix(s, AppScheme+"://") {
		u, err := url.Parse(s)
		if err != nil || u.Host != "relay" {
			return Link{}, errors.New("not a relay link")
		}
		q := u.Query()
		l, err := ParseLink(q.Get("u"))
		if err != nil {
			return Link{}, err
		}
		l.Token, l.Pin = q.Get("t"), q.Get("p")
		return l, nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return Link{}, errors.New("a relay link looks like https://1.2.3.4:8443#t=…&p=…")
	}
	// Plain http would send the access token in the clear; it's only
	// allowed to this machine, for testing.
	if u.Scheme != "https" && !(u.Scheme == "http" && isLocal(u.Hostname())) {
		return Link{}, fmt.Errorf("relay links start with https://")
	}
	frag, _ := url.ParseQuery(u.Fragment)
	l := Link{Token: frag.Get("t"), Pin: frag.Get("p")}
	u.Fragment, u.RawFragment = "", ""
	l.URL = strings.TrimRight(u.String(), "/")
	return l, nil
}

func isLocal(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// Fingerprint is a certificate's pin: the first 128 bits of its SHA-256.
func Fingerprint(certDER []byte) string {
	sum := sha256.Sum256(certDER)
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

var (
	clientsMu sync.Mutex
	clients   = map[string]*http.Client{}
)

// HTTPClient returns a client for a relay: with a pin it accepts only the
// certificate with that fingerprint; without, the system's usual checks.
func HTTPClient(pin string) *http.Client {
	clientsMu.Lock()
	defer clientsMu.Unlock()
	if c, ok := clients[pin]; ok {
		return c
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if pin != "" {
		tr.TLSClientConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
			// The usual chain and name checks don't apply to a certificate
			// the relay made itself; matching its fingerprint replaces them.
			InsecureSkipVerify: true,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return errors.New("relay sent no certificate")
				}
				got := Fingerprint(cs.PeerCertificates[0].Raw)
				if subtle.ConstantTimeCompare([]byte(got), []byte(pin)) != 1 {
					return errors.New("relay certificate doesn't match the link's fingerprint")
				}
				return nil
			},
		}
	}
	c := &http.Client{Transport: tr, Timeout: 75 * time.Second}
	clients[pin] = c
	return c
}

// leaf parses the first certificate of a TLS certificate.
func leaf(c tls.Certificate) (*x509.Certificate, error) {
	if len(c.Certificate) == 0 {
		return nil, errors.New("empty certificate")
	}
	return x509.ParseCertificate(c.Certificate[0])
}
