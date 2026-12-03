package ui

import (
	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/store"
)

// textBubble shows a text message with its time tucked under the text.
func textBubble(m store.Message, corners giode.Corners) giode.Element {
	st := bubbleStyle(m.Outgoing, corners)
	st.Padding = giode.Inset{Top: 8, Bottom: 6, Left: 13, Right: 13}
	st.FlexDirection = giode.FlexDirectionColumn
	st.Gap = 2
	if m.Deleted {
		note := "This message was deleted"
		if m.Outgoing {
			note = "You deleted this message"
		}
		color := mutedOn(m.Outgoing)
		return giode.Box(st,
			giode.Row(giode.Styles{Gap: 6, Align: giode.AlignCenter},
				icon("trash-2", 14, color),
				giode.Text(note, giode.Styles{FontSize: fsBody, FontStyle: giode.FontStyleItalic, Color: color})),
			metaLine(m, m.Outgoing),
		)
	}
	ts := giode.Styles{FontSize: fsBody + 1, LineHeight: 22, Color: st.Color}
	if hasEmoji(m.Text) {
		// Color emoji stand taller than letters: room so they aren't cut.
		ts.LineHeight = 25
	}
	return giode.Box(st,
		messageText(m.Text, ts),
		metaLine(m, m.Outgoing),
	)
}

// emojiOnly counts the emoji in text made of nothing else (spaces
// aside), 0 when there's anything else.
func emojiOnly(s string) int {
	rs := []rune(s)
	n := 0
	for i := 0; i < len(rs); {
		if rs[i] == ' ' || rs[i] == '\n' {
			i++
			continue
		}
		l := emojiLen(rs[i:])
		if l == 0 {
			return 0
		}
		n++
		i += l
	}
	return n
}

func hasEmoji(s string) bool {
	rs := []rune(s)
	for i := range rs {
		if emojiLen(rs[i:]) > 0 {
			return true
		}
	}
	return false
}
