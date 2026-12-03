// Package ui is the app's interface: the chat list, conversations,
// calls and settings, on top of the messenger engine.
package ui

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"time"

	"github.com/xmhrnx/giode"
	"github.com/xmhrnx/giode/styles/properties"

	"github.com/xmhrnx/mssg/internal/messenger"
	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

type phase int

const (
	phaseLoading phase = iota
	phaseOnboarding
	phaseReady
	phaseFailed
)

type screenID int

const (
	screenChats screenID = iota
	screenChat
	screenSettings
	screenContact
)

type route struct {
	screen screenID
	peer   string
}

// App is the root of the interface and the model it shows. Fields are
// owned by the UI goroutine; the engine's events reach them via Post.
type App struct {
	g      *giode.App
	svc    *messenger.Service
	images *imageCache
	toasts *giode.ToasterElement

	phase   phase
	failure string

	contacts []store.Contact
	// chosenNames are the names contacts chose for themselves; Name in
	// contacts is what this user sees (their nickname for them, if set).
	chosenNames map[string]string
	last        map[string]store.Message
	typing      map[string]time.Time

	stack []route

	onboarding *onboardingScreen
	chats      *chatsScreen
	chat       *chatScreen
	settings   *settingsScreen
	contact    *contactScreen
	addContact *addContactSheet
	viewer     *mediaViewer
	calls      *callManager
	voice      *voicePlayer

	relayPrompt  *relayPrompt
	linkApproval *linkApproval
	scanner      *qrScanner
	titleBar     *giode.TitleBarElement
	trayTip      string
	retry        *giode.ButtonElement

	foreground atomic.Bool
	keepAlive  func()

	// reloadSeq numbers contact reloads so an older one finishing late
	// doesn't overwrite a newer one.
	reloadSeq, appliedSeq int
	dataDir               string

	// The theme the system bars were last set for.
	barsSet  bool
	barsMode properties.Mode
}

// OnSystemThemeChange follows the phone's light or dark setting when the
// app's theme is "System".
func (a *App) OnSystemThemeChange(bool) {
	if a.svc == nil || a.svc.Settings().Theme == "system" || a.svc.Settings().Theme == "" {
		applyTheme("system")
	}
}

// New creates the root; Attach connects it to the window.
func New() *App {
	a := &App{
		last:   map[string]store.Message{},
		typing: map[string]time.Time{},
		stack:  []route{{screen: screenChats}},
	}
	a.foreground.Store(true)
	return a
}

// Setup registers the theme; call it before creating the window.
func Setup() error { return setupTheme() }

// Attach builds the screens for the window and starts the engine.
func (a *App) Attach(g *giode.App) {
	a.g = g
	a.images = newImageCache(g)
	a.toasts = giode.Toaster().Placement(giode.ToastTopCenter).Duration(4 * time.Second).Max(2)
	a.onboarding = newOnboardingScreen(a)
	a.chats = newChatsScreen(a)
	a.chat = newChatScreen(a)
	a.settings = newSettingsScreen(a)
	a.contact = newContactScreen(a)
	a.addContact = newAddContactSheet(a)
	a.viewer = newMediaViewer(a)
	a.calls = newCallManager(a)
	a.voice = newVoicePlayer(a)
	a.relayPrompt = newRelayPrompt(a)
	a.scanner = newQRScanner(a)
	a.linkApproval = newLinkApproval(a)
	a.setupDesktop()
	a.retry = secondaryButton("Try again", func() {
		a.phase, a.failure = phaseLoading, ""
		go a.start()
	})
	applyTheme("system")
	a.registerAutomation()
	go a.start()
}

func (a *App) start() {
	go discoverLAN()
	dir, st, err := openData()
	if err != nil {
		a.g.Post(func() { a.fail(err) })
		return
	}
	// Leftovers of sends interrupted by the app closing.
	os.RemoveAll(filepath.Join(dir, "tmp"))
	ev := messenger.Events{
		ContactsChanged: func() { a.g.Post(a.reloadContacts) },
		Message:         func(m store.Message) { a.g.Post(func() { a.onMessage(m) }) },
		MessageDeleted: func(peer, id string) {
			a.g.Post(func() {
				a.chat.onDeleted(peer, id)
				a.reloadContacts()
			})
		},
		Typing: func(peer string) { a.g.Post(func() { a.typing[peer] = time.Now() }) },
		Call: func(peer, device string, c wire.Call) {
			a.g.Post(func() { a.calls.onSignal(peer, device, c) })
		},
		DevicesChanged: func() { a.g.Post(a.onDevicesChanged) },
		Unlinked:       func() { a.g.Post(a.onUnlinked) },
		InviteRedeemed: func(c store.Contact) {
			a.g.Post(func() { a.onInviteRedeemed(c) })
		},
		RelayStatus: func() { a.g.Invalidate() },
		Incoming:    func(c store.Contact, m store.Message) { a.g.Post(func() { a.notifyIncoming(c, m) }) },
	}
	svc, err := messenger.New(context.Background(), messenger.Options{
		Store: st, DataDir: dir, DHTServer: giode.IsPlatform(giode.PlatformDesktop), Events: ev,
	})
	if err != nil {
		st.Close()
		a.g.Post(func() { a.fail(err) })
		return
	}
	a.g.Post(func() {
		a.svc = svc
		a.dataDir = dir
		applyTheme(svc.Settings().Theme)
		if !svc.HasAccount() {
			a.phase = phaseOnboarding
		} else {
			a.phase = phaseReady
			a.applyStayOnline()
			go nameThisDevice(svc)
		}
		a.reloadContacts()
	})
}

