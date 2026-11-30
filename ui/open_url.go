package ui

import (
	"net/url"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/relay"
)

// relayPrompt asks before using a relay from a scanned link: a link
// from anyone shouldn't silently redirect where your mail waits.
type relayPrompt struct {
	a       *App
	open    bool
	link    relay.Link
	dialog  *giode.DialogElement
	use, no *giode.ButtonElement
}

func newRelayPrompt(a *App) *relayPrompt {
	p := &relayPrompt{a: a}
	p.use = giode.Button("Use this relay", giode.Styles{Background: "theme.primary", Color: "#FFFFFF", BorderRadius: 12}).OnClick(func() {
		p.open = false
		a.settings.mailbox.use(p.link)
	})
	p.no = giode.Button("Cancel", giode.Styles{Color: "theme.text", BorderRadius: 12}).Variant(giode.VariantGhost).OnClick(func() { p.open = false })
	p.dialog = giode.Dialog(&p.open, func() giode.Element {
		u, _ := url.Parse(p.link.URL)
		host := p.link.URL
		if u != nil {
			host = u.Host
		}
		return giode.Stack(giode.Styles{Gap: 14, MaxWidth: 340},
			text("Use this mailbox relay?", fsTitle, "theme.text", giode.FontWeightSemiBold),
			text("Contacts will leave encrypted messages for you at "+host+" while your phone is off. Only use a relay you or someone you trust runs.", fsSmall+1, "theme.muted"),
			giode.Row(giode.Styles{Gap: 8, Justify: giode.JustifyEnd, Width: -1}, p.no, p.use))
	}, giode.Styles{Background: "theme.surface", BorderRadius: 18})
	return p
}

func (p *relayPrompt) view() giode.Element { return p.dialog }

// OnOpenURL handles links that open the app: mssg://relay?… from the
// relay's QR code.
func (a *App) OnOpenURL(u *url.URL) {
	l, err := relay.ParseLink(u.String())
	if err != nil || l.URL == "" {
		a.toasts.Show(giode.ToastWarning, "That link isn't a relay link")
		return
	}
	a.relayPrompt.link = l
	a.relayPrompt.open = true
}
