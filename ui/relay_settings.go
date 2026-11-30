package ui

import (
	"strings"
	"time"

	"github.com/xmhrnx/giode"
)

// relaySettings edits this device's mailbox relay: where contacts leave
// messages while it's off.
type relaySettings struct {
	a      *App
	url    *giode.InputElement
	token  *giode.InputElement
	save   *giode.ButtonElement
	loaded bool
}

func newRelaySettings(a *App) *relaySettings {
	r := &relaySettings{a: a}
	r.url = textField("https://relay.example.com").Keyboard(giode.KeyboardURL)
	r.url.Autocorrect(false)
	r.token = textField("Access token").Password(true)
	r.save = giode.Button("Save relay", giode.Styles{Background: "theme.primary", Color: "#FFFFFF", BorderRadius: 12}).OnClick(r.apply)
	return r
}

func (r *relaySettings) load() {
	if r.loaded {
		return
	}
	r.loaded = true
	set := r.a.svc.Settings()
	r.url.SetText(set.RelayURL)
	r.token.SetText(set.RelayToken)
}

func (r *relaySettings) apply() {
	url := strings.TrimSpace(r.url.Text())
	if url != "" && !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		url = "https://" + url
		r.url.SetText(url)
	}
	token := r.token.Text()
	r.save.Loading(true)
	go func() {
		err := r.a.svc.SetRelay(url, token)
		r.a.g.Post(func() {
			r.save.Loading(false)
			if err != nil {
				r.a.toastError(err)
				return
			}
			if url == "" {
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
	case st.URL == "":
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
	return section("MAILBOX RELAY",
		giode.Stack(giode.Styles{Width: -1, Gap: 10, Padding: giode.SymmetricInset(0, 12)},
			text("Holds messages for you while your phone is off or the app is closed", fsBody, "theme.text", giode.FontWeightMedium),
			text("Messages still go directly whenever you're both online. The relay only stores what it can't read: text, and a note that a file was sent; the file itself comes from the sender's phone. Your contacts learn this address from you, and those without a relay use yours.", fsSmall, "theme.muted"),
			r.url, r.token,
			giode.Row(giode.Styles{Width: -1, Align: giode.AlignCenter, Gap: 12, Wrap: giode.WrapNoWrap},
				giode.Box(giode.Styles{FlexGrow: 1}, r.status()), r.save),
		))
}
