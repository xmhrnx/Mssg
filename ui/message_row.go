package ui

import (
	"time"

	"gioui.org/layout"

	"github.com/xmhrnx/giode"
	"github.com/xmhrnx/giode/styles/properties"

	"github.com/xmhrnx/mssg/internal/store"
)

const (
	bubbleRadius = 18
	tailRadius   = 6
	bubbleMax    = 440
	groupWindow  = 3 * time.Minute
	// emojiMaxPx is the largest em, in pixels, the emoji font's 109 px
	// bitmaps draw at whole.
	emojiMaxPx = 104
)

// groupsWith reports whether two messages sit together as one block.
func groupsWith(a store.Message, b *store.Message) bool {
	return b != nil && b.Outgoing == a.Outgoing && b.Kind != store.KindCall && a.Kind != store.KindCall &&
		sameDay(a.Time, b.Time) && absDur(a.Time.Sub(b.Time)) < groupWindow
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// bubbleCorners rounds a bubble, tightening the corners it shares with
// its neighbors on the sender's side.
func bubbleCorners(out, groupedAbove, groupedBelow bool) giode.Corners {
	c := giode.Corners{TopLeft: bubbleRadius, TopRight: bubbleRadius, BottomLeft: bubbleRadius, BottomRight: bubbleRadius}
	if out {
		if groupedAbove {
			c.TopRight = tailRadius
		}
		if groupedBelow {
			c.BottomRight = tailRadius
		}
		return c
	}
	if groupedAbove {
		c.TopLeft = tailRadius
	}
	if groupedBelow {
		c.BottomLeft = tailRadius
	}
	return c
}

// messageRow lays one message out on its side of the conversation.
func (a *App) messageRow(m store.Message, prev, next *store.Message, actions *messageActions) giode.Element {
	if m.Kind == store.KindCall {
		return a.callLogRow(m)
	}
	above, below := groupsWith(m, prev), groupsWith(m, next)
	corners := bubbleCorners(m.Outgoing, above, below)
	content := a.bubble(m, corners)
	p := giode.Keyed("bubbles", m.ID, func() *giode.PressableElement {
		id := m.ID
		return giode.Pressable(nil).
			OnClick(func(giode.ClickEvent) { a.openMessage(id) }).
			OnLongPress(func(giode.ClickEvent) { actions.show(id) }).
			OnSecondaryClick(func(giode.ClickEvent) { actions.show(id) })
	})
	p.Label(preview(m))
	p.Content(func(giode.PressState) giode.Element { return content })
	top := 2
	if !above {
		top = 8
	}
	justify := giode.JustifyStart
	pad := giode.Inset{Top: top, Left: 12, Right: 56}
	if m.Outgoing {
		justify = giode.JustifyEnd
		pad = giode.Inset{Top: top, Left: 56, Right: 12}
	}
	bubbleBox := giode.Element(giode.Box(giode.Styles{MaxWidth: bubbleMax}, p))
	if m.Outgoing && m.Unsent {
		bubbleBox = giode.Stack(giode.Styles{Gap: 4, Align: giode.AlignEnd}, bubbleBox, unsentNote())
	}
	return giode.Row(giode.Styles{Width: -1, Justify: justify, Padding: pad, Wrap: giode.WrapNoWrap}, bubbleBox)
}

// unsentNote sits under a message that reached neither the contact nor
// their mailbox.
func unsentNote() giode.Element {
	return giode.Row(giode.Styles{Gap: 5, Align: giode.AlignCenter, Wrap: giode.WrapNoWrap},
		icon("circle-alert", 14, "theme.danger"),
		text("Not sent yet · retrying · tap to retry now", fsTiny+1, "theme.danger", giode.FontWeightMedium))
}

// bubble picks the body for a message's kind.
func (a *App) bubble(m store.Message, corners giode.Corners) giode.Element {
	if m.Hidden {
		return a.hiddenBubble(m, corners)
	}
	switch m.Kind {
	case store.KindImage, store.KindGIF:
		return a.imageBubble(m, corners)
	case store.KindVideo:
		return a.videoBubble(m, corners)
	case store.KindAudio:
		return a.audioBubble(m, corners)
	case store.KindFile:
		return a.fileBubble(m, corners)
	}
	if n := emojiOnly(m.Text); n > 0 && n <= 3 && !m.Deleted && !m.Hidden {
		return giode.Stack(giode.Styles{Gap: 2, Align: alignFor(m.Outgoing)},
			giode.Box(giode.Styles{Padding: giode.SymmetricInset(2, 6)}, jumboEmoji(m.Text)),
			metaLine(m, false))
	}
	return textBubble(m, corners)
}

// jumboEmoji shows emoji large, but no larger on screen than the emoji
// font's own pictures: the renderer cuts them off past that size.
func jumboEmoji(text string) giode.Element {
	return giode.Raw(func(gtx layout.Context) layout.Dimensions {
		size := float32(44)
		if px := gtx.Metric.PxPerSp; px > 0 {
			size = min(size, emojiMaxPx/px)
		}
		st := giode.Styles{FontSize: properties.FontSize(size), LineHeight: properties.LineHeight(size * 1.4), FontFamily: emojiFamily}
		return giode.Text(text, st).Layout(gtx)
	})
}

func alignFor(out bool) properties.Align {
	if out {
		return giode.AlignEnd
	}
	return giode.AlignStart
}

// bubbleStyle is the shell of a bubble: the gradient for yours.
func bubbleStyle(out bool, corners giode.Corners) giode.Styles {
	st := giode.Styles{BorderRadii: corners, Overflow: giode.OverflowHidden}
	if out {
		st.BackgroundGradient = gradientMine
		st.Color = "#FFFFFF"
	} else {
		st.Background = "theme.bubbleIn"
		st.Color = "theme.text"
		st.BoxShadow = giode.BoxShadow{Y: 1, Blur: 2, Color: "#00000018"}
	}
	return st
}

// metaLine is a bubble's time and, for yours, the delivery ticks.
func metaLine(m store.Message, onColor bool) giode.Element {
	color := "theme.muted"
	if onColor {
		color = "#FFFFFFB8"
	}
	items := []giode.Element{text(m.Time.Format("15:04"), fsTiny, color)}
	if m.Outgoing && m.Unsent {
		items = append(items, icon("circle-alert", 15, "#FFD2DA"))
	} else if m.Outgoing {
		tick := statusTicks(m.Status, 15)
		if onColor && m.Status != store.StatusFailed {
			tickColor := "#FFFFFFB8"
			if m.Status == store.StatusRead {
				tickColor = "#9FF3FF"
			}
			name := "check-check"
			switch m.Status {
			case store.StatusPending:
				name = "clock"
			case store.StatusSent:
				name = "check"
			}
			tick = icon(name, 15, tickColor)
		}
		items = append(items, tick)
	}
	return giode.Row(giode.Styles{Gap: 4, Align: giode.AlignCenter, Justify: giode.JustifyEnd, Wrap: giode.WrapNoWrap}, items...)
}
