//go:build !windows

package team

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/filterreport"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// `team host move` never reads a binding that was found and not believed as no binding or as a free target (cli#4771).
func TestHostMoveRefusesAnUntrustedBindingOnEitherSide4771(t *testing.T) {
	bad := delivery.LaunchBindingIdentity{NotTrusted: "/x/.hadron-team/hadron-team-session.json is owned by another user (uid 1001, read as uid 1000)"}
	for _, side := range []string{"source", "target"} {
		err := untrustedMoveBinding(side, "/x", bad)
		if err == nil || !strings.Contains(err.Error(), side) || !strings.Contains(err.Error(), "uid 1001, read as uid 1000") {
			t.Fatalf("%s: a refusal naming the side and both uids: %v", side, err)
		}
		if exitcode.FromError(err) != exitcode.Conflict {
			t.Errorf("%s: exit code %d, want Conflict", side, exitcode.FromError(err))
		}
	}
	if err := untrustedMoveBinding("source", "/x", delivery.LaunchBindingIdentity{WorkerID: "w", Usable: true}); err != nil {
		t.Errorf("a trusted binding is no refusal: %v", err)
	}
	if err := untrustedMoveBinding("target", "/x", delivery.LaunchBindingIdentity{}); err != nil {
		t.Errorf("no binding is no refusal (a free target): %v", err)
	}
}

