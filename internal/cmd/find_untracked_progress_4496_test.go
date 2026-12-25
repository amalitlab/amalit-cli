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
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "done in ") {
		t.Fatalf("the last line says how long the run took: %q", last)
	}
	for _, l := range lines {
		if strings.Contains(l, "repositor") || strings.Contains(l, "tasks)") {
			t.Fatalf("the CLI knows neither a repository count nor a task count, so it prints none: %q", l)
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
	errOut, err := run1961Ctx4496(t, ctx, path, "--json")
	if err == nil || exitCodeFor(err) != exitcode.Cancelled {
		t.Fatalf("an interrupt still exits %d: %v", exitcode.Cancelled, err)
	}
	if !strings.Contains(err.Error(), "interrupted") || !strings.Contains(err.Error(), "listing") {
		t.Fatalf("the error names the phase it was interrupted in: %v", err)
	}
	lines := progressLines4496(errOut)
	if len(lines) == 0 || !strings.Contains(lines[len(lines)-1], "listing") || !strings.Contains(lines[len(lines)-1], "stopped") {
		t.Fatalf("the last line says where the run stopped: %q", lines)
	}
}

// run1961Ctx4496 is run1961 with a context the test cancels: the in-process way to
// interrupt a run (a real SIGINT is pinned on the compiled binary in
// find_untracked_sigint_1961_test.go).
func run1961Ctx4496(t *testing.T, ctx context.Context, adapter string, argv ...string) (string, error) {
	t.Helper()
	t.Setenv(adapterEnvForTest, "")
	writeTeamBinding(t)
	srv, _ := attnServer(t, withEmptyChanges1962(map[string]string{"IntakeTasksByExternalIds": `{"data":{"agentTasksPage":{"items":[],"total":0,"hasMore":false}}}`}))
	setTeamBindingServer(t, srv.URL)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "team", "task", "find-untracked", "--adapter", adapter}, argv...))
	err := root.ExecuteContext(ctx)
	return f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

// A run that stops on the Hadron side says so: the held check is its own phase, not
// the adapter's list.
func TestFindUntrackedStoppedLineNamesTheHeldCheck4496(t *testing.T) {
	path, _ := fakeAdapter1961(t, "", twoPageList4496(), "")
	_, _, errOut, err := run1961(t, path, map[string]string{"IntakeTasksByExternalIds": `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`}, "--json")
	if err == nil {
		t.Fatal("a failed held check ends the run non-zero")
	}
	lines := progressLines4496(errOut)
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "stopped after ") || !strings.Contains(last, "checking page 1") {
		t.Fatalf("the last line says the run stopped in the held check: %q", lines)
	}
}

// After a page is checked the run is back in the adapter's list, so an interrupt
// during the SECOND list call is named a list interrupt, not the held check of page 1.
func TestFindUntrackedInterruptOnALaterPageNamesTheList4496(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	list := `case "$req" in *'"cursor":"p2"'*) : > '` + started + `'; sleep 30;; *) echo '{"items":[` + item1961(itemA1961, "one") + `],"nextCursor":"p2"}';; esac`
	path, _ := fakeAdapter1961(t, "", list, "")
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
	errOut, err := run1961Ctx4496(t, ctx, path, "--json")
	if err == nil || exitCodeFor(err) != exitcode.Cancelled {
		t.Fatalf("an interrupt still exits %d: %v", exitcode.Cancelled, err)
	}
	if !strings.Contains(err.Error(), "interrupted while listing from adapter fake-gh") || strings.Contains(err.Error(), "checking page") {
		t.Fatalf("a later page's list call is named as the list: %v (stderr %q)", err, errOut)
	}
}