func (a *App) fail(err error) {
	a.phase = phaseFailed
	a.failure = err.Error()
}

// reloadContacts reads contacts and their last messages off the UI
// goroutine. Call it on the UI goroutine.
func (a *App) reloadContacts() {
	svc := a.svc
	if svc == nil {
		return
	}
	a.reloadSeq++
	seq := a.reloadSeq
	go func() {
		cs, err := svc.Contacts()
		if err != nil {
			a.g.Post(func() { a.toastError(err) })
			return
		}
		last := map[string]store.Message{}
		for _, c := range cs {
			if m, ok, err := svc.Store().LastMessage(c.PeerID); err == nil && ok {
				last[c.PeerID] = m
			}
		}
		chosen := map[string]string{}
		for i, c := range cs {
			chosen[c.PeerID] = c.Name
			cs[i].Name = displayName(c)
		}
		a.g.Post(func() {
			if seq < a.appliedSeq {
				return // a newer reload already applied
			}
			a.appliedSeq = seq
			a.contacts, a.last, a.chosenNames = cs, last, chosen
			a.sortContacts()
			a.updateTray()
		})
	}()
}

// sortContacts orders chats by their latest activity.
func (a *App) sortContacts() {
	at := func(c store.Contact) time.Time {
		if m, ok := a.last[c.PeerID]; ok {
			return m.Time
		}
		return c.Added
	}
	sort.SliceStable(a.contacts, func(i, j int) bool { return at(a.contacts[i]).After(at(a.contacts[j])) })
}

func (a *App) onMessage(m store.Message) {
	if l, ok := a.last[m.Peer]; !ok || m.Seq >= l.Seq {
		a.last[m.Peer] = m
		a.sortContacts()
	}
	delete(a.typing, m.Peer)
	a.chat.onMessage(m)
}

// displayName is what the user sees a contact as.
func displayName(c store.Contact) string {
	switch {
	case c.Nickname != "":
		return c.Nickname
	case c.Name != "":
		return c.Name
	}
	return shortID(c.PeerID)
}

func (a *App) contactByID(peer string) (store.Contact, bool) {
	for _, c := range a.contacts {
		if c.PeerID == peer {
			return c, true
		}
	}
	return store.Contact{}, false
}

// isTyping reports a typing signal from the last few seconds.
func (a *App) isTyping(peer string) bool {
	t, ok := a.typing[peer]
	return ok && time.Since(t) < 5*time.Second
}

func (a *App) onInviteRedeemed(c store.Contact) {
	a.addContact.redeemed(c)
	a.toasts.Show(giode.ToastSuccess, c.Name+" is now a contact")
	giode.Haptic(giode.HapticSuccess)
}

func (a *App) notifyIncoming(c store.Contact, m store.Message) {
	if a.svc == nil || c.Muted || !a.svc.Settings().NotifyOnMessages {
		return
	}
	if c2, ok := a.contactByID(c.PeerID); ok {
		c = c2 // with the user's nickname for them
	}
	if a.foreground.Load() {
		// The chat list shows new messages itself, and so does their chat.
		if r := a.top(); r.screen != screenChats && (r.screen != screenChat || r.peer != c.PeerID) {
			peer := c.PeerID
			a.toasts.ShowAction(giode.ToastInfo, c.Name+": "+clipText(preview(m), 80), "Open", func() { a.openChat(peer) })
		}
		return
	}
	// With notifications off or unsupported, the unread badge is all
	// that's left; there's no one to tell while the app is hidden.
	_ = a.g.Notify(c.Name, preview(m))
}

