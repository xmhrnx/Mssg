package ui

import (
	"context"
	"errors"
	"time"

	"github.com/xmhrnx/giode"
	"github.com/xmhrnx/giode/media"

	"github.com/xmhrnx/mssg/internal/mediakit"
)

// videoInfo is what a video message shows before it's played.
type videoInfo struct {
	thumb         []byte
	width, height int
	duration      time.Duration
}

// probeVideo opens a video file muted, takes its first frame as a
// poster, and reads its size and length. Call it off the UI goroutine.
func probeVideo(g *giode.App, path string) (videoInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	p, err := media.Open(ctx, g, path, media.Options{Muted: true, Autoplay: true})
	if err != nil {
		return videoInfo{}, err
	}
	defer p.Close()
	for p.Surface().Frames() == 0 {
		if p.State() == media.Failed {
			return videoInfo{}, p.Err()
		}
		select {
		case <-ctx.Done():
			return videoInfo{}, errors.New("no frame from the video")
		case <-time.After(50 * time.Millisecond):
		}
	}
	snap := p.Surface().Snapshot()
	if snap == nil {
		return videoInfo{}, errors.New("no frame from the video")
	}
	thumb, err := mediakit.Thumbnail(snap, mediakit.ThumbSide, 70)
	if err != nil {
		return videoInfo{}, err
	}
	b := snap.Bounds()
	return videoInfo{thumb: thumb, width: b.Dx(), height: b.Dy(), duration: p.Duration()}, nil
}
