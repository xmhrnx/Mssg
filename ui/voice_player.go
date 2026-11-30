package ui

import (
	"os"
	"strings"
	"time"

	"github.com/xmhrnx/giode"
	"github.com/xmhrnx/giode/media"

	"github.com/xmhrnx/mssg/internal/mediakit"
	"github.com/xmhrnx/mssg/internal/store"
)

// voicePlayer plays one voice message or audio file at a time, in place.
// WAV (every voice message) plays through the app's own audio stream;
// other formats through the platform's media player.
type voicePlayer struct {
	a        *App
	current  string
	pcm      *pcmPlayback
	p        *media.Player
	stopTick chan struct{}
}

func newVoicePlayer(a *App) *voicePlayer { return &voicePlayer{a: a} }

// toggle plays a message's audio, or pauses it if it's playing.
func (v *voicePlayer) toggle(m store.Message) {
	if v.current == m.ID {
		switch {
		case v.pcm != nil && v.pcm.isPlaying():
			v.pcm.pause()
		case v.pcm != nil:
			if err := v.pcm.play(); err != nil {
				v.a.toastError(err)
			}
		case v.p != nil:
			if v.p.State() == media.Ended {
				v.p.Seek(0)
			}
			v.p.Toggle()
		}
		return
	}
	v.stop()
	id, path := m.ID, m.Attachment.Path
	v.current = id
	v.stopTick = make(chan struct{})
	go ticker(v.a.g, 100*time.Millisecond, v.stopTick)
	if isWAV(m.Attachment) {
		go func() {
			data, err := os.ReadFile(path)
			var pcm mediakit.PCM
			if err == nil {
				pcm, err = mediakit.ReadWAV(data)
			}
			v.a.g.Post(func() {
				if v.current != id {
					return
				}
				if err != nil {
					v.a.toasts.Show(giode.ToastError, "Can't play this voice message: "+err.Error())
					v.stop()
					return
				}
				v.pcm = newPCMPlayback(v.a.g, pcm, func() { v.a.g.Post(func() { v.ended(id) }) })
				if err := v.pcm.play(); err != nil {
					v.a.toastError(err)
					v.stop()
				}
			})
		}()
		return
	}
	p, err := media.Open(v.a.ctx(), v.a.g, path, media.Options{
		Autoplay: true,
		OnEnded:  func() { v.a.g.Post(func() { v.ended(id) }) },
		OnError:  func(err error) { v.a.g.Post(func() { v.a.toastError(err); v.stop() }) },
	})
	if err != nil {
		v.a.toastError(err)
		v.stop()
		return
	}
	v.p = p
}

func isWAV(a *store.Attachment) bool {
	return a.MIME == "audio/wav" || a.MIME == "audio/x-wav" || a.MIME == "audio/wave" ||
		strings.HasSuffix(strings.ToLower(a.Name), ".wav")
}

func (v *voicePlayer) ended(id string) {
	if v.current == id {
		v.stop()
	}
}

func (v *voicePlayer) stop() {
	if v.p != nil {
		v.p.Close()
		v.p = nil
	}
	if v.pcm != nil {
		v.pcm.close()
		v.pcm = nil
	}
	if v.stopTick != nil {
		close(v.stopTick)
		v.stopTick = nil
	}
	v.current = ""
}

func (v *voicePlayer) playing() bool {
	switch {
	case v.pcm != nil:
		return v.pcm.isPlaying()
	case v.p != nil:
		return v.p.State() == media.Playing || v.p.State() == media.Loading
	}
	return v.current != "" // decoding
}

func (v *voicePlayer) position() time.Duration {
	switch {
	case v.pcm != nil:
		return v.pcm.position()
	case v.p != nil:
		return v.p.Position()
	}
	return 0
}

func (v *voicePlayer) progress() float32 {
	var d time.Duration
	switch {
	case v.pcm != nil:
		d = v.pcm.duration()
	case v.p != nil:
		d = v.p.Duration()
	}
	if d <= 0 {
		return 0
	}
	return min(1, float32(v.position())/float32(d))
}
