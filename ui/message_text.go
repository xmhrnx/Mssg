package ui

import (
	"regexp"
	"strings"

	"github.com/xmhrnx/giode"
)

// emojiFamily is the bundled color emoji font.
const emojiFamily = "Noto Color Emoji"

var urlPattern = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"]+[^\s<>".,;:!?)\]}'"]`)

// messageText lays out a message's text: emoji sequences in the emoji
// font (so keycaps and sequences with symbol characters stay whole) and
// web links that open in the browser.
func messageText(s string, st giode.Styles) giode.Element {
	var spans []giode.RichTextSpan
	last := 0
	for _, loc := range urlPattern.FindAllStringIndex(s, -1) {
		spans = appendEmojiSpans(spans, s[last:loc[0]])
		link := s[loc[0]:loc[1]]
		target := link
		if !strings.Contains(strings.ToLower(link), "://") {
			target = "https://" + link
		}
		spans = append(spans, giode.Link(link, target, giode.Styles{Color: st.Color, TextDecoration: giode.TextDecorationUnderline}))
		last = loc[1]
	}
	spans = appendEmojiSpans(spans, s[last:])
	return giode.RichText(st, spans...)
}

// appendEmojiSpans splits text into plain runs and emoji runs.
func appendEmojiSpans(spans []giode.RichTextSpan, s string) []giode.RichTextSpan {
	if s == "" {
		return spans
	}
	emoji := giode.Styles{FontFamily: emojiFamily}
	runes := []rune(s)
	start, inEmoji := 0, false
	flush := func(end int) {
		if end <= start {
			return
		}
		if inEmoji {
			spans = append(spans, giode.Span(string(runes[start:end]), emoji))
		} else {
			spans = append(spans, giode.Span(string(runes[start:end])))
		}
		start = end
	}
	for i := 0; i < len(runes); {
		n := emojiLen(runes[i:])
		if n > 0 {
			if !inEmoji {
				flush(i)
				inEmoji = true
			}
			i += n
			continue
		}
		if inEmoji {
			flush(i)
			inEmoji = false
		}
		i++
	}
	flush(len(runes))
	return spans
}

// emojiLen is the length in runes of the emoji sequence at the start of
// rs, or 0 if none starts there.
func emojiLen(rs []rune) int {
	if len(rs) == 0 {
		return 0
	}
	r := rs[0]
	i := 0
	switch {
	case isKeycapBase(r):
		// #, * and digits are emoji only as keycaps: base, VS16, U+20E3.
		j := 1
		if j < len(rs) && rs[j] == 0xFE0F {
			j++
		}
		if j < len(rs) && rs[j] == 0x20E3 {
			return j + 1
		}
		return 0
	case isRegional(r):
		if len(rs) > 1 && isRegional(rs[1]) {
			return 2 // a flag
		}
		return 1
	case isPictographic(r):
		i = 1
	default:
		return 0
	}
	for i < len(rs) {
		c := rs[i]
		switch {
		case c == 0xFE0F || c == 0xFE0E || c == 0x20E3 || (c >= 0x1F3FB && c <= 0x1F3FF) || (c >= 0xE0020 && c <= 0xE007F):
			i++
		case c == 0x200D && i+1 < len(rs) && (isPictographic(rs[i+1]) || isRegional(rs[i+1])):
			i += 2
		default:
			return i
		}
	}
	return i
}

func isKeycapBase(r rune) bool { return r == '#' || r == '*' || (r >= '0' && r <= '9') }

func isRegional(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// isPictographic approximates Unicode's Extended_Pictographic property.
func isPictographic(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, r >= 0x2300 && r <= 0x23FF,
		r >= 0x2B00 && r <= 0x2BFF, r >= 0x2190 && r <= 0x21FF, r >= 0x25A0 && r <= 0x25FF,
		r >= 0x2934 && r <= 0x2935, r >= 0x3030 && r <= 0x303D, r == 0x3297, r == 0x3299,
		r == 0x00A9, r == 0x00AE, r == 0x203C, r == 0x2049, r == 0x2122, r == 0x2139, r == 0x24C2:
		return true
	}
	return false
}
