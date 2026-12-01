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
	return giode.Box(st,
		messageText(m.Text, giode.Styles{FontSize: fsBody + 1, LineHeight: 22, Color: st.Color}),
		metaLine(m, m.Outgoing),
	)
}
