package ui

import (
	"sync/atomic"

	"github.com/xmhrnx/giode"
	"github.com/xmhrnx/giode/camera"

	"github.com/xmhrnx/mssg/internal/mediakit"
)

// qrScanner is a full-window camera view that reads QR codes: invites
// and relay links.
type qrScanner struct {
	a        *App
	open     bool
	title    string
	cam      *camera.Camera
	onResult func(string)
	gen      int
	busy     atomic.Bool // a frame is being decoded
	close    *giode.IconButtonElement
	err      string
}

func newQRScanner(a *App) *qrScanner {
	s := &qrScanner{a: a}
	s.close = giode.IconButton(icon("x", 24, "#FFFFFF"), giode.Styles{Background: "#FFFFFF", BorderRadius: 999, Padding: giode.UniformInset(8)}).
		Variant(giode.IconButtonGhost).Label("Close").OnClick(s.hide)
	return s
}

// show opens the camera; onResult gets the first code read, on the UI
// goroutine, after the scanner closes.
func (s *qrScanner) show(title string, onResult func(string)) {
	s.hide()
	s.open, s.title, s.onResult, s.err = true, title, onResult, ""
	s.gen++
	gen := s.gen
	go func() {
		cam, err := camera.Open(s.a.ctx(), s.a.g, camera.Options{
			Facing: camera.Back, AnalysisSize: 720, AnalysisRate: 8,
			OnFrame: func(f camera.Frame) { s.scan(gen, f) },
		})
		s.a.g.Post(func() {
			if err != nil {
				s.err = "Can't use the camera: " + err.Error()
				return
			}
			if gen != s.gen || !s.open {
				cam.Close()
				return
			}
			s.cam = cam
		})
	}()
}

// scan decodes one frame at a time, on the camera's goroutine.
func (s *qrScanner) scan(gen int, f camera.Frame) {
	if f.Image == nil || !s.busy.CompareAndSwap(false, true) {
		return
	}
	defer s.busy.Store(false)
	text, ok := mediakit.ReadQR(f.Image)
	if !ok {
		return
	}
	s.a.g.Post(func() {
		if gen != s.gen || !s.open {
			return
		}
		fn := s.onResult
		giode.Haptic(giode.HapticSuccess)
		s.hide()
		if fn != nil {
			fn(text)
		}
	})
}

func (s *qrScanner) hide() {
	s.open = false
	s.gen++
	if s.cam != nil {
		s.cam.Close()
		s.cam = nil
	}
}

func (s *qrScanner) view() giode.Element {
	if !s.open {
		return giode.Box(giode.Styles{Display: giode.DisplayNone})
	}
	giode.HandleBack(s.hide)
	var preview giode.Element = giode.Box(giode.Styles{Width: -1, Height: -1, Align: giode.AlignCenter, Justify: giode.JustifyCenter},
		giode.Spinner(giode.Styles{Width: 32, Color: "#FFFFFF"}))
	if s.err != "" {
		preview = giode.Box(giode.Styles{Width: -1, Height: -1, Align: giode.AlignCenter, Justify: giode.JustifyCenter, Padding: giode.UniformInset(32)},
			giode.Text(s.err, giode.Styles{Color: "#FFFFFF", FontSize: fsBody, TextAlign: giode.TextAlignCenter}))
	} else if s.cam != nil {
		preview = s.cam.Preview(camera.PreviewOptions{Fill: true})
	}
	frame := giode.Box(giode.Styles{Position: giode.PositionAbsolute, Top: giode.Flush, Left: giode.Flush, Right: giode.Flush, Bottom: giode.Flush,
		Align: giode.AlignCenter, Justify: giode.JustifyCenter},
		giode.Box(giode.Styles{Width: 250, Height: 250, BorderRadius: 28, BorderWidth: 3, BorderColor: "#FFFFFFDD"}))
	top := giode.Row(giode.Styles{Width: -1, Align: giode.AlignCenter, Gap: 8, Padding: giode.SymmetricInset(8, 10), Wrap: giode.WrapNoWrap,
		BackgroundGradient: giode.Linear(180, "#000000CC", "#00000000")},
		s.close, text(s.title, fsTitle, "#FFFFFF", giode.FontWeightSemiBold))
	hint := giode.Box(giode.Styles{Position: giode.PositionAbsolute, Left: giode.Flush, Right: giode.Flush, Bottom: 48, Align: giode.AlignCenter, FlexDirection: giode.FlexDirectionColumn},
		giode.Box(giode.Styles{Padding: giode.SymmetricInset(16, 10), BorderRadius: 999, Background: "#000000AA"},
			text("Point the camera at the QR code", fsBody, "#FFFFFF")))
	return giode.Box(giode.Styles{Position: giode.PositionAbsolute, Top: giode.Flush, Left: giode.Flush, Right: giode.Flush, Bottom: giode.Flush,
		ZIndex: 70, Background: "#000000"},
		giode.Box(giode.Styles{Width: -1, Height: -1}, preview), frame,
		giode.Box(giode.Styles{Position: giode.PositionAbsolute, Top: giode.Flush, Left: giode.Flush, Right: giode.Flush, ZIndex: 2}, top),
		hint)
}
