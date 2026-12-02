package ui

import (
	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/store"
)

// chatListActions is the menu a long press (or right click) on a chat in
// the list opens: rename, mute, clear the chat, delete the contact.
type chatListActions struct {
	a       *App
	open    bool
	peer    string
	sheet   *giode.SheetElement
	confirm *confirmDialog
	rename  *renameDialog

	renameRow, muteRow, clearRow, deleteRow *giode.PressableElement
}

func newChatListActions(a *App) *chatListActions {
	s := &chatListActions{a: a, confirm: newConfirmDialog(), rename: newRenameDialog(a)}
	s.renameRow = actionRow("user", "Rename", "theme.text", func() { s.rename.show(s.peer) }, &s.open)
	s.muteRow = actionRow("volume-x", "Mute notifications", "theme.text", func() { s.toggleMute() }, &s.open)
	s.clearRow = actionRow("message-circle", "Clear chat", "theme.danger", func() { s.askClear(s.peer) }, &s.open)
	s.deleteRow = actionRow("trash-2", "Delete contact", "theme.danger", func() { s.askDelete(s.peer) }, &s.open)
	s.sheet = giode.Sheet(&s.open, s.body).Adaptive(true)
	return s
}

func (s *chatListActions) show(peer string) {
	s.peer = peer
	s.open = true
	giode.Haptic(giode.HapticLight)
}

func (s *chatListActions) contact() store.Contact {
	c, _ := s.a.contactByID(s.peer)
	return c
}

func (s *chatListActions) body() giode.Element {
	c := s.contact()
	mute := "Mute notifications"
	if c.Muted {
		mute = "Unmute notifications"
	}
	s.muteRow.Content(func(st giode.PressState) giode.Element {
		return actionRowView("volume-x", mute, "theme.text", st)
	})
	return giode.Stack(giode.Styles{Width: -1, Gap: 2, Padding: giode.Inset{Bottom: 16}},
		giode.Row(giode.Styles{Gap: 12, Align: giode.AlignCenter, Padding: giode.Inset{Left: 12, Bottom: 10}},
			s.a.avatarView(c.Name, c.Avatar, 40, s.a.online[c.PeerID]),
			text(c.Name, fsBody+1, "theme.text", giode.FontWeightSemiBold)),
		s.renameRow, s.muteRow, s.clearRow, s.deleteRow)
}

func (s *chatListActions) toggleMute() {
	peer, muted := s.peer, !s.contact().Muted
	go func() {
		_, err := s.a.svc.Store().UpdateContact(peer, func(c *store.Contact) { c.Muted = muted })
		s.a.g.Post(func() {
			s.a.toastError(err)
			s.a.reloadContacts()
		})
	}()
}

func (s *chatListActions) askClear(peer string) {
	c, _ := s.a.contactByID(peer)
	s.confirm.ask("Clear the chat with "+c.Name+"?",
		"Every message and file in it is deleted from this device. Their copy stays.", "Clear", func() {
			go func() {
				err := s.a.svc.ClearConversation(peer)
				s.a.g.Post(func() { s.a.toastError(err) })
			}()
		})
}

func (s *chatListActions) askDelete(peer string) {
	c, _ := s.a.contactByID(peer)
	s.confirm.ask("Delete "+c.Name+"?",
		"The contact, the chat and its files are deleted from this device. To talk again you'll need to add each other again.", "Delete", func() {
			go func() {
				err := s.a.svc.DeleteContact(peer)
				s.a.g.Post(func() {
					if err != nil {
						s.a.toastError(err)
						return
					}
					if r := s.a.top(); r.peer == peer {
						s.a.home()
					}
				})
			}()
		})
}

func (s *chatListActions) view() giode.Element {
	return giode.Box(giode.Styles{}, s.sheet, s.confirm.view(), s.rename.view())
}
