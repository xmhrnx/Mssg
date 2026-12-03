package ui

import (
	"context"
	"image"
	"strings"
	"time"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/mediakit"
	"github.com/xmhrnx/mssg/internal/store"
)

type addMode int

const (
	addModeShare addMode = iota
	addModeEnter
)

type inviteState int

const (
	inviteIdle inviteState = iota
	inviteOpening
	inviteWaiting
	inviteReceived
	inviteDone
	inviteFailed
)

// addContactSheet introduces two devices through a magic wormhole code.
type addContactSheet struct {
	a     *App
	open  bool
	sheet *giode.SheetElement
	mode  *giode.SegmentedElement

	// Sharing this device's code.
	gen     int // numbers invites, so a withdrawn one's results are dropped
	qr      image.Image
	state   inviteState
	code    string
	err     string
	cancel  context.CancelFunc
	friend  store.Contact
	copy    *giode.ButtonElement
	share   *giode.ButtonElement
	retry   *giode.ButtonElement
	openNew *giode.ButtonElement

	// Entering someone's code.
	scan     *giode.ButtonElement
	input    *giode.InputElement
	connect  *giode.ButtonElement
	enterErr string
}

func newAddContactSheet(a *App) *addContactSheet {
	s := &addContactSheet{a: a}
	s.mode = giode.Input.Segmented("My code", enterLabel()).OnChange(func(i int) {
		if i == 0 {
			s.startInvite()
		}
	})
	s.mode.Styles(giode.Styles{Width: -1})
	s.copy = secondaryButton("Copy", func() {
		a.g.SetClipboard(s.code)
		a.toasts.Show(giode.ToastSuccess, "Code copied")
	}).Icon(icon("copy", 18, "theme.text"))
	s.share = primaryButton("Share", func() {
		msg := "Add me on Mssg, the private messenger: open " + inviteURL(s.code) + " or type the code " + s.code + " in the app (Add contact)."
		go func() {
			if err := a.g.Share(context.Background(), giode.ShareText{Text: msg, Subject: "My Mssg code"}); err != nil && !isCanceled(err) {
				a.g.Post(func() { a.toastError(err) })
			}
		}()
	}).Icon(icon("share-2", 18, "#FFFFFF"))
	s.retry = secondaryButton("Get a new code", s.startInvite)
	s.openNew = primaryButton("Open chat", func() {
		s.hide()
		a.openChat(s.friend.PeerID)
	})
	s.scan = primaryButton("Scan their QR code", func() {
		s.hide()
		a.scanner.show("Scan your contact's code", a.handleLink)
	}).Icon(icon("camera", 18, "#FFFFFF"))
	s.input = textField("e.g. 7-guitarist-revenge").Submit(func(string) { s.redeem() })
	s.input.Autocorrect(false)
	s.connect = primaryButton("Connect", s.redeem)
	s.sheet = giode.Sheet(&s.open, s.body).Title("Add a contact").Adaptive(true)
	return s
}

func (s *addContactSheet) show(m addMode) {
	s.open = true
	s.enterErr = ""
	s.mode.SetSelected(int(m))
	if m == addModeShare {
		s.startInvite()
	} else {
		s.input.SetText("")
	}
}

func (s *addContactSheet) hide() {
	s.open = false
}

// startInvite opens a wormhole with this device's card, unless one is open.
func (s *addContactSheet) startInvite() {
	if s.state == inviteOpening || s.state == inviteWaiting || s.state == inviteReceived {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	s.cancel = cancel
	s.state, s.code, s.err, s.qr = inviteOpening, "", "", nil
	s.gen++
	gen := s.gen
	// post applies a result only if it's for the invite still showing.
	post := func(fn func()) {
		s.a.g.Post(func() {
			if gen == s.gen {
				fn()
			}
		})
	}
	go func() {
		offer, err := s.a.svc.CreateInvite(ctx)
		if err != nil {
			post(func() { s.state, s.err = inviteFailed, friendly(err) })
			return
		}
		qr, _ := mediakit.QRImage(inviteURL(offer.Code), 720)
		post(func() { s.state, s.code, s.qr = inviteWaiting, offer.Code, qr })
		err = <-offer.Done
		post(func() {
			if s.state == inviteDone {
				return
			}
			if err != nil {
				s.state, s.err = inviteFailed, friendly(err)
				return
			}
			s.state = inviteReceived
		})
	}()
}

// redeemed is told when a contact used this device's code.
func (s *addContactSheet) redeemed(c store.Contact) {
	s.friend = c
	s.state = inviteDone
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

// redeemCode adds a contact from a code scanned or opened as a link.
func (s *addContactSheet) redeemCode(code string) {
	s.open = true
	s.mode.SetSelected(int(addModeEnter))
	s.input.SetText(code)
	s.redeem()
}

func (s *addContactSheet) redeem() {
	code := strings.TrimSpace(s.input.Text())
	if code == "" {
		s.enterErr = "Type the code your friend shared."
		return
	}
	s.enterErr = ""
	s.connect.Loading(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		c, err := s.a.svc.RedeemInvite(ctx, code)
		s.a.g.Post(func() {
			s.connect.Loading(false)
			if err != nil {
				s.enterErr = friendly(err)
				return
			}
			s.hide()
			s.a.toasts.Show(giode.ToastSuccess, "Added "+c.Name)
			s.a.reloadContacts()
			s.a.openChat(c.PeerID)
		})
	}()
}

// friendly rewords network errors for people.
func friendly(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "dial") || strings.Contains(msg, "connection refused") || strings.Contains(msg, "no such host"):
		return "Couldn't reach the code exchange. Check your internet connection and try again."
	case strings.Contains(msg, "bad code") || strings.Contains(msg, "crowded") || strings.Contains(msg, "nameplate"):
		return "That code didn't work. Codes work once; ask for a new one."
	case strings.Contains(msg, "deadline"):
		return "The code expired. Ask for a new one."
	}
	return msg
}

