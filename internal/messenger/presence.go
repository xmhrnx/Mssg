package messenger

import (
	"context"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
)

const (
	presenceMin = 30 * time.Second
	presenceMax = 30 * time.Minute
)

// presenceLoop keeps connections to contacts' devices, and this
// account's other devices, open, so messages and calls arrive without
// waiting. Each device that can't be reached is retried less and less
// often.
func (s *Service) presenceLoop() {
	next := map[string]time.Time{}
	wait := map[string]time.Duration{}
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	sem := make(chan struct{}, 4)
	for {
		cs, err := s.st.Contacts()
		if err == nil {
			now := time.Now()
			devices := s.siblings()
			for _, c := range cs {
				devices = append(devices, devicesOfContact(c)...)
			}
			for _, key := range devices {
				id, err := peer.Decode(key)
				if err != nil || s.node.Connected(id) || now.Before(next[key]) {
					continue
				}
				d := wait[key]
				d = min(presenceMax, max(presenceMin, d*2))
				wait[key], next[key] = d, now.Add(d)
				go func(id peer.ID, key string) {
					sem <- struct{}{}
					defer func() { <-sem }()
					ctx, cancel := context.WithTimeout(s.ctx, 45*time.Second)
					defer cancel()
					if s.node.Reach(ctx, id) == nil {
						s.mu.Lock()
						s.reached = append(s.reached, key)
						s.mu.Unlock()
					}
				}(id, key)
			}
		}
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		case <-s.refresh:
			clear(next)
		}
		s.mu.Lock()
		for _, k := range s.reached {
			delete(wait, k)
		}
		s.reached = s.reached[:0]
		s.mu.Unlock()
	}
}

// Refresh retries every offline contact now: the app came back to the
// screen, or the network changed.
func (s *Service) Refresh() {
	s.mu.Lock()
	clear(s.backoff)
	s.mu.Unlock()
	select {
	case s.refresh <- struct{}{}:
	default:
	}
	s.Kick()
}
