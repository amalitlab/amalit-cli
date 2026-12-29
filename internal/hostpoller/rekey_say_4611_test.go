//go:build !windows

package hostpoller

import (
	"strings"
	"testing"
)

// cli#4611 item 2: the 'left as written' line follows the server's ref. A renamed Worker the server resolved through
// its ref is not unmatched (the old text IS its reference), and a configured reference the ref does not name is, even
// when it equals the Worker's current name. Red against the name match: the first case would print the line, the second
// would not.
func TestRekeySayUnmatchedFollowsTheServersRef4611(t *testing.T) {
	const id = "01a13b5bc067750b884761f25cf41611"
	renamed := RegisteredHostWorker{WorkerID: id, Name: "New Name", Ref: "Old Name"}
	say := func(sent ...string) []string {
		fx := rekeyFixture(t, reloadBase, nil)
		var rs []RegisteredWorker
		for _, s := range sent {
			rs = append(rs, RegisteredWorker{Worker: s})
		}
		fx.p.rekeySayUnmatched(rs, RegisteredHost{Workers: []RegisteredHostWorker{renamed}})
		var out []string
		for _, e := range fx.kinds("worker-rekey-unmatched") {
			out = append(out, e.Detail)
		}
		return out
	}
	if got := say("Old Name"); len(got) != 0 {
		t.Errorf("the reference the server resolved through is matched, nothing is said: %v", got)
	}
	got := say("New Name")
	if len(got) != 1 || !strings.Contains(got[0], "New Name") {
		t.Errorf("a reference the ref does not name is said once, even when it equals the current name: %v", got)
	}
}

// sayUnmatched4622 runs rekeySayUnmatched over the sent references and answer, and returns the details of the
// worker-rekey-unmatched lines it wrote, in order.
func sayUnmatched4622(t *testing.T, sent []string, ans RegisteredHost) []string {
	t.Helper()
	fx := rekeyFixture(t, reloadBase, nil)
	var rs []RegisteredWorker
	for _, s := range sent {
		rs = append(rs, RegisteredWorker{Worker: s})
	}
	fx.p.rekeySayUnmatched(rs, ans)
	var out []string
	for _, e := range fx.kinds("worker-rekey-unmatched") {
		out = append(out, e.Detail)
	}
	return out
}

// cli#4622 item 2: matched and unmatched entries in one call. Every unmatched entry is said, and the matched ones
// between and after them are not. Red against stopping at the first unmatched entry (return after the first
// rekeySayKind): "ghost2" would never be said.
func TestRekeySayUnmatchedMixedEntries4622(t *testing.T) {
	ans := RegisteredHost{Workers: []RegisteredHostWorker{
		{WorkerID: "01a13b5bc067750b884761f25cf41611", Name: "New Name", Ref: "Old Name"},
		{WorkerID: "w2", Name: "Iris"}, // no ref: matched by name
	}}
	got := sayUnmatched4622(t, []string{"ghost1", "Old Name", "ghost2", "Iris"}, ans)
	if len(got) != 2 || !strings.Contains(got[0], "ghost1") || !strings.Contains(got[1], "ghost2") {
		t.Errorf("exactly the two unmatched entries are said, in order: %v", got)
	}
}

// cli#4622 item 2: the server's ref is compared exactly, so a configured entry that differs from it only in case is
// unmatched and said once. Red against a case-insensitive compare of the ref (strings.EqualFold in answersTo): nothing
// would be said.
func TestRekeySayUnmatchedCaseVariantOfTheServersRef4622(t *testing.T) {
	ans := RegisteredHost{Workers: []RegisteredHostWorker{{WorkerID: "w1", Name: "New Name", Ref: "Old Name"}}}
	got := sayUnmatched4622(t, []string{"old name"}, ans)
	if len(got) != 1 || !strings.Contains(got[0], "old name") {
		t.Errorf("an entry differing from the ref only in case is said once: %v", got)
	}
}

// cli#4622 item 2: an answer with an empty Ref falls back to the name (case-insensitively), the id and the URN, so those
// entries are matched and nothing is said, while an entry matching none is. Red against dropping the empty-Ref
// fallback (answersTo returning false when Ref is empty) and against a case-sensitive name compare: "IRIS" and the
// others would be said.
func TestRekeySayUnmatchedEmptyRefFallsBackToTheName4622(t *testing.T) {
	ans := RegisteredHost{Workers: []RegisteredHostWorker{
		{WorkerID: "w1", Name: "Iris"},
		{WorkerID: "w9", Name: "Zed"},
		{WorkerID: "w5", Name: "Kit", URN: "hrn:worker:acme.com:team:kit"},
	}}
	got := sayUnmatched4622(t, []string{"IRIS", "w9", "hrn:worker:acme.com:team:kit", "nobody"}, ans)
	if len(got) != 1 || !strings.Contains(got[0], "nobody") {
		t.Errorf("only the entry no fallback matches is said: %v", got)
	}
}
