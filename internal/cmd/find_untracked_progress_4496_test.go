package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4496: find-untracked printed nothing until it ended, so a caller could not
// tell a slow reconcile from a hang from the feed-lock wait. It now prints one
// line per phase, and per page, on stderr, also under --json; stdout and the exit
// codes are unchanged. The lines carry what the CLI knows and nothing else: no
// repository count and no task count, which only the adapter and the server know.

// two pages of two items each, so the page counter and the running item count show.
func twoPageList4496() string {
	return `case "$req" in *'"cursor":"p2"'*) echo '{"items":[` + item1961(itemC1961, "three") + `]}';; *) echo '{"items":[` + item1961(itemA1961, "one") + `,` + item1961(itemB1961, "two") + `],"nextCursor":"p2"}';; esac`
}

func progressLines4496(stderr string) []string {
	var out []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "find-untracked: ") {
			out = append(out, strings.TrimPrefix(l, "find-untracked: "))
		}
	}
	return out
}

func indexOf4496(lines []string, prefix string) int {
	for i, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return i
		}
	}
	return -1
}

// The phases come in the order the run does them, under --json too, and the last
// line carries the elapsed time.
func TestFindUntrackedPrintsItsPhasesOnStderrUnderJSON4496(t *testing.T) {
	path, _ := fakeAdapter1961(t, "", twoPageList4496(), "")
	_, out, errOut, err := run1961(t, path, map[string]string{"IntakeTasksByExternalIds": `{"data":{"agentTasksPage":{"items":[],"total":0,"hasMore":false}}}`}, "--json", "--limit", "10")
	if err != nil {
		t.Fatal(err)
	}
	lines := progressLines4496(errOut)
	lock, rec, list := indexOf4496(lines, "waiting for the feed lock"), indexOf4496(lines, "reconciling"), indexOf4496(lines, "listing from adapter fake-gh")
	if lock < 0 || rec < 0 || list < 0 || lock >= rec || rec >= list {
		t.Fatalf("want the lock, reconcile and list lines in that order, got %q (stderr %q)", lines, errOut)
	}
	if indexOf4496(lines, "listing from adapter fake-gh: page 1, 2 items read so far") < 0 || indexOf4496(lines, "listing from adapter fake-gh: page 2, 3 items read so far") < 0 {
		t.Fatalf("want a line per list page with the running item count: %q", lines)
	}
	if last := lastLine4496(t, errOut); !strings.HasPrefix(last, "done in ") {
		t.Fatalf("the last line says how long the run took: %q", last)
	}
	// Exactly these lines, nothing else (so no repository or task count can slip in): the CLI knows neither.
	want := []string{
		"asking the adapter to describe itself",
		"waiting for the feed lock (one run reconciles a feed at a time)",
		"reconciling: reading the cursor",
		"reconciling: page 1, 0 changes read so far",
		"listing from adapter fake-gh",
		"listing from adapter fake-gh: page 1, 2 items read so far",
		"listing from adapter fake-gh: page 2, 3 items read so far",
	}
	if len(lines) != len(want)+1 {
		t.Fatalf("want %d lines and the closing one, got %q", len(want), lines)
	}
	for i, w := range want {
		if lines[i] != w {
			t.Fatalf("line %d: want %q, got %q", i, w, lines[i])
		}
	}
	// stdout is the result and nothing else: one JSON document, no progress.
	if strings.Contains(out, "find-untracked:") || !strings.HasPrefix(out, "{") || !strings.HasSuffix(strings.TrimSpace(out), "}") {
		t.Fatalf("stdout must stay the result alone: %q", out)
	}
}

