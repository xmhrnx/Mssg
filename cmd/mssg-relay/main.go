// Command mssg-relay runs a mailbox for Mssg: it holds sealed text
// messages, file records and receipts for contacts whose phones are
// off, until they fetch them. It can't read them, and files never pass
// through it.
//
//	mssg-relay -addr :8443 -host 203.0.113.7
//
// It serves HTTPS on any port. By default it makes its own certificate
// and prints a link carrying its fingerprint, which the app pins: no
// domain or certificate authority needed. With -cert and -key it uses a
// certificate you have instead (reloaded as it's renewed). It prints the
// link to paste into the app's settings on start; -link prints it and
// exits.
package main

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/xmhrnx/mssg/internal/relay"
)

func main() {
	var (
		dataDir  = flag.String("data", "/var/lib/mssg-relay", "folder for the mailbox database, token and certificate")
		addr     = flag.String("addr", ":8443", "address to serve HTTPS on")
		host     = flag.String("host", "", "the server's public IP or name, for the printed link")
		certFile = flag.String("cert", "", "use this certificate (PEM, full chain) instead of making one")
		keyFile  = flag.String("key", "", "the certificate's private key (PEM)")
		plain    = flag.Bool("plain", false, "serve plain HTTP, for running behind a proxy that does TLS")
		ttl      = flag.Duration("ttl", 30*24*time.Hour, "how long unfetched mail is kept")
		linkOnly = flag.Bool("link", false, "print the link for the app and exit")
	)
	flag.Parse()
	logger := log.New(os.Stderr, "mssg-relay ", log.LstdFlags)
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		logger.Fatal(err)
	}
	token, err := loadToken(*dataDir)
	if err != nil {
		logger.Fatal(err)
	}

	var tlsConf *tls.Config
	pin := ""
	switch {
	case *plain:
	case *certFile != "":
		cr, err := newCertReloader(*certFile, *keyFile)
		if err != nil {
			logger.Fatal(err)
		}
		tlsConf = &tls.Config{GetCertificate: cr.get, MinVersion: tls.VersionTLS12}
	default:
		cert, fp, err := relay.SelfCertificate(*dataDir)
		if err != nil {
			logger.Fatal(err)
		}
		pin = fp
		tlsConf = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}

	link := relay.Link{URL: publicURL(*addr, *host, *plain), Token: token, Pin: pin}
	if *linkOnly {
		printLink(link, *host == "")
		return
	}

	srv, err := relay.NewServer(filepath.Join(*dataDir, "relay.db"), relay.ServerOptions{Token: token, TTL: *ttl, Logger: logger})
	if err != nil {
		logger.Fatal(err)
	}
	defer srv.Close()
	hs := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		TLSConfig:         tlsConf,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second, // long polls hold up to 50 s
		IdleTimeout:       120 * time.Second,
	}
	logger.Printf("serving on %s", *addr)
	printLink(link, *host == "")
	if *plain {
		logger.Fatal(hs.ListenAndServe())
	}
	logger.Fatal(hs.ListenAndServeTLS("", ""))
}

// printLink shows how to set the app up: a QR code to scan with the
// phone's camera (it opens the app), and the link to paste.
func printLink(l relay.Link, noHost bool) {
	if noHost {
		fmt.Println("\nPass -host with this server's public IP or name to get a QR code and link that work.")
		fmt.Println("Link (replace YOUR-SERVER):", l)
		return
	}
	if qr, err := qrcode.New(l.AppURL(), qrcode.Low); err == nil {
		fmt.Println("\nScan with your phone's camera to set up Mssg (Settings > Mailbox relay):")
		fmt.Println(qr.ToSmallString(false))
	}
	fmt.Println("Or paste this link in Settings > Mailbox relay:")
	fmt.Println("\n    " + l.String() + "\n")
}

// loadToken reads the access token from MSSG_RELAY_TOKEN, or from the
// data folder, making one there on first run.
func loadToken(dir string) (string, error) {
	if t := strings.TrimSpace(os.Getenv("MSSG_RELAY_TOKEN")); t != "" {
		return t, nil
	}
	path := filepath.Join(dir, "token")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		return strings.TrimSpace(string(b)), nil
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	t := base64.RawURLEncoding.EncodeToString(b)
	return t, os.WriteFile(path, []byte(t+"\n"), 0o600)
}

func publicURL(addr, host string, plain bool) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = strings.TrimPrefix(addr, ":")
	}
	if host == "" {
		host = "YOUR-SERVER"
	}
	// Behind a proxy (-plain) the proxy speaks https to the apps.
	scheme := "https"
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		return scheme + "://" + host
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// certReloader serves a certificate from files, rereading them when
// they change, so a renewed certificate is picked up without a restart.
type certReloader struct {
	certFile, keyFile string
	mu                sync.Mutex
	cert              *tls.Certificate
	mod               time.Time
	checked           time.Time
}

func newCertReloader(certFile, keyFile string) (*certReloader, error) {
	if keyFile == "" {
		return nil, fmt.Errorf("-cert needs -key")
	}
	r := &certReloader{certFile: certFile, keyFile: keyFile}
	if _, err := r.get(nil); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *certReloader) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cert != nil && time.Since(r.checked) < time.Minute {
		return r.cert, nil
	}
	r.checked = time.Now()
	st, err := os.Stat(r.certFile)
	if err != nil {
		if r.cert != nil {
			return r.cert, nil
		}
		return nil, err
	}
	if r.cert != nil && !st.ModTime().After(r.mod) {
		return r.cert, nil
	}
	c, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		if r.cert != nil {
			return r.cert, nil
		}
		return nil, err
	}
	r.cert, r.mod = &c, st.ModTime()
	return r.cert, nil
}
