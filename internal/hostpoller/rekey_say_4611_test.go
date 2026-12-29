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
