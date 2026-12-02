package ui

import (
	"context"
	"io"
	"strings"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/mediakit"
)

// onboardingScreen sets up a device on first run: a new account with a
// name (and optionally a photo), or the account on another device.
type onboardingScreen struct {
	a       *App
	name    *giode.InputElement
	photo   *giode.PressableElement
	cont    *giode.ButtonElement
	linkBtn *giode.ButtonElement
	link    *linkWait
	linking bool
	avatar  []byte
	err     string
	scroll  *giode.ScrollElement
}

func newOnboardingScreen(a *App) *onboardingScreen {
	s := &onboardingScreen{a: a}
	s.name = textField("Your name").Submit(func(string) { s.finish() })
	s.cont = primaryButton("Get started", s.finish)
	s.link = newLinkWait(a, func() { s.linking = false })
	s.linkBtn = secondaryButton("I already use Mssg on another device", func() {
		s.linking = true
		s.link.start()
	}).Icon(icon("monitor-smartphone", 18, "theme.text"))
	s.scroll = giode.Scroll(s.content, giode.Styles{Width: -1, Height: -1})
	s.photo = giode.Pressable(func(st giode.PressState) giode.Element { return s.photoView(st) }).
		Label("Choose a profile photo").OnClick(func(giode.ClickEvent) { go s.pickPhoto() })
	return s
}

func (s *onboardingScreen) pickPhoto() {
	f, err := s.a.g.PickPhoto(context.Background(), giode.PhotoOptions{Source: giode.PhotoLibrary, MaxSide: 512})
	if err != nil {
		if !isCanceled(err) {
			s.a.g.Post(func() { s.a.toastError(err) })
		}
		return
	}
	defer f.Close()
	jpeg, err := avatarJPEG(f)
	s.a.g.Post(func() {
		if err != nil {
			s.a.toastError(err)
			return
		}
		s.avatar = jpeg
	})
}

// avatarJPEG turns a picked photo into a small square-ish JPEG.
func avatarJPEG(r io.Reader) ([]byte, error) {
	_, _, thumb, err := mediakit.Preview(r)
	return thumb, err
}

func (s *onboardingScreen) finish() {
	name := strings.TrimSpace(s.name.Text())
	if name == "" {
		s.err = "Pick a name your contacts will see."
		s.name.Focus()
		return
	}
	s.cont.Loading(true)
	avatar := s.avatar
	go func() {
		err := s.a.svc.CreateAccount(name, avatar, deviceName())
		if err == nil && (giode.IsPlatform(giode.PlatformAndroid) || isDesktop()) {
			// Android stops apps in the background; staying online (a
			// small ongoing notification) is what lets messages and calls
			// arrive with the app closed. It can be turned off in Settings.
			set := s.a.svc.Settings()
			set.StayOnline = true
			err = s.a.svc.SaveSettings(set)
		}
		if err == nil && giode.IsPlatform(giode.PlatformMobile) {
			// Ask now, while setting up, rather than when the first
			// message arrives. Declining is fine: unread counts remain.
			_, _ = s.a.g.RequestNotificationPermission(s.a.ctx())
		}
		s.a.g.Post(func() {
			s.cont.Loading(false)
			if err != nil {
				s.err = err.Error()
				return
			}
			s.a.phase = phaseReady
			s.a.applyStayOnline()
		})
	}()
}

func (s *onboardingScreen) photoView(st giode.PressState) giode.Element {
	var inner giode.Element
	if img := s.a.images.FromBytes(s.avatar); img != nil {
		inner = giode.Image(img, giode.Styles{Width: 96, Height: 96, Fit: giode.FitCover, BorderRadius: 999})
	} else {
		inner = icon("camera", 30, "theme.muted")
	}
	bg := "theme.raised"
	if st.Pressed {
		bg = pressTint
	}
	return giode.Box(giode.Styles{
		Width: 96, Height: 96, BorderRadius: 999, Background: bg,
		Align: giode.AlignCenter, Justify: giode.JustifyCenter, Overflow: giode.OverflowHidden,
	}, inner)
}

func (s *onboardingScreen) view() giode.Element { return s.scroll }

func (s *onboardingScreen) content() giode.Element {
	features := giode.Stack(giode.Styles{Gap: 14, Width: -1},
		feature("lock", "End-to-end encrypted", "Only you and the person you talk to can read it."),
		feature("wifi", "Peer to peer", "Messages, files and calls go straight between devices."),
		feature("key-round", "No phone number", "Your identity is a key that stays on your own devices."),
	)
	if s.linking {
		return giode.Stack(giode.Styles{Width: -1, Align: giode.AlignCenter, Padding: giode.Inset{Top: 40, Bottom: 32, Left: 24, Right: 24}},
			giode.Stack(giode.Styles{Width: -1, MaxWidth: 440, Gap: 24, Align: giode.AlignCenter},
				logoMark(64), s.link.view()))
	}
	form := []giode.Element{
		giode.Row(giode.Styles{Justify: giode.JustifyCenter, Width: -1}, s.photo),
		s.name,
	}
	if s.err != "" {
		form = append(form, text(s.err, fsSmall, "theme.danger"))
	}
	form = append(form, s.cont,
		giode.Row(giode.Styles{Width: -1, Gap: 10, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
			giode.Box(giode.Styles{FlexGrow: 1}, giode.Divider(giode.Styles{Color: hairline})),
			text("or", fsSmall, "theme.muted"),
			giode.Box(giode.Styles{FlexGrow: 1}, giode.Divider(giode.Styles{Color: hairline}))),
		s.linkBtn)
	return giode.Stack(giode.Styles{Width: -1, Align: giode.AlignCenter, Padding: giode.Inset{Top: 48, Bottom: 32, Left: 24, Right: 24}},
		giode.Stack(giode.Styles{Width: -1, MaxWidth: 440, Gap: 28, Align: giode.AlignCenter},
			logoMark(84),
			giode.Stack(giode.Styles{Gap: 8, Align: giode.AlignCenter},
				text("Mssg", fsHuge+6, "theme.text", giode.FontWeightBold),
				giode.Text("Private messaging without servers.", giode.Styles{FontSize: fsBody, Color: "theme.muted", TextAlign: giode.TextAlignCenter}),
			),
			features,
			giode.Stack(giode.Styles{Gap: 14, Width: -1}, form...),
		),
	)
}

func feature(ic, title, body string) giode.Element {
	return giode.Row(giode.Styles{Gap: 14, Align: giode.AlignCenter, Width: -1, Wrap: giode.WrapNoWrap},
		giode.Box(giode.Styles{Width: 42, Height: 42, BorderRadius: 12, Background: "theme.raised", Align: giode.AlignCenter, Justify: giode.JustifyCenter},
			icon(ic, 20, "theme.primary")),
		giode.Stack(giode.Styles{Gap: 2, FlexGrow: 1},
			text(title, fsBody, "theme.text", giode.FontWeightSemiBold),
			text(body, fsSmall, "theme.muted"),
		),
	)
}