func clipText(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func (a *App) toastError(err error) {
	if err != nil {
		a.toasts.Show(giode.ToastError, err.Error())
	}
}

// push opens a screen over the current one.
func (a *App) push(r route) {
	a.stack = append(a.stack, r)
	a.routeChanged()
}

// back returns to the previous screen.
func (a *App) back() {
	if len(a.stack) > 1 {
		a.stack = a.stack[:len(a.stack)-1]
		a.routeChanged()
	}
}

// home returns to the chat list.
func (a *App) home() {
	a.stack = a.stack[:1]
	a.routeChanged()
}

func (a *App) top() route { return a.stack[len(a.stack)-1] }

func (a *App) routeChanged() {
	r := a.top()
	if r.screen == screenChat {
		a.chat.open(r.peer)
	} else {
		a.chat.close()
	}
	if r.screen == screenContact {
		a.contact.open(r.peer)
	}
}

// openChat shows a conversation.
func (a *App) openChat(peer string) {
	if a.top().screen == screenChat && a.top().peer == peer {
		return
	}
	a.stack = a.stack[:1]
	a.push(route{screen: screenChat, peer: peer})
}

// OnBackground is called when the app leaves the screen, on Android's
// main thread: the work goes to the UI goroutine.
func (a *App) OnBackground() {
	a.foreground.Store(false)
	a.g.Post(func() {
		// A recording carries on: the microphone permission prompt and
		// switching apps briefly background the app.
		a.voice.stop()
		if a.svc != nil {
			a.svc.SetActiveChat("")
		}
	})
}

// OnForeground is called when the app returns.
func (a *App) OnForeground() {
	a.foreground.Store(true)
	a.g.Post(func() {
		if a.svc != nil && a.top().screen == screenChat {
			a.svc.SetActiveChat(a.top().peer)
		}
		if a.svc != nil {
			a.svc.Refresh()
			go discoverLAN()
		}
	})
}

// applyStayOnline keeps the app running with the window closed while
// the setting is on: Android's foreground service, the tray on computers.
func (a *App) applyStayOnline() {
	want := a.svc.Settings().StayOnline
	if isDesktop() {
		a.g.SetCloseToTray(want && giode.TraySupported())
		return
	}
	switch {
	case want && a.keepAlive == nil:
		release, err := a.g.KeepAlive("Online for messages and calls")
		if err != nil {
			a.toasts.Show(giode.ToastWarning, "Can't stay online in the background on this device")
			return
		}
		a.keepAlive = release
	case !want && a.keepAlive != nil:
		a.keepAlive()
		a.keepAlive = nil
	}
}

// View is the window's content, built every frame.
func (a *App) View() giode.Element {
	if m := properties.CurrentMode(); !a.barsSet || m != a.barsMode {
		a.barsSet, a.barsMode = true, m
		setLightBars(m == properties.ModeLight)
	}
	var page giode.Element
	switch a.phase {
	case phaseLoading:
		page = splash("")
	case phaseFailed:
		page = giode.Stack(giode.Styles{Width: -1, Height: -1, Align: giode.AlignCenter},
			giode.Box(giode.Styles{Width: -1, FlexGrow: 1}, splash(a.failure)),
			giode.Box(giode.Styles{Width: -1, MaxWidth: 320, Padding: giode.Inset{Bottom: 48}}, a.retry))
	case phaseOnboarding:
		page = a.onboarding.view()
	default:
		page = a.readyView()
	}
	if a.titleBar != nil {
		page = giode.Stack(giode.Styles{Width: -1, Height: -1}, a.titleBar, giode.Box(giode.Styles{Width: -1, FlexGrow: 1}, page))
	}
	return giode.Box(giode.Styles{Width: -1, Height: -1, Background: "theme.background"},
		page, a.toasts)
}

func (a *App) readyView() giode.Element {
	if len(a.stack) > 1 {
		giode.HandleBack(a.back)
	}
	page := giode.Responsive(
		giode.Breakpoint{MaxWidth: 760, Name: "compact", View: func() giode.Element { return a.screenView(true) }},
		giode.Breakpoint{View: a.splitView},
	)
	return giode.Box(giode.Styles{Width: -1, Height: -1},
		page, a.addContact.view(), a.viewer.view(), a.calls.view(), a.relayPrompt.view(), a.linkApproval.view(), a.scanner.view())
}

// screenView is the screen on top: on a phone the chat list too.
func (a *App) screenView(withList bool) giode.Element {
	switch r := a.top(); r.screen {
	case screenChat:
		return a.chat.view()
	case screenSettings:
		return a.settings.view()
	case screenContact:
		return a.contact.view()
	}
	if withList {
		return a.chats.view()
	}
	return emptyPane()
}

// splitView is the wide layout: chats on the left, the open one beside.
func (a *App) splitView() giode.Element {
	return giode.Row(giode.Styles{Width: -1, Height: -1, Wrap: giode.WrapNoWrap, Align: giode.AlignStretch},
		giode.Box(giode.Styles{Width: 360, Height: -1, BorderColor: hairline, BorderWidth: 1}, a.chats.view()),
		giode.Box(giode.Styles{FlexGrow: 1, Height: -1}, a.screenView(false)),
	)
}

// emptyPane fills the right side before a chat is chosen.
func emptyPane() giode.Element {
	return giode.Stack(giode.Styles{Width: -1, Height: -1, Align: giode.AlignCenter, Justify: giode.JustifyCenter, Gap: 16, Background: "theme.chatBg"},
		logoMark(72),
		text("Choose a chat", fsTitle, "theme.text", giode.FontWeightSemiBold),
		giode.Row(giode.Styles{Gap: 6, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
			icon("lock", 13, "theme.muted"), text("End-to-end encrypted, straight between devices", fsSmall, "theme.muted")))
}

// nameThisDevice names this device on the account's list, for accounts
// made before devices had names.
func nameThisDevice(svc *messenger.Service) {
	for _, d := range svc.OwnDevices().Devices {
		if d.ID == svc.DeviceID() && d.Name == "" {
			svc.RenameDevice(d.ID, deviceName())
		}
	}
}
