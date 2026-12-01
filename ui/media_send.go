package ui

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/mediakit"
	"github.com/xmhrnx/mssg/internal/messenger"
	"github.com/xmhrnx/mssg/internal/store"
)

func (a *App) ctx() context.Context { return context.Background() }

// sendPicked sends files the user picked, closing each; photos are sent
// as photos (upright, scaled, without metadata), videos with a poster
// frame. Call it off the UI goroutine.
func (a *App) sendPicked(peer string, files []giode.PickedFile, photos bool) {
	for _, f := range files {
		meta := messenger.FileMeta{Name: f.Name, MIME: mediakit.MIMEOf(f.Name, f.MIME), Photo: photos}
		var err error
		if mediakit.KindOf(meta.MIME) == store.KindVideo {
			err = a.sendVideo(peer, f, meta)
		} else {
			_, err = a.svc.SendFile(peer, f, meta)
		}
		f.Close()
		if err != nil {
			a.g.Post(func() { a.toastError(err) })
		}
	}
}

// sendVideo copies a video to a temporary file to take its poster frame,
// then sends it. Without a poster it's still sent.
func (a *App) sendVideo(peer string, r io.Reader, meta messenger.FileMeta) error {
	// The app's own folder: Android has no writable system temp folder.
	tmpDir := filepath.Join(a.dataDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(tmpDir, "video-*"+filepath.Ext(meta.Name))
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := io.Copy(tmp, r); err != nil {
		return err
	}
	if info, err := probeVideo(a.g, tmp.Name()); err == nil {
		meta.Thumb, meta.Width, meta.Height = info.thumb, info.width, info.height
		meta.DurationMs = info.duration.Milliseconds()
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = a.svc.SendFile(peer, tmp, meta)
	return err
}

// sendImage sends an in-memory picture (a pasted screenshot) as JPEG.
func (a *App) sendImage(peer string, img image.Image) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, mediakit.Fit(img, 2560), &jpeg.Options{Quality: 88}); err != nil {
		a.g.Post(func() { a.toastError(err) })
		return
	}
	if _, err := a.svc.SendFile(peer, &buf, messenger.FileMeta{Name: "Image.jpg", MIME: "image/jpeg", Photo: true}); err != nil {
		a.g.Post(func() { a.toastError(err) })
	}
}