func (s *addContactSheet) view() giode.Element {
	if !s.open && s.cancel != nil && s.state != inviteDone {
		// Closing the sheet withdraws the code.
		s.cancel()
		s.cancel = nil
		s.state = inviteIdle
		s.gen++
	}
	return s.sheet
}

func (s *addContactSheet) body() giode.Element {
	var content giode.Element
	if s.mode.Selected() == 0 {
		content = s.shareView()
	} else {
		content = s.enterView()
	}
	return giode.Stack(giode.Styles{Width: -1, Gap: 20, Padding: giode.Inset{Bottom: 20}}, s.mode, content)
}

func (s *addContactSheet) shareView() giode.Element {
	switch s.state {
	case inviteOpening, inviteIdle:
		return centerNote(giode.Spinner(giode.Styles{Width: 28, Color: "theme.primary"}), "Creating a one-time code…")
	case inviteFailed:
		return giode.Stack(giode.Styles{Width: -1, Gap: 14},
			centerNote(icon("wifi-off", 30, "theme.danger"), s.err), s.retry)
	case inviteDone:
		name := s.friend.Name
		return giode.Stack(giode.Styles{Width: -1, Gap: 16, Align: giode.AlignCenter},
			s.a.avatarView(name, s.friend.Avatar, 72),
			text("You and "+name+" are connected", fsTitle, "theme.text", giode.FontWeightSemiBold),
			s.openNew)
	}
	status := "Waiting for your friend to enter it…"
	if s.state == inviteReceived {
		status = "Code received. Connecting your devices…"
	}
	var qr giode.Element = giode.Box(giode.Styles{Width: 232, Height: 232})
	if s.qr != nil {
		qr = giode.Box(giode.Styles{Padding: giode.UniformInset(14), Background: "#FFFFFF", BorderRadius: 20,
			BoxShadow: giode.BoxShadow{Y: 6, Blur: 20, Color: "#00000033"}},
			giode.Image(s.qr, giode.Styles{Width: 204, Height: 204, Fit: giode.FitContain}))
	}
	return giode.Stack(giode.Styles{Width: -1, Gap: 16, Align: giode.AlignCenter},
		giode.Text("Let your friend scan this with their phone's camera, or with Mssg (Add contact). On a computer they type the words. Far apart? Send it with Share, or read them the words.",
			giode.Styles{FontSize: fsSmall + 1, Color: "theme.muted", TextAlign: giode.TextAlignCenter, LineHeight: 20}),
		qr,
		codeView(s.code),
		giode.Row(giode.Styles{Gap: 8, Align: giode.AlignCenter},
			giode.Spinner(giode.Styles{Width: 14, Color: "theme.muted"}),
			text(status, fsSmall, "theme.muted")),
		giode.Row(giode.Styles{Gap: 10, Width: -1, Wrap: giode.WrapNoWrap},
			giode.Box(giode.Styles{FlexGrow: 1}, s.copy), giode.Box(giode.Styles{FlexGrow: 1}, s.share)),
	)
}

// codeView shows a wormhole code large, one word per chip.
func codeView(code string) giode.Element {
	parts := strings.Split(code, "-")
	chips := make([]giode.Element, 0, len(parts))
	for i, p := range parts {
		bg, fg := "theme.raised", "theme.text"
		if i == 0 {
			bg, fg = "theme.primary", "theme.onprimary"
		}
		chips = append(chips, giode.Box(giode.Styles{
			Padding: giode.SymmetricInset(14, 10), BorderRadius: 12, Background: bg,
		}, text(p, fsTitle+4, fg, giode.FontWeightBold)))
	}
	return giode.Row(giode.Styles{Gap: 8, Justify: giode.JustifyCenter, Align: giode.AlignCenter, Width: -1}, chips...)
}

// enterLabel names the tab for someone else's code: computers have no
// camera scanning.
func enterLabel() string {
	if isDesktop() {
		return "Enter a code"
	}
	return "Scan or type"
}

func (s *addContactSheet) enterView() giode.Element {
	var items []giode.Element
	if isDesktop() {
		items = append(items, text("Type the words under your friend's QR code.", fsSmall+1, "theme.muted"))
	} else {
		items = append(items, s.scan,
			giode.Row(giode.Styles{Width: -1, Gap: 10, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
				giode.Box(giode.Styles{FlexGrow: 1}, giode.Divider(giode.Styles{Color: hairline})),
				text("or type the code", fsSmall, "theme.muted"),
				giode.Box(giode.Styles{FlexGrow: 1}, giode.Divider(giode.Styles{Color: hairline}))))
	}
	items = append(items, s.input)
	if s.enterErr != "" {
		items = append(items, giode.Row(giode.Styles{Gap: 8, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
			icon("circle-alert", 16, "theme.danger"),
			giode.Box(giode.Styles{FlexGrow: 1}, text(s.enterErr, fsSmall, "theme.danger"))))
	}
	items = append(items, s.connect)
	return giode.Stack(giode.Styles{Width: -1, Gap: 14}, items...)
}

func centerNote(top giode.Element, note string) giode.Element {
	return giode.Stack(giode.Styles{Width: -1, Gap: 14, Align: giode.AlignCenter, Padding: giode.SymmetricInset(0, 16)},
		top, giode.Text(note, giode.Styles{FontSize: fsSmall + 1, Color: "theme.muted", TextAlign: giode.TextAlignCenter}))
}
