package ui

import (
	"context"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/invite"
	"github.com/xmhrnx/mssg/internal/mediakit"
	"github.com/xmhrnx/mssg/internal/relay"
	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// linkURL is what a new device's QR code holds.
func linkURL(code string) string {
	return relay.AppScheme + "://link?code=" + url.QueryEscape(code)
}

// linkCode reads a device-link code from a scanned link.
func linkCode(s string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != relay.AppScheme || u.Host != "link" {
		return "", false
	}
	code := invite.NormalizeCode(u.Query().Get("code"))
	return code, code != ""
}

// deviceName names this device on the account's list.
func deviceName() string {
	switch {
	case giode.IsPlatform(giode.PlatformAndroid):
		return "Android phone"
	case giode.IsPlatform(giode.PlatformIOS):
		return "iPhone"
	}
	kind := map[string]string{"windows": "Windows", "darwin": "Mac", "linux": "Linux"}[runtime.GOOS]
	if kind == "" {
		kind = "Computer"
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h + " (" + kind + ")"
	}
	return kind
}

// isPhoneName reports a device named as a phone by deviceName.
func isPhoneName(name string) bool {
	return name == "Android phone" || name == "iPhone"
}

func (a *App) onDevicesChanged() {
	a.settings.profileChanged()
	a.settings.devices.reload()
}

// onUnlinked starts over after another device removed this one: the
// account's data leaves with it.
func (a *App) onUnlinked() {
	svc := a.svc
	if svc == nil {
		return
	}
	a.svc = nil
	a.phase = phaseLoading
	a.contacts, a.last = nil, map[string]store.Message{}
	a.stack = []route{{screen: screenChats}}
	dir := a.dataDir
	go func() {
		svc.Close()
		svc.Store().Close()
		os.Remove(filepath.Join(dir, "mssg.db"))
		os.RemoveAll(filepath.Join(dir, "attachments"))
		a.g.Post(func() {
			a.onboarding = newOnboardingScreen(a)
			a.settings = newSettingsScreen(a)
			a.toasts.Show(giode.ToastInfo, "This device was removed from your account")
		})
		a.start()
	}()
}

// linkWait is the new device's side of linking: a code to show, and
// the wait for the account.
type linkWait struct {
	a      *App
	gen    int
	cancel context.CancelFunc
	code   string
	qr     image.Image
	err    string
	retry  *giode.ButtonElement
	back   *giode.ButtonElement
	copy   *giode.ButtonElement
	onBack func()
}

func newLinkWait(a *App, onBack func()) *linkWait {
	w := &linkWait{a: a, onBack: onBack}
	w.retry = primaryButton("Get a new code", w.start)
	w.back = secondaryButton("Back", w.stop)
	w.copy = secondaryButton("Copy code", func() {
		a.g.SetClipboard(w.code)
		a.toasts.Show(giode.ToastSuccess, "Code copied")
	}).Icon(icon("copy", 18, "theme.text"))
	return w
}

func (w *linkWait) start() {
	if w.cancel != nil {
		w.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	w.cancel = cancel
	w.gen++
	gen := w.gen
	w.code, w.qr, w.err = "", nil, ""
	post := func(fn func()) {
		w.a.g.Post(func() {
			if gen == w.gen {
				fn()
			}
		})
	}
	svc := w.a.svc
	go func() {
		lw, err := svc.StartLink(ctx, deviceName())
		if err != nil {
			post(func() { w.err = friendly(err) })
			return
		}
		qr, _ := mediakit.QRImage(linkURL(lw.Code), 720)
		post(func() { w.code, w.qr = lw.Code, qr })
		err = <-lw.Done
		post(func() {
			if err != nil {
				w.err = friendly(err)
				return
			}
			w.cancel = nil
			w.a.linked()
		})
	}()
}

func (w *linkWait) stop() {
	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	w.gen++
	if w.onBack != nil {
		w.onBack()
	}
}

func (w *linkWait) view() giode.Element {
	steps := "On the device that already has Mssg, open Settings > Linked devices > Link a device. Scan this code with it, or type the words."
	items := []giode.Element{
		text("Link to your account", fsTitle+2, "theme.text", giode.FontWeightBold),
		giode.Text(steps, giode.Styles{FontSize: fsSmall + 1, Color: "theme.muted", TextAlign: giode.TextAlignCenter, LineHeight: 20}),
	}
	switch {
	case w.err != "":
		items = append(items, centerNote(icon("wifi-off", 30, "theme.danger"), w.err), w.retry)
	case w.code == "":
		items = append(items, centerNote(giode.Spinner(giode.Styles{Width: 28, Color: "theme.primary"}), "Creating a one-time code…"))
	default:
		items = append(items,
			qrCard(w.qr),
			codeView(w.code),
			giode.Row(giode.Styles{Gap: 8, Align: giode.AlignCenter},
				giode.Spinner(giode.Styles{Width: 14, Color: "theme.muted"}),
				text("Waiting for your other device to approve…", fsSmall, "theme.muted")),
			w.copy)
	}
	items = append(items, w.back)
	return giode.Stack(giode.Styles{Width: -1, Gap: 16, Align: giode.AlignCenter}, items...)
}

// qrCard shows a QR code on white, as scanners like it.
func qrCard(qr image.Image) giode.Element {
	if qr == nil {
		return giode.Box(giode.Styles{Width: 232, Height: 232})
	}
	return giode.Box(giode.Styles{Padding: giode.UniformInset(14), Background: "#FFFFFF", BorderRadius: 20,
		BoxShadow: giode.BoxShadow{Y: 6, Blur: 20, Color: "#00000033"}},
		giode.Image(qr, giode.Styles{Width: 204, Height: 204, Fit: giode.FitContain}))
}

// linked finishes onboarding on a device that joined an account.
func (a *App) linked() {
	a.phase = phaseReady
	set := a.svc.Settings()
	if giode.IsPlatform(giode.PlatformAndroid) || isDesktop() {
		set.StayOnline = true
		go a.svc.SaveSettings(set)
	}
	a.applyStayOnline()
	a.reloadContacts()
	a.toasts.Show(giode.ToastSuccess, "Linked. Your chats are on their way")
	giode.Haptic(giode.HapticSuccess)
}

// linkApproval is the existing device's side: read a new device's code,
// confirm, and send it the account.
type linkApproval struct {
	a       *App
	open    bool
	sheet   *giode.SheetElement
	scan    *giode.ButtonElement
	input   *giode.InputElement
	read    *giode.ButtonElement
	approve *giode.ButtonElement
	cancel  *giode.ButtonElement
	req     *wire.LinkRequest
	err     string
	busy    bool
}

func newLinkApproval(a *App) *linkApproval {
	l := &linkApproval{a: a}
	l.scan = primaryButton("Scan the code on the new device", func() {
		l.hide()
		a.scanner.show("Scan the code on your new device", a.handleLink)
	}).Icon(icon("camera", 18, "#FFFFFF"))
	l.input = textField("e.g. 7-guitarist-revenge").Submit(func(string) { l.readTyped() })
	l.input.Autocorrect(false)
	l.read = primaryButton("Continue", l.readTyped)
	l.approve = primaryButton("Link this device", l.doApprove)
	l.cancel = secondaryButton("Cancel", l.hide)
	l.sheet = giode.Sheet(&l.open, l.body).Title("Link a device").Adaptive(true)
	return l
}

func (l *linkApproval) show() {
	l.open, l.req, l.err, l.busy = true, nil, "", false
	l.input.SetText("")
	l.read.Loading(false)
	l.approve.Loading(false)
}

func (l *linkApproval) hide() { l.open = false }

func (l *linkApproval) readTyped() {
	code := invite.NormalizeCode(l.input.Text())
	if c, ok := linkCode(l.input.Text()); ok {
		code = c
	}
	if code == "" {
		l.err = "Type the words shown on the new device."
		return
	}
	l.readCode(code)
}

// readCode opens the new device's request, from a scan or typed words.
func (l *linkApproval) readCode(code string) {
	l.open, l.err, l.req, l.busy = true, "", nil, true
	l.read.Loading(true)
	svc := l.a.svc
	go func() {
		ctx, cancel := context.WithTimeout(l.a.ctx(), 2*time.Minute)
		defer cancel()
		req, err := svc.ReadLinkRequest(ctx, code)
		l.a.g.Post(func() {
			l.busy = false
			l.read.Loading(false)
			if err != nil {
				l.err = friendly(err)
				return
			}
			l.req = &req
		})
	}()
}

func (l *linkApproval) doApprove() {
	if l.req == nil || l.busy {
		return
	}
	req := *l.req
	l.busy, l.err = true, ""
	l.approve.Loading(true)
	svc := l.a.svc
	go func() {
		ctx, cancel := context.WithTimeout(l.a.ctx(), 5*time.Minute)
		defer cancel()
		err := svc.ApproveLink(ctx, req)
		l.a.g.Post(func() {
			l.busy = false
			l.approve.Loading(false)
			if err != nil {
				l.err = friendly(err)
				return
			}
			l.hide()
			l.a.settings.devices.reload()
			l.a.toasts.Show(giode.ToastSuccess, deviceLabel(req.Name)+" is linked")
		})
	}()
}

func deviceLabel(name string) string {
	if strings.TrimSpace(name) == "" {
		return "The new device"
	}
	return name
}

func (l *linkApproval) body() giode.Element {
	var items []giode.Element
	if l.req != nil {
		items = append(items,
			giode.Row(giode.Styles{Width: -1, Justify: giode.JustifyCenter},
				giode.Box(giode.Styles{Width: 72, Height: 72, BorderRadius: 999, Background: "theme.raised", Align: giode.AlignCenter, Justify: giode.JustifyCenter},
					icon("monitor-smartphone", 32, "theme.primary"))),
			giode.Text("Link “"+deviceLabel(l.req.Name)+"” to your account?", giode.Styles{FontSize: fsTitle, Color: "theme.text", FontWeight: giode.FontWeightSemiBold, TextAlign: giode.TextAlignCenter, Width: -1}),
			giode.Text("It will send and receive messages as you, and get your contacts and recent chats. Only approve a device you're holding.",
				giode.Styles{FontSize: fsSmall + 1, Color: "theme.muted", TextAlign: giode.TextAlignCenter, LineHeight: 20, Width: -1}),
		)
		if l.err != "" {
			items = append(items, errorLine(l.err))
		}
		items = append(items, giode.Row(giode.Styles{Gap: 10, Width: -1, Wrap: giode.WrapNoWrap},
			giode.Box(giode.Styles{FlexGrow: 1}, l.cancel), giode.Box(giode.Styles{FlexGrow: 1}, l.approve)))
		return giode.Stack(giode.Styles{Width: -1, Gap: 16, Padding: giode.Inset{Bottom: 20}}, items...)
	}
	items = append(items, giode.Text("On the new device, choose “I already use Mssg” to see a code.",
		giode.Styles{FontSize: fsSmall + 1, Color: "theme.muted", LineHeight: 20}))
	if !isDesktop() {
		items = append(items, l.scan,
			giode.Row(giode.Styles{Width: -1, Gap: 10, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
				giode.Box(giode.Styles{FlexGrow: 1}, giode.Divider(giode.Styles{Color: hairline})),
				text("or type the code", fsSmall, "theme.muted"),
				giode.Box(giode.Styles{FlexGrow: 1}, giode.Divider(giode.Styles{Color: hairline}))))
	}
	items = append(items, l.input)
	if l.err != "" {
		items = append(items, errorLine(l.err))
	}
	items = append(items, l.read)
	return giode.Stack(giode.Styles{Width: -1, Gap: 14, Padding: giode.Inset{Bottom: 20}}, items...)
}

func errorLine(msg string) giode.Element {
	return giode.Row(giode.Styles{Gap: 8, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
		icon("circle-alert", 16, "theme.danger"),
		giode.Box(giode.Styles{FlexGrow: 1}, text(msg, fsSmall, "theme.danger")))
}

func (l *linkApproval) view() giode.Element { return l.sheet }
