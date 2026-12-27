package cmdutil

import (
	"strings"
	"testing"
)

func intp(n int) *int { return &n }

// Every reason the server names has its own clause: an unmapped code must not
// pass as one, and none may print as "not moved:" with nothing after it.
func TestReadMarkLineHasAClausePerReason(t *testing.T) {
	reasons := []string{"ALL_TICKER", "ALREADY_CURRENT", "BEFORE_WINDOW", "CHANNEL_CHANGED", "CURSORLESS", "DEFERRED", "ENCRYPTED", "FAILED", "FILTERED", "GAP", "NOT_ATTENDING", "NO_LIMIT", "OFFSET"}
	seen := map[string]string{}
	for _, r := range reasons {
		if _, ok := readMarkWhy[r]; !ok {
			t.Errorf("no clause for %s", r)
		}
		line := (&ReadMark{Reason: r, ReadPosition: intp(3), DeliveredThrough: intp(3)}).Line()
		if !strings.HasPrefix(line, "read mark: not moved: ") {
			t.Errorf("%s: %q", r, line)
		}
		if prev, dup := seen[line]; dup {
			t.Errorf("%s reads the same as %s", r, prev)
		}
		seen[line] = r
	}
}

func TestReadMarkLineShapes(t *testing.T) {
	for _, tc := range []struct {
		m    *ReadMark
		want string
	}{
		{nil, ""},
		{&ReadMark{Moved: true, Reason: "ADVANCED", ReadPosition: intp(0), DeliveredThrough: intp(9)}, "read mark: moved (read position #0, delivered through #9)"},
		{&ReadMark{Reason: "NOT_APPLICABLE"}, "read mark: not applicable (no live worker session of your own drove this read)"},
		{&ReadMark{Reason: "FAILED"}, "read mark: not moved: recording the mark failed, so whether it moved is not known (read position unknown, delivered through unknown)"},
		// A reason this build does not know still reads as a reason.
		{&ReadMark{Reason: "SOMETHING_NEW", ReadPosition: intp(1)}, "read mark: not moved: something new (read position #1, delivered through unknown)"},
	} {
		if got := tc.m.Line(); got != tc.want {
			t.Errorf("got  %q\nwant %q", got, tc.want)
		}
	}
}
