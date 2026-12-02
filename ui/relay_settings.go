package ui

import (
	"net/url"
	"time"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/messenger"
	"github.com/xmhrnx/mssg/internal/relay"
)

// relaySettings lists this device's mailbox relays: where contacts leave
// messages while it's off. Several give fallbacks; all are read.
type relaySettings struct {
	a    *App
	link *giode.InputElement
	add_ *giode.ButtonElement
	scan *giode.ButtonElement
}

func newRelaySettings(a *App) *relaySettings {
	r := &relaySettings{a: a}
	r.link = textField("Paste a relay link").Keyboard(giode.KeyboardURL).Submit(func(string) { r.addTyped() })
	r.link.Autocorrect(false)
	r.add_ = giode.Button("Add", giode.Styles{Background: "theme.primary", Color: "#FFFFFF", BorderRadius: 12}).OnClick(r.addTyped)
	r.scan = secondaryButton("Scan the relay's QR code", func() {
		a.scanner.show("Scan your relay's QR code", a.handleLink)
	}).Icon(icon("camera", 18, "theme.text"))
	return r
}

func (r *relaySettings) addTyped() {
	l, err := relay.ParseLink(r.link.Text())
	if err != nil {
		r.a.toastError(err)
		return
	}
	if l.URL == "" {
		return
	}
	r.link.SetText("")
	r.add(l)
}

// add saves a relay, from the field, a scan or an opened link.
func (r *relaySettings) add(l relay.Link) {
	go func() {
		err := r.a.svc.AddRelay(l)
		r.a.g.Post(func() {
			if err != nil {
				r.a.toastError(err)
				return
			}
			r.a.toasts.Show(giode.ToastSuccess, "Relay added and shared with your contacts")
		})
	}()
}

func (r *relaySettings) remove(u string) {
	go func() {
		err := r.a.svc.RemoveRelay(u)
		r.a.g.Post(func() { r.a.toastError(err) })
	}()
}

// row is one relay: its address, how reading it goes, and Remove.
func (r *relaySettings) row(st messenger.RelayState) giode.Element {
	host := st.Link.URL
	if u, err := url.Parse(st.Link.URL); err == nil {
		host = u.Host
	}
	ic, color, msg := "clock", "theme.muted", "Connecting…"
	switch {
	case st.Err != "":
		ic, color, msg = "circle-alert", "theme.danger", "Can't reach it: "+st.Err
	case st.OK:
		ic, color, msg = "check", "theme.success", "Connected · checked "+st.Checked.Format("15:04")
	case !st.Checked.IsZero() && time.Since(st.Checked) > time.Minute:
		msg = "Not checked for a while"
	}
	info := []giode.Element{
		line(host, fsBody, "theme.text", giode.FontWeightMedium),
		giode.Row(giode.Styles{Gap: 6, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
			icon(ic, 13, color), giode.Box(giode.Styles{FlexGrow: 1}, line(msg, fsSmall, color))),
	}
	if st.From != "" {
		info = append(info, text("Shared by "+st.From+"; follows their changes", fsSmall, "theme.muted"))
	}
	row := []giode.Element{giode.Stack(giode.Styles{Gap: 3, FlexGrow: 1}, info...)}
	if st.From == "" {
		u := st.Link.URL
		rm := giode.Keyed("relay-remove", u, func() *giode.IconButtonElement {
			return iconButton("trash-2", 18, "Remove relay", func() { r.remove(u) })
		})
		row = append(row, rm)
	}
	return giode.Row(giode.Styles{Width: -1, Gap: 8, Align: giode.AlignCenter, Padding: giode.SymmetricInset(0, 10), Wrap: giode.WrapNoWrap}, row...)
}

func (r *relaySettings) view() giode.Element {
	states := r.a.svc.Relays()
	items := []giode.Element{
		giode.Stack(giode.Styles{Width: -1, Gap: 6, Padding: giode.Inset{Top: 12}},
			text("Hold messages while your phone is off or the app is closed", fsBody, "theme.text", giode.FontWeightMedium),
			text("Messages still go straight between phones whenever you're both online. A relay only keeps what it can't read: text, and a note that a file was sent; files come from the sender's phone. With several relays, if one is down the next is used. Contacts learn your relays from you, and ones without their own use yours.", fsSmall, "theme.muted")),
	}
	if len(states) == 0 {
		items = append(items, giode.Row(giode.Styles{Gap: 6, Align: giode.AlignCenter, Padding: giode.SymmetricInset(0, 8)},
			icon("wifi-off", 14, "theme.muted"), text("No relay: messages only move while you're both online.", fsSmall, "theme.muted")))
	}
	for _, st := range states {
		items = append(items, r.row(st))
	}
	add := []giode.Element{}
	if !isDesktop() {
		add = append(add, r.scan)
	}
	add = append(add, giode.Row(giode.Styles{Width: -1, Gap: 8, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
		giode.Box(giode.Styles{FlexGrow: 1}, r.link), r.add_))
	items = append(items, giode.Stack(giode.Styles{Width: -1, Gap: 8, Padding: giode.Inset{Top: 4, Bottom: 12}}, add...))
	return section("MAILBOX RELAYS", giode.Stack(giode.Styles{Width: -1, Gap: 2}, items...))
}
