package ui

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/invite"
	"github.com/xmhrnx/mssg/internal/relay"
)

var bareCode = regexp.MustCompile(`^[0-9]+-[a-z]+(-[a-z]+)+$`)

// inviteURL is what an invite's QR code holds: scanned with the phone's
// camera it opens the app, which redeems it.
func inviteURL(code string) string {
	return "mssg://invite?code=" + url.QueryEscape(code)
}

// inviteCode reads an invite code from a scanned or opened link, or a
// code typed as is.
func inviteCode(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if u, err := url.Parse(s); err == nil && u.Scheme == relay.AppScheme && u.Host == "invite" {
		code := invite.NormalizeCode(u.Query().Get("code"))
		return code, code != ""
	}
	code := invite.NormalizeCode(s)
	return code, bareCode.MatchString(code)
}

// handleLink acts on a link from a QR code or one that opened the app:
// an invite, or a relay.
func (a *App) handleLink(s string) {
	if code, ok := linkCode(s); ok {
		if a.svc == nil || !a.svc.HasAccount() {
			return // a new device shows its own code; it doesn't read one
		}
		a.linkApproval.readCode(code)
		return
	}
	if code, ok := inviteCode(s); ok {
		a.addContact.redeemCode(code)
		return
	}
	if l, err := relay.ParseLink(s); err == nil && l.URL != "" && (strings.HasPrefix(s, relay.AppScheme+"://") || l.Pin != "" || l.Token != "") {
		a.relayPrompt.ask(l)
		return
	}
	a.toasts.Show(giode.ToastWarning, "That code isn't a Mssg invite or relay")
}
