package cmdutil

import (
	"strings"
	"testing"
)

func intp(n int) *int { return &n }

// Every reason the server names has its own clause: an unmapped code must not
// pass as one, and none may print as "not moved:" with nothing after it.
func TestReadMarkLineHasAClausePerReason(t *testing.T) {
	reasons := []string{"ALL_TICKER", "ALREADY_CURRENT", "BEFORE_WINDOW", "CHANNEL_CHANGED", "CURSORLESS", "ENCRYPTED", "FILTERED", "GAP", "NOT_ATTENDING", "NO_LIMIT", "OFFSET"}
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
		{&ReadMark{Reason: "NOT_APPLICABLE"}, "read mark: not applicable, because this read was not made from a live worker session of yours"},
		{&ReadMark{Reason: "FAILED"}, "read mark: not confirmed: recording it failed, so it may or may not have moved (read position unknown, delivered through unknown)"},
		{&ReadMark{Reason: "DEFERRED", ReadPosition: intp(5), DeliveredThrough: intp(9)}, "read mark: moves after this read is delivered (read position #5, delivered through #9)"},
		// A reason this build does not know still reads as a reason.
		{&ReadMark{Reason: "SOMETHING_NEW", ReadPosition: intp(1)}, "read mark: not moved: reason SOMETHING_NEW (read position #1, delivered through unknown)"},
	} {
		if got := tc.m.Line(); got != tc.want {
			t.Errorf("got  %q\nwant %q", got, tc.want)
		}
	}
}

func TestReadMarkLineEmptyReasonStillReadsAsOne(t *testing.T) {
	if got := (&ReadMark{}).Line(); !strings.Contains(got, "not moved: no reason given") {
		t.Errorf("%q", got)
	}
}

func TestReadMarkLineCountedSaysWhyADeferredReadIsNotMarked(t *testing.T) {
	m := &ReadMark{Reason: "DEFERRED", ReadPosition: intp(5), DeliveredThrough: intp(9)}
	want := "read mark: not moved: --before reads backward, so this read is not counted as read and nothing marks it (read position #5, delivered through #9)"
	if got := m.LineCounted("--before reads backward"); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	// Only DEFERRED is reinterpreted: any other reason keeps the server's.
	g := &ReadMark{Reason: "GAP", ReadPosition: intp(5), DeliveredThrough: intp(9)}
	if g.LineCounted("x") != g.Line() {
		t.Errorf("a non-DEFERRED reason must not change: %q", g.LineCounted("x"))
	}
}
