package ui

import (
	"strings"
	"unicode"

	"github.com/xmhrnx/giode"
)

// composer is the message field with attachments, and send or
// record-voice buttons. Emoji come from the keyboard.
type composer struct {
	a      *App
	chat   *chatScreen
	peer   string
	drafts map[string]string

	field  *giode.InputElement
	attach *giode.IconButtonElement
	send   *giode.IconButtonElement
	mic    *giode.IconButtonElement

	attachSheet *attachSheet
	recorder    *voiceRecorder
}

func newComposer(a *App, chat *chatScreen) *composer {
	c := &composer{a: a, chat: chat, drafts: map[string]string{}}
	c.field = giode.Input.Text("Message", giode.Styles{
		Background: "theme.raised", BorderColor: "theme.raised", BorderRadius: 22,
		Padding: giode.SymmetricInset(16, 11), FontSize: fsBody + 1, Color: "theme.text",
	}).Lines(1, 6).SubmitOn(giode.SubmitEnterUnlessShift).
		Submit(func(string) { c.sendText() }).
		OnChange(func(string) {
			if c.peer != "" {
				a.svc.SendTyping(c.peer)
			}
		}).
		OnPaste(c.paste)
	c.field.SpellCheck(true)
	c.attach = iconButton("paperclip", 22, "Attach", func() { c.attachSheet.show(c.peer) })
	c.send = giode.IconButton(icon("send-horizontal", 20, "#FFFFFF"), giode.Styles{
		Width: 44, Height: 44, BorderRadius: 999, BackgroundGradient: gradientMine,
	}).Label("Send").OnClick(c.sendText)
	c.recorder = newVoiceRecorder(a)
	c.mic = giode.IconButton(icon("mic", 21, "#FFFFFF"), giode.Styles{
		Width: 44, Height: 44, BorderRadius: 999, BackgroundGradient: gradientMine,
	}).Label("Record a voice message").OnClick(func() { c.recorder.start(c.peer) })
	c.attachSheet = newAttachSheet(a)
	return c
}

// reset switches to another conversation, keeping each one's draft.
func (c *composer) reset(peer string) {
	c.saveDraft()
	c.peer = peer
	c.field.SetText(c.drafts[peer])
	c.recorder.cancel()
}

func (c *composer) saveDraft() {
	if c.peer != "" {
		c.drafts[c.peer] = c.field.Text()
	}
}

// hasText reports visible text, ignoring spaces and the invisible
// characters some keyboards leave behind.
func hasText(s string) bool {
	return strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == 0x200B || r == 0x200C || r == 0x200D || r == 0x2060 || r == 0xFEFF
	}) != ""
}

func (c *composer) sendText() {
	body := strings.TrimSpace(c.field.Text())
	if !hasText(body) || c.peer == "" {
		return
	}
	c.field.SetText("")
	delete(c.drafts, c.peer)
	peer := c.peer
	go func() {
		if _, err := c.a.svc.SendText(peer, body); err != nil {
			c.a.g.Post(func() { c.a.toastError(err) })
		}
	}()
}

// paste attaches a copied image, or pastes text.
func (c *composer) paste(pasteText func()) {
	peer := c.peer
	go func() {
		img, err := c.a.g.ReadClipboardImage(c.a.ctx())
		if err != nil || img == nil {
			c.a.g.Post(pasteText)
			return
		}
		c.a.sendImage(peer, img)
	}()
}

func (c *composer) view() giode.Element {
	if c.recorder.active() {
		return giode.Stack(giode.Styles{Width: -1}, c.recorder.view(), c.attachSheet.view())
	}
	// The microphone is always there; send joins it once there's text.
	actions := []giode.Element{c.attach, giode.Box(giode.Styles{FlexGrow: 1}, c.field), c.mic}
	if hasText(c.field.Text()) {
		actions = append(actions, c.send)
	}
	bar := giode.Row(giode.Styles{
		Width: -1, Gap: 4, Align: giode.AlignEnd, Wrap: giode.WrapNoWrap,
		Padding: giode.Inset{Top: 8, Bottom: 10, Left: 6, Right: 10}, Background: "theme.background",
	}, actions...)
	return giode.Stack(giode.Styles{Width: -1}, bar, c.attachSheet.view())
}
