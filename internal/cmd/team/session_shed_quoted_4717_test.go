package team

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// cli#4717 item 2: shedQuoted cuts on a rune boundary, so a multi-byte id never renders as \x escapes of half a character,
// and the cut is never longer than 80 bytes.
func TestShedQuotedCutsOnARuneBoundary4717(t *testing.T) {
	// 79 ASCII bytes then a 3-byte rune: byte 80 falls inside the rune.
	in := strings.Repeat("a", 79) + "\u20ac" + "tail"
	got := shedQuoted(in)
	want := `"` + strings.Repeat("a", 79) + `..."`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// An id that is all multi-byte runes: the kept part is whole runes and at most 80 bytes.
	got = shedQuoted(strings.Repeat("\u20ac", 40))
	kept := strings.TrimSuffix(strings.Trim(got, `"`), "...")
	if len(kept) > 80 || !utf8.ValidString(kept) || strings.Contains(got, `\x`) {
		t.Errorf("kept %d bytes, valid=%v: %q", len(kept), utf8.ValidString(kept), got)
	}
	if shedQuoted(strings.Repeat("a", 80)) != `"`+strings.Repeat("a", 80)+`"` {
		t.Error("an id of exactly 80 bytes is not cut")
	}
}
