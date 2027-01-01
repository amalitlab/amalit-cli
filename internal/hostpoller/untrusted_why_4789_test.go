package hostpoller

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// leaks4795 is everything a reason that leaves the host must not carry of a refused binding (cli#4795 item 6): the full path, the
// errno, the absolute worktree directory, a fragment of the path (the binding's file name, the git dir, the user's home) and the
// words the operator's text opens with.
func leaks4795(path, errno, dir string) []string {
	return []string{path, errno, dir, "hadron-team-session.json", ".git", "/home", "is a symbolic link or cannot be opened", "could not be opened"}
}

// cli#4789: the end and stop reasons are reported to the server, so a refused binding is named there by its fixed code, never by
// the path or the errno text NotTrusted carries for the operator's terminal.
func TestEndBindingReasonNamesTheCodeNotThePathOrErrno4789(t *testing.T) {
	const dir, errno = "/home/worker/work/tree", "permission denied"
	const path = dir + "/.git/hadron-team-session.json"
	b := delivery.Binding{Unusable: true, NotTrusted: path + " is a symbolic link or cannot be opened: " + errno, Code: "open_failed"}
	p := &Poller{}
	p.bound = func(string) delivery.Binding { return b }
	ok, why := p.endBinding(dir, "w", "s")
	if ok {
		t.Fatal("an unusable binding is not an association")
	}
	for _, leak := range leaks4795(path, errno, dir) {
		if strings.Contains(why, leak) {
			t.Errorf("the reason %q must not carry %q", why, leak)
		}
	}
	// Equality, not Contains: the reason is the fixed sentence and untrustedWhy's answer, which is ": open_failed".
	if want := "the worktree's session binding cannot be read or is not trusted" + untrustedWhy(b); why != want || !strings.HasSuffix(why, ": open_failed") {
		t.Errorf("the reason is %q, want exactly %q", why, want)
	}
}

func TestUntrustedWhyIsTheCodeOnlyAndEmptyWhenTrusted4789(t *testing.T) {
	if got := untrustedWhy(delivery.Binding{}); got != "" {
		t.Errorf("a trusted binding: %q", got)
	}
	if got := untrustedWhy(delivery.Binding{Unusable: true, NotTrusted: "/p x", Code: "loose_mode"}); got != ": loose_mode" {
		t.Errorf("got %q", got)
	}
	// A refusal with no code still says it was not trusted and leaks nothing.
	if got := untrustedWhy(delivery.Binding{Unusable: true, NotTrusted: "/secret/path"}); strings.Contains(got, "/secret") {
		t.Errorf("no code must not fall back to the path: %q", got)
	}
}

// cli#4789 (LOCAL P2): the stop path builds its reason with untrustedWhy too, and that reason is reported to the server, so it
// is pinned on its own: the code is there, the path and the errno are not.
func TestStopReasonNamesTheCodeNotThePathOrErrno4789(t *testing.T) {
	const errno = "permission denied"
	p, srv, host := testPoller(t)
	withStop(p, StopOnEndAlways)
	dir := p.startCfg.WorktreePath("repo/iris")
	path := dir + "/.git/hadron-team-session.json"
	b := delivery.Binding{Unusable: true, NotTrusted: path + " is a symbolic link or cannot be opened: " + errno, Code: "open_failed"}
	p.bound = func(string) delivery.Binding { return b }
	srv.batches = [][]Operation{{stopOp(IssuedByUser)}}
	step(t, p)
	if len(host.stopped) != 0 {
		t.Fatal("an unusable binding touches nothing")
	}
	r := only(t, srv)
	// Equality against the fixed sentence ops.go builds (the tree's name, not its directory, and untrustedWhy's answer). The reason
	// also opens with the census's own sentence; cli#4801 makes that path-free too (TestReportedCensusReasonIsPathFree4801), but
	// this test reads only the binding's part.
	want := "worktree repo/iris has a session binding that cannot be read or is not trusted" + untrustedWhy(b) + ", so its processes were not touched"
	i := strings.Index(r.reason, "worktree repo/iris has a session binding")
	if i < 0 || r.reason[i:] != want {
		t.Fatalf("the binding's part of the reported stop reason is %q, want exactly %q", r.reason[max(i, 0):], want)
	}
	// The literal suffix, as the end-path test asserts it, so a change to untrustedWhy cannot move both sides (cli#4801 item 4).
	if !strings.HasSuffix(r.reason, "is not trusted: open_failed, so its processes were not touched") {
		t.Errorf("the reported stop reason %q must end in the literal %q", r.reason, ": open_failed, so its processes were not touched")
	}
	for _, leak := range leaks4795(path, errno, dir) {
		if strings.Contains(r.reason[i:], leak) {
			t.Errorf("the binding's part of the stop reason %q must not carry %q", r.reason[i:], leak)
		}
	}
}