// The existing summary line keeps its wording and its absence under --json
// (find_untracked_reconcile_1962_test.go): the new lines are a different thing.
func TestFindUntrackedProgressIsNotTheReconcileNote4496(t *testing.T) {
	path, _ := fakeAdapter1961(t, "", `echo '{"items":[]}'`, "")
	_, _, errOut, err := run1961(t, path, map[string]string{}, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(errOut, "note: reconcile:") {
		t.Fatalf("--json prints no reconcile summary line: %q", errOut)
	}
	if len(progressLines4496(errOut)) == 0 {
		t.Fatalf("but the phase lines print under --json: %q", errOut)
	}
}

// The adapter's name is its own output, so it never reaches the terminal raw.
func TestFindUntrackedProgressNamesTheAdapterTerminalSafe4496(t *testing.T) {
	describe := `{"name":"gh\u001b[31mred","contractVersion":1,"calls":["describe","list-untracked","mark-tracked"],"filters":[],"order":"oldest first"}`
	path, _ := fakeAdapter1961(t, describe, `echo '{"items":[]}'`, "")
	_, _, errOut, err := run1961(t, path, map[string]string{}, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(errOut, "\x1b") {
		t.Fatalf("an escape sequence in the adapter's name reached stderr: %q", errOut)
	}
	if indexOf4496(progressLines4496(errOut), "listing from adapter ") < 0 {
		t.Fatalf("the list line names the adapter: %q", errOut)
	}
}

// An interrupted run says which phase it was in: the error and the last line.
func TestFindUntrackedInterruptNamesItsPhase4496(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	path, _ := fakeAdapter1961(t, "", `: > '`+started+`'; sleep 30`, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for i := 0; i < 400; i++ {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		cancel()
	}()
	errOut, err := run1961Ctx4496(t, ctx, path, map[string]string{}, nil, "--json")
	if err == nil || exitCodeFor(err) != exitcode.Cancelled {
		t.Fatalf("an interrupt still exits %d: %v", exitcode.Cancelled, err)
	}
	if !strings.Contains(err.Error(), "interrupted") || !strings.Contains(err.Error(), "listing") {
		t.Fatalf("the error names the phase it was interrupted in: %v", err)
	}
	if last := lastLine4496(t, errOut); !strings.Contains(last, "listing") || !strings.Contains(last, "stopped") {
		t.Fatalf("the last line says where the run stopped: %q", last)
	}
}

// run1961Ctx4496 is run1961 with a context the test cancels, a hook run as each Hadron operation
// arrives, and staged answers: the in-process way to interrupt a run (a real SIGINT is pinned on the
// compiled binary in find_untracked_sigint_1961_test.go). It returns stderr and the run's error.
func run1961Ctx4496(t *testing.T, ctx context.Context, adapter string, responses map[string]string, hook func(op string), argv ...string) (string, error) {
	t.Helper()
	t.Setenv(adapterEnvForTest, "")
	responses = withEmptyChanges1962(responses)
	if _, ok := responses["IntakeTasksByExternalIds"]; !ok {
		responses["IntakeTasksByExternalIds"] = `{"data":{"agentTasksPage":{"items":[],"total":0,"hasMore":false}}}`
	}
	writeTeamBinding(t)
	srv, _ := attnServerHook(t, responses, func(op string) {
		if hook != nil {
			hook(op)
		}
	})
	setTeamBindingServer(t, srv.URL)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "team", "task", "find-untracked", "--adapter", adapter}, argv...))
	err := root.ExecuteContext(ctx)
	return f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

// lastLine4496 is the closing line of a run, or fails the test when there is none.
func lastLine4496(t *testing.T, errOut string) string {
	t.Helper()
	lines := progressLines4496(errOut)
	if len(lines) == 0 {
		t.Fatalf("no progress line at all: %q", errOut)
	}
	return lines[len(lines)-1]
}

// cancelAt4496 cancels the run when the Hadron operation `op` arrives, and holds the answer back
// a moment so the cancel is seen by the client first.
func cancelAt4496(cancel context.CancelFunc, op string) func(string) {
	return func(got string) {
		if got == op {
			cancel()
			time.Sleep(150 * time.Millisecond)
		}
	}
}

// An interrupt in each phase is named for that phase on the closing line, and where the error is a
// bare interrupt (exit 6) it says so too (blind review F2, F3 of #4500).
func TestFindUntrackedInterruptNamesEachPhase4496(t *testing.T) {
	feed := feed1962(false, "", change1962("REASSIGNED", itemR1, "c1", "t1", "AT1.1", "wkr9", "Gus"))
	listOne := `echo '{"items":[` + item1961(itemA1961, "one") + `]}'`
	cases := []struct {
		name      string
		list      string
		mark      string
		responses map[string]string
		argv      []string
		op        string // the Hadron operation at which the run is cancelled
		wantPhase string // what the closing line says the run was doing
	}{
		{"the change feed read", listOne, "", map[string]string{}, []string{"--json"}, "IntakeExternalIdChanges", "reading page 1 of the task change feed"},
		{"the held check", listOne, "", map[string]string{}, []string{"--json"}, "IntakeTasksByExternalIds", "checking page 1 against the App's tasks"},
		{"the claim", listOne, "", map[string]string{"IntakeClaimTask": claimed1961("t1", itemA1961, "wkr1", "Iris", "", "PENDING"), "IntakeStartTask": started1961}, []string{"--track", "--json"}, "IntakeClaimTask", "claiming items from page 1 of adapter fake-gh"},
		{"the adapter's write-back in the reconcile pass", listOne, "sleep 30", map[string]string{"IntakeExternalIdChanges": feed}, []string{"--json"}, "", "telling the adapter of the changes of page 1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			path, log := fakeAdapter1961(t, describeAll1962, c.list, c.mark)
			hook := cancelAt4496(cancel, c.op)
			if c.op == "" { // the adapter's own call is what is slow: cancel once it has been asked
				hook = func(string) {}
				go func() {
					for i := 0; i < 400; i++ {
						if b, _ := os.ReadFile(log); strings.Contains(string(b), "mark-tracked ") {
							cancel()
							return
						}
						time.Sleep(25 * time.Millisecond)
					}
					cancel()
				}()
			}
			errOut, err := run1961Ctx4496(t, ctx, path, c.responses, hook, c.argv...)
			if err == nil {
				t.Fatalf("an interrupted run ends non-zero (stderr %q)", errOut)
			}
			if last := lastLine4496(t, errOut); !strings.HasPrefix(last, "stopped after ") || !strings.Contains(last, c.wantPhase) {
				t.Fatalf("the closing line must name %q, got %q", c.wantPhase, last)
			}
			if exitCodeFor(err) == exitcode.Cancelled && !strings.Contains(err.Error(), c.wantPhase) {
				t.Fatalf("an interrupt (exit %d) names the phase in its error: %v", exitcode.Cancelled, err)
			}
		})
	}
}

