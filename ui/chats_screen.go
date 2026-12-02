package ui

import (
	"strings"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/store"
)

// chatsScreen is the home screen: every conversation, newest first.
type chatsScreen struct {
	a        *App
	search   *giode.InputElement
	list     *giode.LazyListElement
	add      *giode.IconButtonElement
	settings *giode.IconButtonElement
	fab      *giode.IconButtonElement
	share    *giode.ButtonElement
	enter    *giode.ButtonElement
	shown    []store.Contact
	actions  *chatListActions
}

func newChatsScreen(a *App) *chatsScreen {
	s := &chatsScreen{a: a, actions: newChatListActions(a)}
	s.search = giode.Input.Text("Search", giode.Styles{
		Background: "theme.raised", BorderColor: "theme.raised", BorderRadius: 12,
		Padding: giode.SymmetricInset(14, 10), FontSize: fsBody, Color: "theme.text",
	})
	s.list = giode.LazyList(
		func() int { return len(s.shown) },
		func(i int) any { return s.shown[i].PeerID },
		func(i int) giode.Element { return s.row(s.shown[i]) },
	)
	s.add = iconButton("user-plus", 22, "Add contact", func() { a.addContact.show(addModeShare) })
	s.settings = iconButton("settings", 22, "Settings", func() { a.push(route{screen: screenSettings}) })
	s.fab = roundAction("plus", 58, "New chat", gradientMine, func() { a.addContact.show(addModeShare) })
	s.share = primaryButton("Show my invite code", func() { a.addContact.show(addModeShare) }).Icon(icon("user-plus", 18, "#FFFFFF"))
	if isDesktop() {
		// Computers type the code; scanning is for phones.
		s.enter = secondaryButton("Enter a friend's code", func() { a.addContact.show(addModeEnter) }).Icon(icon("keyboard", 18, "theme.text"))
	} else {
		s.enter = secondaryButton("Scan a friend's code", func() {
			a.scanner.show("Scan your contact's code", a.handleLink)
		}).Icon(icon("camera", 18, "theme.text"))
	}
	return s
}

// row is one chat: tap opens it; a long press or right click opens its
// menu; swiping left reveals More and Delete.
func (s *chatsScreen) row(c store.Contact) giode.Element {
	p := giode.Keyed("chat-rows", c.PeerID, func() *giode.PressableElement {
		peer := c.PeerID
		return giode.Pressable(nil).
			OnClick(func(giode.ClickEvent) { s.a.openChat(peer) }).
			OnLongPress(func(giode.ClickEvent) { s.actions.show(peer) }).
			OnSecondaryClick(func(giode.ClickEvent) { s.actions.show(peer) })
	})
	p.Label(c.Name)
	p.Content(func(st giode.PressState) giode.Element { return s.a.chatRow(c, st) })
	return giode.Keyed("chat-swipe", c.PeerID, func() *giode.SwipeableElement {
		peer := c.PeerID
		return giode.Swipeable(func() giode.Element { return p }, nil, []giode.SwipeAction{
			{Label: "More", Icon: icon("ellipsis-vertical", 18, "#FFFFFF"), Background: "theme.secondary", Color: "#FFFFFF",
				OnTap: func() { s.actions.show(peer) }},
			{Label: "Delete", Icon: icon("trash-2", 18, "#FFFFFF"), Background: "theme.danger", Color: "#FFFFFF",
				OnTap: func() { s.actions.askDelete(peer) }},
		})
	})
}

func (s *chatsScreen) filter() {
	q := strings.ToLower(strings.TrimSpace(s.search.Text()))
	s.shown = s.shown[:0]
	for _, c := range s.a.contacts {
		if q == "" || strings.Contains(strings.ToLower(c.Name), q) {
			s.shown = append(s.shown, c)
		}
	}
}

func (s *chatsScreen) view() giode.Element {
	s.filter()
	header := giode.Row(giode.Styles{Width: -1, Align: giode.AlignCenter, Padding: giode.Inset{Top: 14, Left: 20, Right: 8, Bottom: 6}, Wrap: giode.WrapNoWrap},
		giode.Box(giode.Styles{FlexGrow: 1}, text("Chats", fsHuge, "theme.text", giode.FontWeightBold)),
		s.add, s.settings,
	)
	var body giode.Element
	switch {
	case len(s.a.contacts) == 0:
		body = s.empty()
	case len(s.shown) == 0:
		body = giode.Stack(giode.Styles{Width: -1, Padding: giode.UniformInset(40), Align: giode.AlignCenter},
			text("No chats match", fsBody, "theme.muted"))
	default:
		body = giode.Box(giode.Styles{Width: -1, FlexGrow: 1}, s.list)
	}
	items := []giode.Element{header}
	if len(s.a.contacts) > 0 {
		items = append(items, giode.Box(giode.Styles{Width: -1, Padding: giode.Inset{Left: 16, Right: 16, Bottom: 8}}, s.search))
	}
	items = append(items, body)
	page := giode.Stack(giode.Styles{Width: -1, Height: -1}, items...)
	if len(s.a.contacts) == 0 {
		return giode.Box(giode.Styles{Width: -1, Height: -1}, page, s.actions.view())
	}
	return giode.Box(giode.Styles{Width: -1, Height: -1}, page,
		giode.Box(giode.Styles{Position: giode.PositionAbsolute, Right: 20, Bottom: 24, ZIndex: 2}, s.fab),
		s.actions.view())
}

func (s *chatsScreen) empty() giode.Element {
	return giode.Stack(giode.Styles{Width: -1, FlexGrow: 1, Align: giode.AlignCenter, Justify: giode.JustifyCenter, Padding: giode.UniformInset(28)},
		giode.Stack(giode.Styles{Width: -1, MaxWidth: 380, Gap: 22, Align: giode.AlignCenter},
			giode.Box(giode.Styles{Width: 120, Height: 120, BorderRadius: 999, Background: "theme.raised", Align: giode.AlignCenter, Justify: giode.JustifyCenter},
				giode.Box(giode.Styles{Width: 72, Height: 72, BorderRadius: 22, BackgroundGradient: gradientHero, Align: giode.AlignCenter, Justify: giode.JustifyCenter},
					icon("sparkles", 34, "#FFFFFF"))),
			giode.Stack(giode.Styles{Gap: 8, Align: giode.AlignCenter},
				text("Start your first chat", fsTitle+2, "theme.text", giode.FontWeightBold),
				giode.Text(emptyHint(),
					giode.Styles{FontSize: fsSmall + 1, Color: "theme.muted", TextAlign: giode.TextAlignCenter, LineHeight: 20}),
			),
			giode.Stack(giode.Styles{Gap: 10, Width: -1}, s.share, s.enter),
		),
	)
}

func emptyHint() string {
	if isDesktop() {
		return "Show your code to a friend, or enter theirs. It introduces you once; after that you talk directly."
	}
	return "Show your code to a friend, or scan theirs. It introduces you once; after that you talk directly."
}
