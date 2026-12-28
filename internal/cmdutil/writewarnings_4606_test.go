package cmdutil

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
)

func str4606(s string) *string { return &s }

func TestWarningDTOsBlankLinkIsNoLinkAndNeverNil4606(t *testing.T) {
	if got := WarningDTOs(nil); got == nil || len(got) != 0 {
		t.Fatalf("no warnings is an empty, non-nil slice: %#v", got)
	}
	got := WarningDTOs([]api.ResponseWarning{
		{Code: "a", Text: "t", EdgeURN: str4606("")},
		{Code: "b", Text: "t", EdgeURN: str4606(" \t\n")},
		{Code: "c", Text: "t"},
		{Code: "d", Text: "t", EdgeURN: str4606("hrn:edge:x")},
	})
	if len(got) != 4 {
		t.Fatalf("%+v", got)
	}
	for _, d := range got[:3] {
		if d.EdgeURN != nil {
			t.Errorf("%s: a blank or missing edgeUrn is no link, got %q", d.Code, *d.EdgeURN)
		}
	}
	if got[3].EdgeURN == nil || *got[3].EdgeURN != "hrn:edge:x" {
		t.Errorf("a real link is kept as sent: %+v", got[3])
	}
}

func TestWarningDTOsDeduplicates4606(t *testing.T) {
	w := api.ResponseWarning{Code: "a", Text: "t", EdgeURN: str4606("hrn:edge:x")}
	if got := WarningDTOs([]api.ResponseWarning{w, w, w}); len(got) != 1 {
		t.Errorf("one distinct warning, once: %+v", got)
	}
	// A blank link and no link are the same warning; a different text, code or link is another.
	got := WarningDTOs([]api.ResponseWarning{
		{Code: "a", Text: "t"}, {Code: "a", Text: "t", EdgeURN: str4606(" ")},
		{Code: "a", Text: "u"}, {Code: "b", Text: "t"}, {Code: "a", Text: "t", EdgeURN: str4606("hrn:edge:y")},
		// Fields that would collide if joined without a separator stay distinct.
		{Code: "ab", Text: "c"}, {Code: "a", Text: "bc"},
	})
	if len(got) != 6 {
		t.Errorf("%d warnings: %+v", len(got), got)
	}
}

func TestReverseLinkWarningsPicksByCodeAndIsNilWhenEmpty4606(t *testing.T) {
	if ReverseLinkWarnings(nil) != nil || ReverseLinkWarnings([]api.ResponseWarning{{Code: "other", Text: "t"}}) != nil {
		t.Error("no reverse-link warning is nil, so an omitempty key is left out")
	}
	got := ReverseLinkWarnings([]api.ResponseWarning{{Code: "other", Text: "x"}, {Code: ReverseLinkCode, Text: "r"}, {Code: ReverseLinkCode, Text: "r"}})
	if len(got) != 1 || got[0].Code != ReverseLinkCode {
		t.Errorf("%+v", got)
	}
}

func TestWarningLine4606(t *testing.T) {
	link := "hrn:edge:x"
	for _, c := range []struct {
		name string
		w    WarningDTO
		want string
	}{
		{"no link", WarningDTO{Code: "c", Text: "t"}, "warning: [c] t"},
		{"link", WarningDTO{Code: "c", Text: "t", EdgeURN: &link}, "warning: [c] t (existing link: hrn:edge:x)"},
		{"controls", WarningDTO{Code: "c\x1b[1m", Text: "a\nb\x07"}, ""},
	} {
		got := WarningLine(c.w)
		if c.want != "" && got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if strings.ContainsAny(got, "\x1b\x07\n") {
			t.Errorf("%s: a control character or a newline survived: %q", c.name, got)
		}
	}
}