// A refused adapter call of the reconcile pass is only reported after the list has run: the closing
// line says reconciling, not the list the run had finished (blind review F1).
func TestFindUntrackedRefusedReconcileCallIsNotBlamedOnTheList4496(t *testing.T) {
	feed := feed1962(false, "", change1962("REASSIGNED", itemR1, "c1", "t1", "AT1.1", "wkr9", "Gus"))
	path, _ := fakeAdapter1961(t, describeAll1962, `echo '{"items":[`+item1961(itemA1961, "one")+`]}'`, `echo refused >&2; exit 4`)
	_, _, errOut, err := run1961(t, path, map[string]string{"IntakeExternalIdChanges": feed, "IntakeTasksByExternalIds": held1961()}, "--json")
	if err == nil {
		t.Fatal("a refused adapter call ends the run non-zero")
	}
	last := lastLine4496(t, errOut)
	if !strings.HasPrefix(last, "stopped after ") || !strings.Contains(last, "while reconciling: the adapter refused a change") || strings.Contains(last, "listing") {
		t.Fatalf("the closing line blames the reconcile pass, not the list: %q", last)
	}
}

// A failed mark after a claim stops the run in the claim phase.
func TestFindUntrackedFailedMarkIsNamedAsTheClaim4496(t *testing.T) {
	path, _ := fakeAdapter1961(t, "", `echo '{"items":[`+item1961(itemA1961, "a")+`]}'`, `echo nope >&2; exit 4`)
	r := map[string]string{"IntakeTasksByExternalIds": held1961(), "IntakeClaimTask": claimed1961("t1", itemA1961, "wkr1", "Iris", "", "PENDING"), "IntakeStartTask": started1961}
	_, _, errOut, err := run1961(t, path, r, "--track", "--limit", "5", "--json")
	if err == nil {
		t.Fatal("a failed mark ends the run non-zero")
	}
	if last := lastLine4496(t, errOut); !strings.Contains(last, "while claiming items from page 1 of adapter fake-gh") {
		t.Fatalf("a failed mark is a claim-phase stop: %q", last)
	}
}

// The adapter's own describe call is a phase too: an interrupt there names it (QA F1 of #4496).
func TestFindUntrackedInterruptDuringDescribeNamesIt4496(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	path := filepath.Join(dir, "adapter")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n: > '"+started+"'\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for i := 0; i < 400; i++ {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		cancel()
	}()
	errOut, err := run1961Ctx4496(t, ctx, path, map[string]string{}, nil, "--json")
	if exitCodeFor(err) != exitcode.Cancelled || !strings.Contains(err.Error(), "interrupted while asking the adapter to describe itself") {
		t.Fatalf("an interrupt in describe exits %d and names it: %v", exitcode.Cancelled, err)
	}
	if last := lastLine4496(t, errOut); !strings.HasPrefix(last, "stopped after ") || !strings.Contains(last, "asking the adapter to describe itself") {
		t.Fatalf("the closing line says where it stopped: %q", last)
	}
}
