package relay

import (
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	bolt "go.etcd.io/bbolt"
)

// ServerOptions configure a relay.
type ServerOptions struct {
	// Token, when set, must be sent as a bearer token to deposit mail,
	// so only your contacts' apps (who learn it from you) can use the
	// relay. Fetching needs no token: it's signed by the mailbox owner.
	Token string
	// MaxPerMailbox caps waiting envelopes per recipient; the oldest go
	// first. 0 means 2000.
	MaxPerMailbox int
	// TTL drops envelopes nobody fetched. 0 means 30 days.
	TTL    time.Duration
	Logger *log.Logger
}

// Server is the relay's HTTP handler.
type Server struct {
	db   *bolt.DB
	opts ServerOptions

	mu      sync.Mutex
	waiters map[string][]chan struct{}
}

var bMail = []byte("mail")

// NewServer opens (creating) the relay's database at path.
func NewServer(path string, opts ServerOptions) (*Server, error) {
	if opts.MaxPerMailbox == 0 {
		opts.MaxPerMailbox = 2000
	}
	if opts.TTL == 0 {
		opts.TTL = 30 * 24 * time.Hour
	}
	if opts.Logger == nil {
		opts.Logger = log.New(io.Discard, "", 0)
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 3 * time.Second})
	if err != nil {
		return nil, err
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(bMail)
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	s := &Server{db: db, opts: opts, waiters: map[string][]chan struct{}{}}
	go s.expireLoop()
	return s, nil
}

// Close closes the database.
func (s *Server) Close() error { return s.db.Close() }

// ServeHTTP routes:
//
//	POST /v1/mail/{peerID}  deposit one envelope (body: the sealed bytes)
//	POST /v1/fetch          fetch and acknowledge (body: FetchRequest)
//	GET  /healthz
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/healthz":
		w.Write([]byte("ok\n"))
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/mail/"):
		s.deposit(w, r, strings.TrimPrefix(r.URL.Path, "/v1/mail/"))
	case r.Method == http.MethodPost && r.URL.Path == "/v1/fetch":
		s.fetch(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) authorized(r *http.Request) bool {
	if s.opts.Token == "" {
		return true
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.opts.Token)) == 1
}

func (s *Server) deposit(w http.ResponseWriter, r *http.Request, to string) {
	if !s.authorized(r) {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	if _, err := peer.Decode(to); err != nil {
		http.Error(w, "bad peer ID", http.StatusBadRequest)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, MaxEnvelope+1))
	if err != nil || len(data) == 0 || len(data) > MaxEnvelope {
		http.Error(w, "envelope missing or too large", http.StatusRequestEntityTooLarge)
		return
	}
	env := Envelope{Data: data, At: time.Now().Unix()}
	if err := s.store(to, &env); err != nil {
		s.opts.Logger.Printf("store: %v", err)
		http.Error(w, "store failed", http.StatusInternalServerError)
		return
	}
	s.wake(to)
	w.WriteHeader(http.StatusCreated)
}

// Keys order a mailbox by arrival: the time, then a per-mailbox
// sequence number, so mail left in the same second keeps its order. An
// envelope's ID is its key in hex.
func newKey(at int64, seq uint64) []byte {
	k := make([]byte, 16)
	binary.BigEndian.PutUint64(k, uint64(at))
	binary.BigEndian.PutUint64(k[8:], seq)
	return k
}

func (s *Server) store(to string, env *Envelope) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		box, err := tx.Bucket(bMail).CreateBucketIfNotExists([]byte(to))
		if err != nil {
			return err
		}
		seq, err := box.NextSequence()
		if err != nil {
			return err
		}
		k := newKey(env.At, seq)
		env.ID = hex.EncodeToString(k)
		v, err := json.Marshal(env)
		if err != nil {
			return err
		}
		if err := box.Put(k, v); err != nil {
			return err
		}
		// Over the cap, the oldest go. (Counted with a cursor: bucket
		// stats don't see this transaction's writes.)
		n := 0
		c := box.Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			n++
		}
		for k, _ := c.First(); k != nil && n > s.opts.MaxPerMailbox; k, _ = c.First() {
			if err := box.Delete(k); err != nil {
				return err
			}
			n--
		}
		return nil
	})
}

func (s *Server) fetch(w http.ResponseWriter, r *http.Request) {
	var req FetchRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := req.Verify(time.Now()); err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	if err := s.ack(req.Peer, req.Ack); err != nil {
		http.Error(w, "store failed", http.StatusInternalServerError)
		return
	}
	envs, err := s.list(req.Peer)
	if err != nil {
		http.Error(w, "store failed", http.StatusInternalServerError)
		return
	}
	if len(envs) == 0 && req.Wait > 0 {
		wait := time.Duration(min(req.Wait, 50)) * time.Second
		ch := s.subscribe(req.Peer)
		select {
		case <-ch:
		case <-time.After(wait):
		case <-r.Context().Done():
		}
		s.unsubscribe(req.Peer, ch)
		if envs, err = s.list(req.Peer); err != nil {
			http.Error(w, "store failed", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(FetchResponse{Envelopes: envs})
}

func (s *Server) list(owner string) ([]Envelope, error) {
	var out []Envelope
	err := s.db.View(func(tx *bolt.Tx) error {
		box := tx.Bucket(bMail).Bucket([]byte(owner))
		if box == nil {
			return nil
		}
		return box.ForEach(func(_, v []byte) error {
			var e Envelope
			if json.Unmarshal(v, &e) == nil && len(out) < 200 {
				out = append(out, e)
			}
			return nil
		})
	})
	return out, err
}

func (s *Server) ack(owner string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		box := tx.Bucket(bMail).Bucket([]byte(owner))
		if box == nil {
			return nil
		}
		for _, id := range ids {
			k, err := hex.DecodeString(id)
			if err != nil || len(k) != 16 {
				continue
			}
			if err := box.Delete(k); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) subscribe(owner string) chan struct{} {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	s.waiters[owner] = append(s.waiters[owner], ch)
	s.mu.Unlock()
	return ch
}

func (s *Server) unsubscribe(owner string, ch chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.waiters[owner]
	for i, c := range list {
		if c == ch {
			s.waiters[owner] = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(s.waiters[owner]) == 0 {
		delete(s.waiters, owner)
	}
}

func (s *Server) wake(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ch := range s.waiters[owner] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *Server) expireLoop() {
	for {
		time.Sleep(time.Hour)
		cutoff := uint64(time.Now().Add(-s.opts.TTL).Unix())
		err := s.db.Update(func(tx *bolt.Tx) error {
			return tx.Bucket(bMail).ForEachBucket(func(name []byte) error {
				box := tx.Bucket(bMail).Bucket(name)
				c := box.Cursor()
				for k, _ := c.First(); k != nil && len(k) >= 8 && binary.BigEndian.Uint64(k) < cutoff; k, _ = c.First() {
					if err := box.Delete(k); err != nil {
						return err
					}
				}
				return nil
			})
		})
		if err != nil && !errors.Is(err, bolt.ErrDatabaseNotOpen) {
			s.opts.Logger.Printf("expire: %v", err)
		}
		if errors.Is(err, bolt.ErrDatabaseNotOpen) {
			return
		}
	}
}
