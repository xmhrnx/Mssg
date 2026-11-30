package ui

import (
	"context"
	"sync"
	"time"

	"github.com/xmhrnx/giode"
	"github.com/xmhrnx/giode/audio"

	"github.com/xmhrnx/mssg/internal/mediakit"
)

// pcmPlayback plays decoded audio through the app's own audio stream,
// rather than the platform's media player, so voice messages play the
// same on every phone.
type pcmPlayback struct {
	g   *giode.App
	pcm mediakit.PCM
	out *audio.Output

	mu      sync.Mutex
	pos     int // next sample to queue
	playing bool
	ended   bool
	cancel  context.CancelFunc
	onEnded func()
}

func newPCMPlayback(g *giode.App, pcm mediakit.PCM, onEnded func()) *pcmPlayback {
	return &pcmPlayback{g: g, pcm: pcm, onEnded: onEnded}
}

// play starts or resumes playing.
func (p *pcmPlayback) play() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.playing {
		return nil
	}
	if p.ended {
		p.pos, p.ended = 0, false
	}
	if p.out == nil {
		out, err := audio.OpenOutput(context.Background(), p.g, audio.Options{SampleRate: p.pcm.Rate, Channels: p.pcm.Channels})
		if err != nil {
			return err
		}
		p.out = out
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.playing = cancel, true
	go p.feed(ctx, p.out, p.pos)
	return nil
}

func (p *pcmPlayback) feed(ctx context.Context, out *audio.Output, from int) {
	chunk := p.pcm.Rate * p.pcm.Channels / 20 // 50 ms
	pos := from
	for pos < len(p.pcm.Samples) {
		end := min(len(p.pcm.Samples), pos+chunk)
		n, err := out.Write(ctx, p.pcm.Samples[pos:end])
		pos += n
		p.mu.Lock()
		p.pos = pos
		p.mu.Unlock()
		if err != nil || ctx.Err() != nil {
			return
		}
	}
	// Let the queue drain before reporting the end.
	for out.Buffered() > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Millisecond):
		}
	}
	p.mu.Lock()
	p.playing, p.ended = false, true
	p.mu.Unlock()
	if p.onEnded != nil {
		p.onEnded()
	}
}

// pause stops where it is.
func (p *pcmPlayback) pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.playing {
		return
	}
	p.cancel()
	p.playing = false
	p.pos = p.playedLocked()
	p.out.Flush()
}

// playedLocked is the sample being heard: queued minus still buffered.
func (p *pcmPlayback) playedLocked() int {
	if p.out == nil {
		return p.pos
	}
	buffered := int(p.out.Buffered().Seconds() * float64(p.pcm.Rate*p.pcm.Channels))
	return max(0, p.pos-buffered)
}

func (p *pcmPlayback) isPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.playing
}

func (p *pcmPlayback) position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended {
		return 0
	}
	return time.Duration(p.playedLocked()/p.pcm.Channels) * time.Second / time.Duration(p.pcm.Rate)
}

func (p *pcmPlayback) duration() time.Duration { return p.pcm.Duration() }

func (p *pcmPlayback) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		p.cancel()
	}
	if p.out != nil {
		p.out.Close()
		p.out = nil
	}
	p.playing = false
}
