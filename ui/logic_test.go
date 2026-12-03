package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/xmhrnx/mssg/internal/store"
)

func TestSafetyNumberIsSymmetric(t *testing.T) {
	a, b := "12D3KooWAlice", "12D3KooWBob"
	if safetyNumber(a, b) != safetyNumber(b, a) {
		t.Fatal("the two sides would see different numbers")
	}
	if safetyNumber(a, b) == safetyNumber(a, "12D3KooWMallory") {
		t.Fatal("different pairs share a number")
	}
	if got := len(strings.Fields(safetyNumber(a, b))); got != 12 {
		t.Fatalf("%d groups", got)
	}
}

func TestIsJumbo(t *testing.T) {
	for s, want := range map[string]bool{
		"😂":     true,
		"😂🔥":    true,
		"👍🏽":    true,
		"👨‍👩‍👧": true,
		"😂😂😂😂":  false,
		"ok 👍":  false,
		"12":    false,
		"":      false,
	} {
		if n := emojiOnly(s); (n > 0 && n <= 3) != want {
			t.Errorf("jumbo(%q) = %v", s, !want)
		}
	}
}

func TestCallSummary(t *testing.T) {
	missed := store.Message{Kind: store.KindCall, Call: &store.CallInfo{Missed: true, Video: true}}
	if got := callSummary(missed); got != "Missed video call" {
		t.Fatal(got)
	}
	out := store.Message{Kind: store.KindCall, Outgoing: true, Call: &store.CallInfo{Seconds: 75}}
	if got := callSummary(out); got != "Outgoing voice call · 1:15" {
		t.Fatal(got)
	}
}

func TestMediaBoxKeepsShape(t *testing.T) {
	w, h := mediaBox(4000, 3000)
	if w != 280 || h != 210 {
		t.Fatalf("landscape %dx%d", w, h)
	}
	w, h = mediaBox(1000, 4000)
	if h != 360 || w < 90 {
		t.Fatalf("portrait %dx%d", w, h)
	}
}

func TestGroupsWith(t *testing.T) {
	now := time.Now()
	a := store.Message{Outgoing: true, Kind: store.KindText, Time: now}
	b := store.Message{Outgoing: true, Kind: store.KindText, Time: now.Add(time.Minute)}
	if !groupsWith(a, &b) {
		t.Fatal("close messages from one side should group")
	}
	b.Outgoing = false
	if groupsWith(a, &b) {
		t.Fatal("messages from different sides grouped")
	}
}

func TestEmojiLen(t *testing.T) {
	for s, want := range map[string]int{
		"#️⃣x":     3,
		"1x":       0,
		"👨‍👩‍👧 hi": 5,
		"🇮🇷!":      2,
		"👍🏽":       2,
		"❤️ ok":    2,
		"🙂‍↔️":     4,
		"a":        0,
	} {
		if got := emojiLen([]rune(s)); got != want {
			t.Errorf("emojiLen(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestURLPattern(t *testing.T) {
	got := urlPattern.FindAllString("see https://example.com/a?b=1. and www.test.org, ok", -1)
	if len(got) != 2 || got[0] != "https://example.com/a?b=1" || got[1] != "www.test.org" {
		t.Fatalf("%q", got)
	}
}

func TestInviteCode(t *testing.T) {
	for in, want := range map[string]string{
		inviteURL("7-guitarist-revenge"): "7-guitarist-revenge",
		"7 Guitarist revenge":            "7-guitarist-revenge",
		"https://example.com":            "",
		"mssg://relay?u=https://x":       "",
	} {
		got, ok := inviteCode(in)
		if ok != (want != "") || got != want && want != "" {
			t.Errorf("inviteCode(%q) = %q %v", in, got, ok)
		}
	}
}

func TestEmojiOnly(t *testing.T) {
	for s, want := range map[string]int{"👍": 1, "👍 ❤️": 2, "👨‍👩‍👧": 1, "123": 0, "hi 👍": 0, "": 0, "1️⃣": 1} {
		if got := emojiOnly(s); got != want {
			t.Errorf("emojiOnly(%q) = %d, want %d", s, got, want)
		}
	}
}
