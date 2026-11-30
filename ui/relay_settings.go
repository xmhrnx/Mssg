package ui

import (
	"time"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/relay"
)

// relaySettings edits this device's mailbox relay: where contacts leave
// messages while it's off.
type relaySettings struct {
	a     *App
	link  *giode.InputElement
	save  *giode.ButtonElement
	off   *giode.ButtonElement
	shown string // the saved link last put in the field
}

func newRelaySettings(a *App) *relaySettings {
	r := &relaySettings{a: a}
	r.link = textField("https://203.0.113.7:8443#t=…&p=…").Keyboard(giode.KeyboardURL).Submit(func(string) { r.apply() })
	r.link.Autocorrect(false)
	r.save = giode.Button("Save relay", giode.Styles{Background: "theme.primary", Color: "#FFFFFF", BorderRadius: 12}).OnClick(r.apply)
	r.off = giode.Button("Turn off", giode.Styles{Color: "theme.danger", BorderRadius: 12}).Variant(giode.VariantGhost).OnClick(func() {
		r.use(relay.Link{})
	})
	return r
}

// load shows the saved link, also when it changes underneath (adopted
// from a contact), unless the user is editing the field.
func (r *relaySettings) load() {
	saved := ""
	if l := r.a.svc.RelayStatus().Link; l.URL != "" {
		saved = l.String()
	}
	if saved != r.shown && !r.link.Focused() {
		r.shown = saved
		r.link.SetText(saved)
	}
}

func (r *relaySettings) apply() {
	l, err := relay.ParseLink(r.link.Text())
	if err != nil {
		r.a.toastError(err)
		return
	}
	r.use(l)
}

// use saves a relay link, from the field or a scanned QR code.
func (r *relaySettings) use(l relay.Link) {
	r.save.Loading(true)
	go func() {
		err := r.a.svc.SetRelay(l)
		r.a.g.Post(func() {
			r.save.Loading(false)
			if err != nil {
				r.a.toastError(err)
				return
			}
			if l.URL == "" {
				r.a.toasts.Show(giode.ToastInfo, "Relay turned off")
			} else {
				r.a.toasts.Show(giode.ToastSuccess, "Relay saved and shared with your contacts")
			}
		})
	}()
}

func (r *relaySettings) status() giode.Element {
	st := r.a.svc.RelayStatus()
	ic, color, msg := "wifi-off", "theme.muted", "Off: messages only move while you're both online."
	switch {
	case st.Link.URL == "":
	case st.Err != "":
		ic, color, msg = "circle-alert", "theme.danger", "Can't reach the relay: "+st.Err
	case st.OK:
		ic, color, msg = "check", "theme.success", "Connected · checked "+st.Checked.Format("15:04")
	case st.Checked.IsZero() || time.Since(st.Checked) < time.Minute:
		ic, color, msg = "clock", "theme.muted", "Connecting…"
	}
	items := []giode.Element{giode.Row(giode.Styles{Gap: 6, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
		icon(ic, 14, color), giode.Box(giode.Styles{FlexGrow: 1}, text(msg, fsSmall, color)))}
	if st.From != "" {
		items = append(items, text("Using "+st.From+"'s relay", fsSmall, "theme.muted"))
	}
	return giode.Stack(giode.Styles{Gap: 4}, items...)
}

func (r *relaySettings) view() giode.Element {
	r.load()
	buttons := []giode.Element{r.save}
	if r.a.svc.RelayStatus().Link.URL != "" {
		buttons = []giode.Element{r.off, r.save}
	}
	return section("MAILBOX RELAY",
		giode.Stack(giode.Styles{Width: -1, Gap: 10, Padding: giode.SymmetricInset(0, 12)},
			text("Holds messages for you while your phone is off or the app is closed", fsBody, "theme.text", giode.FontWeightMedium),
			text("Messages still go directly whenever you're both online. The relay only stores what it can't read: text, and a note that a file was sent; the file itself comes from the sender's phone. Scan the QR code your relay prints, or paste its link. Your contacts learn it from you, and those without a relay use yours.", fsSmall, "theme.muted"),
			r.link,
			r.status(),
			giode.Row(giode.Styles{Width: -1, Justify: giode.JustifyEnd, Gap: 8}, buttons...),
		))
}
