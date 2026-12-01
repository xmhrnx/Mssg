package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/xmhrnx/giode/mcp"

	"github.com/xmhrnx/mssg/internal/mediakit"
	"github.com/xmhrnx/mssg/internal/messenger"
	"github.com/xmhrnx/mssg/internal/store"
)

// registerAutomation adds MCP tools for driving the app without the
// system's file pickers: they only exist while the MCP server runs
// (GIODE_MCP=1), for tests and agents.
func (a *App) registerAutomation() {
	type linkIn struct {
		Link string `json:"link" description:"What a QR code would hold: an invite or relay link"`
	}
	a.g.MCPTool(mcp.Func("open_link", "Acts on a link as if a QR code holding it was scanned.",
		func(ctx context.Context, in linkIn) (any, error) {
			a.g.Post(func() { a.handleLink(in.Link) })
			return "opened", nil
		}))
	type sendIn struct {
		Contact string `json:"contact" description:"The contact's name"`
		Path    string `json:"path" description:"A file on this computer"`
		Voice   bool   `json:"voice,omitempty" description:"Send a 16-bit mono WAV as a voice message"`
	}
	a.g.MCPTool(mcp.Func("send_file", "Sends a file to a contact, as the attach button would.",
		func(ctx context.Context, in sendIn) (any, error) {
			done := make(chan string, 1)
			a.g.Post(func() {
				for _, c := range a.contacts {
					if c.Name == in.Contact {
						done <- c.PeerID
						return
					}
				}
				done <- ""
			})
			peer := <-done
			if peer == "" {
				return nil, fmt.Errorf("no contact named %q", in.Contact)
			}
			f, err := os.Open(in.Path)
			if err != nil {
				return nil, err
			}
			defer f.Close()
			meta := messenger.FileMeta{Name: filepath.Base(in.Path)}
			if in.Voice {
				data, err := os.ReadFile(in.Path)
				if err != nil {
					return nil, err
				}
				pcm, err := mediakit.ReadWAV(data)
				if err != nil {
					return nil, err
				}
				meta.Kind, meta.MIME = store.KindAudio, "audio/wav"
				meta.DurationMs = pcm.Duration().Milliseconds()
				meta.Waveform = mediakit.Waveform(pcm.Samples, 40)
			}
			if mediakit.KindOf(mediakit.MIMEOf(meta.Name, "")) == store.KindVideo {
				meta.MIME = mediakit.MIMEOf(meta.Name, "")
				return "sent", a.sendVideo(peer, f, meta)
			}
			m, err := a.svc.SendFile(peer, f, meta)
			if err != nil {
				return nil, err
			}
			return "sent " + m.ID, nil
		}))
}
