//go:build !windows

package team

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/filterreport"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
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
	rows := withNamedWorkerRow([]filterreport.Row{untrusted}, "Joost", true)
	if len(rows) != 2 || rows[1].Worker != "Joost" || rows[1].Note != filterreport.NoteNoTerminal {
		t.Fatalf("the named worker's no_terminal row is added beside the refused row: %+v", rows)
	}
	own := []filterreport.Row{{Worker: "Joost", Classification: "OK"}, untrusted}
	if got := withNamedWorkerRow(own, "Joost", true); len(got) != 2 {
		t.Errorf("a worker with its own row gets no extra one: %+v", got)
	}
	if got := withNamedWorkerRow(nil, "Joost", false); len(got) != 1 || got[0].Note != filterreport.NoteNoTerminal {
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

// cli#4785: the named worker's no_terminal row says, as a flag and nothing else, that a terminal with an untrusted binding was seen;
// nothing else changes: an ordinary row's JSON is byte-identical, and the flag carries no path, handle or content.
func TestNamedWorkerRowFlagsASeenUntrustedTerminalAndNothingElse4785(t *testing.T) {
	untrusted := filterreport.Row{Worktree: "/secret/wt", Terminal: "term-secret", Classification: "UNREADABLE", Note: filterreport.NoteBindingNotTrusted}
	seen := withNamedWorkerRow([]filterreport.Row{untrusted}, "Joost", true)
	if len(seen) != 2 || !seen[1].UntrustedSeen || seen[1].Worktree != "" || seen[1].Terminal != "" {
		t.Fatalf("the named worker's row carries the flag and no path or handle: %+v", seen)
	}
	if seen[0].UntrustedSeen {
		t.Errorf("the unattributed row is unchanged: %+v", seen[0])
	}
	if none := withNamedWorkerRow(nil, "Joost", false); len(none) != 1 || none[0].UntrustedSeen {
		t.Errorf("a worker with no refused terminal has no flag: %+v", none)
	}
	if own := withNamedWorkerRow([]filterreport.Row{{Worker: "Joost", Classification: "OK"}, untrusted}, "Joost", true); own[0].UntrustedSeen || len(own) != 2 {
		t.Errorf("a worker with its own row is unchanged: %+v", own)
	}
	marshal := func(r filterreport.Row) string {
		b, err := json.Marshal(filteredDTO(r))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const ordinary = `{"worker":"Joost","worktree":"/w","terminal":"t1","classification":"OK","agent_tree":"tree","note":""}`
	if got := marshal(filterreport.Row{Worker: "Joost", Worktree: "/w", Terminal: "t1", Classification: "OK", AgentTree: "tree"}); got != ordinary {
		t.Errorf("an ordinary row's JSON is byte-identical:\n got %s\nwant %s", got, ordinary)
	}
	if got := marshal(seen[1]); !strings.Contains(got, `"untrusted_binding_seen":true`) || strings.Contains(got, "secret") {
		t.Errorf("the flag, and no path or handle: %s", got)
	}
}

// The flag is what the scan reported, not inferred from the rows: rows that look like a refused terminal set nothing by themselves,
// and the scan's fact is on the named worker's added row only.
func TestUntrustedSeenIsTheScansFactNotTheRowsAppearance4793(t *testing.T) {
	lookalike := []filterreport.Row{{Classification: "UNREADABLE", Note: filterreport.NoteBindingNotTrusted}}
	if got := withNamedWorkerRow(lookalike, "Joost", false); got[len(got)-1].UntrustedSeen {
		t.Errorf("a row that looks like a refused terminal does not set the flag when the scan did not report one: %+v", got)
	}
	if got := withNamedWorkerRow(nil, "Joost", true); len(got) != 1 || !got[0].UntrustedSeen {
		t.Errorf("the scan's fact reaches the named worker's added row: %+v", got)
	}
	if n := filteredNoteText(filterreport.Row{Note: "no_terminal", UntrustedSeen: true}); !strings.Contains(n, "no_terminal") || !strings.Contains(n, "not necessarily this worker's") {
		t.Errorf("the text note on a flagged row: %q", n)
	}
	if n := filteredNoteText(filterreport.Row{Note: "no_terminal"}); n != "no_terminal" {
		t.Errorf("an ordinary row's note is unchanged: %q", n)
	}
}

// The DTO literal is keyed, so a positional mix-up of same-typed fields cannot compile into the wrong key: every field lands under its own
// key. (encoding/json emits the struct's field order, and the expected string pins it; the test guards the literal, not the order.)
func TestFilteredDTOFieldsLandUnderTheirOwnKeys4793(t *testing.T) {
	b, err := json.Marshal(filteredDTO(filterreport.Row{Worker: "W", Worktree: "WT", Terminal: "T", Classification: "C", AgentTree: "A", Note: "N", UntrustedSeen: true}))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"worker":"W","worktree":"WT","terminal":"T","classification":"C","agent_tree":"A","note":"N","untrusted_binding_seen":true}`
	if string(b) != want {
		t.Errorf("each field under its own key:\n got %s\nwant %s", b, want)
	}
}

// End to end through the command: a planted terminal yields the flag on the named worker's row in the JSON, and the text view says
// so; a scan with no refused terminal has neither.
func TestFindFilteredCommandFlagsTheNamedWorkerRow4785(t *testing.T) {
	t.Setenv("AMALIT_TOKEN", "fake4785")
	planted := t.TempDir()
	cache := filepath.Join(planted, ".hadron-team")
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(cache, "hadron-team-session.json")
	if err := os.WriteFile(p, []byte(`{"workerId":"other","appId":"a","server":"https://x"}`), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o666); err != nil { // #nosec G302 -- a fixture: a binding writable by others is what the test plants
		t.Fatal(err)
	}
	run := func(t *testing.T, worktree string, jsonOut bool) string {
		t.Helper()
		listing, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"terminals": []map[string]string{{"handle": "t1", "worktreePath": worktree}}}})
		streams, out, _ := output.Test()
		f := cmdutil.NewFactory()
		f.IOStreams, f.JSON, f.ServerFlag, f.AppFlag = streams, jsonOut, "https://x", "test.com:team"
		source := filterSources{procRoot: t.TempDir(), targets: func(context.Context, string, []string) ([]filterreport.Target, error) {
			return []filterreport.Target{{Name: "Joost", ID: "w1"}}, nil
		}, runner: func() (orcaterm.Runner, bool) {
			return func(context.Context, []string) orcaterm.Result { return orcaterm.Result{Stdout: string(listing)} }, true
		}}
		cmd := newCmdWorkerFindFilteredWithSources(f, source)
		cmd.SetArgs([]string{"urn:worker:test.com:team:joost"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(run(t, planted, true)), &rows); err != nil {
		t.Fatal(err)
	}
	flagged := 0
	for _, r := range rows {
		if v, ok := r["untrusted_binding_seen"]; ok {
			flagged++
			if v != true || r["worker"] != "Joost" || r["note"] != "no_terminal" || r["worktree"] != "" || r["terminal"] != "" {
				t.Errorf("the flag is on the named worker's no_terminal row only, with no path or handle: %+v", r)
			}
		}
	}
	if len(rows) != 2 || flagged != 1 {
		t.Errorf("the refused terminal's own row plus the named worker's flagged row: %+v", rows)
	}
	if txt := run(t, planted, false); !strings.Contains(txt, "not necessarily this worker's") {
		t.Errorf("the text view says so: %s", txt)
	}
	var cleanRows []map[string]any
	clean := run(t, t.TempDir(), true)
	if err := json.Unmarshal([]byte(clean), &cleanRows); err != nil {
		t.Fatal(err)
	}
	if len(cleanRows) != 1 || cleanRows[0]["worker"] != "Joost" || cleanRows[0]["note"] != "no_terminal" || cleanRows[0]["classification"] != "UNREADABLE" {
		t.Errorf("no refused terminal: exactly the named worker's no_terminal row: %s", clean)
	}
	if strings.Contains(clean, "untrusted_binding_seen") {
		t.Errorf("no refused terminal, no flag: %s", clean)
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
