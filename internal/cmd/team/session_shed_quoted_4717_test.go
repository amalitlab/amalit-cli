package team

import (
	"strconv"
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

// cli#4725: the cut keeps the most whole runes that fit in 80 bytes and never splits one, for a 4-byte rune at the cut and for
// input that is not valid UTF-8.
func TestShedQuotedKeepsWholeRunesAtTheCut4725(t *testing.T) {
	emoji := "\U0001F600" // 4 bytes
	for name, c := range map[string]struct{ in, kept string }{
		"4-byte rune ends exactly at byte 80":  {strings.Repeat("a", 76) + emoji + "tail", strings.Repeat("a", 76) + emoji},
		"4-byte rune straddles byte 80 (1 in)": {strings.Repeat("a", 79) + emoji + "tail", strings.Repeat("a", 79)},
		"4-byte rune straddles byte 80 (2 in)": {strings.Repeat("a", 78) + emoji + "tail", strings.Repeat("a", 78)},
		"4-byte rune straddles byte 80 (3 in)": {strings.Repeat("a", 77) + emoji + "tail", strings.Repeat("a", 77)},
		"invalid UTF-8: stray lead bytes":      {strings.Repeat("\xff", 100), strings.Repeat("\xff", 80)},
		"invalid UTF-8: only continuation":     {strings.Repeat("\x80", 100), ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, want := shedQuoted(c.in), strconv.Quote(c.kept+"...")
			if got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		})
	}
}