// The duplicate-tab sweep, which CLOSES tabs, only takes a worktree whose binding it trusts: a planted file naming the worker is
// how a tab would be closed that should not be.
func TestDuplicateTabSweepSkipsAnUntrustedBinding4771(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	mk := func(token string, plant func(gitDir string)) {
		tree := filepath.Join(root, token)
		if err := os.Mkdir(tree, 0o700); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "-C", tree, "init", "-q").CombinedOutput(); err != nil { // #nosec G204 -- a fixture
			t.Fatalf("git init: %v %s", err, out)
		}
		plant(filepath.Join(tree, ".git"))
	}
	const body = `{"workerId":"w1","sessionId":"s1","appId":"a1","server":"https://x"}`
	write := func(mode os.FileMode) func(string) {
		return func(git string) {
			p := filepath.Join(git, "hadron-team-session.json")
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
				t.Fatal(err)
			}
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	mk("trusted", write(0o600))
	mk("loose", write(0o660))
	mk("fifo", func(git string) {
		if err := syscall.Mkfifo(filepath.Join(git, "hadron-team-session.json"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	mk("linked", func(git string) {
		real := filepath.Join(t.TempDir(), "real")
		_ = os.WriteFile(real, []byte(body), 0o600) // #nosec G306 -- a fixture
		if err := os.Symlink(real, filepath.Join(git, "hadron-team-session.json")); err != nil {
			t.Fatal(err)
		}
	})
	cfg := &hostpoller.Config{WorktreesRoot: root, Workers: map[string]hostpoller.WorkerConfig{
		"w1": {Worktrees: []string{"trusted", "loose", "fifo", "linked"}},
	}}
	done := make(chan []dupeWorktree, 1)
	go func() { done <- worktreesOf(cfg, []dupeWorker{{workerID: "w1", workerName: "w1"}}) }()
	select {
	case got := <-done:
		if len(got) != 1 || filepath.Base(got[0].path) != "trusted" {
			t.Fatalf("only the trusted worktree is swept, got %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the sweep waited on a FIFO binding")
	}
}

// End to end through the real read: an unreadable .git pointer or a non-JSON binding is not a free move target.
func TestHostMoveDoesNotTakeAnUnreadableBindingLocationAsFree4771(t *testing.T) {
	fifo := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(fifo, ".git"), 0o600); err != nil {
		t.Fatal(err)
	}
	junk := t.TempDir()
	if err := os.MkdirAll(filepath.Join(junk, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(junk, ".git", "hadron-team-session.json"), []byte("not json"), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"FIFO pointer": fifo, "non-JSON binding": junk} {
		if err := untrustedMoveBinding("target", dir, delivery.WorktreeBindingIdentity(dir)); err == nil {
			t.Errorf("%s: a target whose binding cannot be read must not be free", name)
		}
	}
}

// A worker-less row (a terminal whose binding was refused) never stands in for the named worker's own answer.
func TestNamedWorkerStillGetsItsRowBesideAnUntrustedOne4771(t *testing.T) {
	untrusted := filterreport.Row{Worktree: "/w", Terminal: "t1", Classification: "UNREADABLE", Note: "binding_not_trusted"}
	rows := withNamedWorkerRow([]filterreport.Row{untrusted}, "Joost")
	if len(rows) != 2 || rows[1].Worker != "Joost" || rows[1].Note != "no_terminal" {
		t.Fatalf("the named worker's no_terminal row is added beside the refused row: %+v", rows)
	}
	own := []filterreport.Row{{Worker: "Joost", Classification: "OK"}, untrusted}
	if got := withNamedWorkerRow(own, "Joost"); len(got) != 2 {
		t.Errorf("a worker with its own row gets no extra one: %+v", got)
	}
	if got := withNamedWorkerRow(nil, "Joost"); len(got) != 1 || got[0].Note != "no_terminal" {
		t.Errorf("no rows at all still says no_terminal: %+v", got)
	}
}

// cli#4780: a binding that turns untrusted while the move waits ends the wait at once, naming the reason, with the move's own
// refusal type (Conflict); the bind timeout message is only for a binding that never names the session.
func TestAwaitMoveBindingNamesAnUntrustedBindingMidWait4780(t *testing.T) {
	const worker, session = "w1", "s1"
	dir := t.TempDir()
	cache := filepath.Join(dir, ".hadron-team")
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cache, "hadron-team-session.json")
	write := func(body string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
			t.Fatal(err)
		}
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
	}
	// another session is bound at first; the file turns loose on the 3rd poll.
	write(`{"workerId":"w1","sessionId":"old","appId":"a","server":"https://x"}`, 0o600)
	polls := 0
	read := func(d string) delivery.LaunchBindingIdentity {
		polls++
		if polls == 3 {
			_ = os.Chmod(file, 0o666)
		}
		return delivery.WorktreeBindingIdentity(d)
	}
	done := make(chan error, 1)
	go func() {
		done <- awaitMoveBinding(t.Context(), dir, session, worker, 30*time.Second, 5*time.Millisecond, read)
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not trusted") || !strings.Contains(err.Error(), "can be written by group or others") {
			t.Fatalf("the wait names the reason: %v", err)
		}
		if strings.Contains(err.Error(), "has not resumed session") {
			t.Errorf("not the bind timeout message: %v", err)
		}
		if exitcode.FromError(err) != exitcode.Conflict {
			t.Errorf("exit code %d, want Conflict", exitcode.FromError(err))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end on an untrusted binding (it runs to the bind timeout)")
	}
	// no binding at all still times out with the timeout message; a matching binding returns.
	empty := t.TempDir()
	if err := awaitMoveBinding(t.Context(), empty, session, worker, 40*time.Millisecond, 5*time.Millisecond, delivery.WorktreeBindingIdentity); err == nil || !strings.Contains(err.Error(), "has not resumed session") {
		t.Errorf("no binding: the bind timeout message: %v", err)
	}
	write(`{"workerId":"w1","sessionId":"s1","appId":"a","server":"https://x"}`, 0o600)
	if err := awaitMoveBinding(t.Context(), dir, session, worker, time.Second, 5*time.Millisecond, delivery.WorktreeBindingIdentity); err != nil {
		t.Errorf("a trusted matching binding returns: %v", err)
	}
}

// cli#4780: the host event line of a terminal-claimed hold names the refused worker and the code, and never a path.
func TestDeliveryEventNamesTheClaimCauseNotAPath4780(t *testing.T) {
	e := delivery.Event{Worker: "Joshua", Span: "1-2", Kind: delivery.Held, Reason: delivery.HoldTerminalClaimed, Cause: "Ruin record loose_mode"}
	if ev := deliveryEvent(e); !strings.Contains(ev.Detail, "Ruin record loose_mode") {
		t.Errorf("the cause is in the detail: %q", ev.Detail)
	}
	e.Cause = "Ruin record /home/secret/.hadron-team/terminal.json"
	if ev := deliveryEvent(e); strings.Contains(ev.Detail, "secret") || !strings.Contains(ev.Detail, "withheld") {
		t.Errorf("a cause that is not a worker and a fixed code is withheld, never a path: %q", ev.Detail)
	}
}

// cli#4783: the worker-name class of safeCause is pinned. A cause is printed only as "<name> record <code>", where the name is
// up to 80 of letters, digits, underscore, dot, space and hyphen: a path, a long name, a control character or a quote in the
// name withholds the whole cause (loosening the class to any non-space run would let a path through).
func TestClaimCauseWorkerNameClassIsPinned4783(t *testing.T) {
	detail := func(cause string) string {
		return deliveryEvent(delivery.Event{Worker: "Joshua", Span: "1-2", Kind: delivery.Held, Reason: delivery.HoldTerminalClaimed, Cause: cause}).Detail
	}
	for _, ok := range []string{
		"Ruin record loose_mode", "Iris-2.x record link", "Mary Ann record not_regular", "a record oversize",
		"Ruin record foreign_owner", "Ruin record untrusted", "Ruin record open_failed", strings.Repeat("n", 80) + " record link",
	} {
		if d := detail(ok); !strings.Contains(d, ok) {
			t.Errorf("a shaped cause is printed: %q -> %q", ok, d)
		}
	}
	for _, bad := range []string{
		"/home/secret/ruin record loose_mode",
		"../ruin record link",
		"ruin/x record link",
		strings.Repeat("n", 81) + " record link",
		"Ruin\nX record link",
		"Ruin\tX record link",
		"Ru'in record link",
		"Ruin record link extra",
		"Ruin record /etc/passwd",
		" record link",
	} {
		if d := detail(bad); !strings.Contains(d, "withheld") || strings.Contains(d, "secret") || strings.Contains(d, "passwd") {
			t.Errorf("a cause outside the class is withheld: %q -> %q", bad, d)
		}
	}
}
