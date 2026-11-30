// Command mssg-relay runs a mailbox for Mssg: it holds sealed text
// messages, file offers and receipts for contacts whose devices are off,
// until they fetch them. It can't read them, and files never pass
// through it.
//
//	mssg-relay -domain relay.example.com -token "$(openssl rand -hex 24)"
//
// With -domain it gets a Let's Encrypt certificate itself and serves
// HTTPS on :443 (port 80 must reach it too, for the challenge). Without
// it, it serves plain HTTP on -addr, for running behind a proxy that
// terminates TLS.
package main

import (
	"crypto/tls"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/xmhrnx/mssg/internal/relay"
)

func main() {
	var (
		dataDir = flag.String("data", "/var/lib/mssg-relay", "folder for the mailbox database and certificates")
		domain  = flag.String("domain", "", "serve HTTPS for this domain with a Let's Encrypt certificate")
		addr    = flag.String("addr", ":8080", "address for plain HTTP when -domain isn't set")
		token   = flag.String("token", os.Getenv("MSSG_RELAY_TOKEN"), "access token apps need to leave mail (or MSSG_RELAY_TOKEN)")
		ttl     = flag.Duration("ttl", 30*24*time.Hour, "how long unfetched mail is kept")
	)
	flag.Parse()
	logger := log.New(os.Stderr, "mssg-relay ", log.LstdFlags)
	if *token == "" {
		logger.Print("warning: no -token: anyone who finds this relay can leave mail in it")
	}
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		logger.Fatal(err)
	}
	srv, err := relay.NewServer(filepath.Join(*dataDir, "relay.db"), relay.ServerOptions{Token: *token, TTL: *ttl, Logger: logger})
	if err != nil {
		logger.Fatal(err)
	}
	defer srv.Close()
	hs := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second, // long polls hold up to 50 s
		IdleTimeout:       120 * time.Second,
	}
	if *domain == "" {
		hs.Addr = *addr
		logger.Printf("serving HTTP on %s", *addr)
		logger.Fatal(hs.ListenAndServe())
	}
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		HostPolicy: autocert.HostWhitelist(*domain),
		Cache:      autocert.DirCache(filepath.Join(*dataDir, "certs")),
	}
	hs.Addr = ":443"
	hs.TLSConfig = &tls.Config{GetCertificate: m.GetCertificate, MinVersion: tls.VersionTLS12}
	go func() {
		logger.Fatal(http.ListenAndServe(":80", m.HTTPHandler(nil)))
	}()
	logger.Printf("serving https://%s", *domain)
	logger.Fatal(hs.ListenAndServeTLS("", ""))
}
