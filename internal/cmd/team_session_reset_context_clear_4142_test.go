//go:build !windows

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// hadron-cli#4142 (PR B): a worker no host launched (a hand-started chat) resets by clearing its own terminal. The
// CLI writes the checkpoint and the claim, no relaunch stamp, says clear-pending, and only then starts a detached
// helper. It ends nothing.

func stubOwnInput4142(t *testing.T, in tp.Input) {
	t.Helper()
	t.Cleanup(team.SetOwnInputReaderForTest(func(context.Context, *cmdutil.Factory, string, string) (tp.InputResult, error) {
		return tp.InputResult{Contract: tp.InputContract, Input: in}, nil
	}))
}

type clearStart4142 struct {
	calls         int
	handle        string
	checkpoint    string
	receiptWasOut bool
	err           error
	outAtStart    string
}

// clearRun runs `session reset-context` as a hand-started chat in terminal term_c, with the helper's start spied.
func clearRun(t *testing.T, url string, spy *clearStart4142, args ...string) (string, string, error) {
	t.Helper()
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	t.Cleanup(team.SetClearHelperStarterForTest(func(handle, checkpoint string) error {
		spy.calls++
		spy.handle, spy.checkpoint = handle, checkpoint
		spy.outAtStart = out.String()
		spy.receiptWasOut = strings.Contains(spy.outAtStart, "clear-pending")
		return spy.err
	}))
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "reset-context", "--server", url}, args...))
	err := root.Execute()
	return out.String(), errOut.String(), err
}

func handStarted4142(t *testing.T) {
	t.Helper()
	bindWorktree(t)
	t.Setenv(team.AgentPIDEnv, "") // no host launched this agent: nothing can be pinned
	t.Setenv(team.OrcaTerminalHandleEnv, "term_c")
	stubOwnInput4142(t, tp.InputEmpty)
}

func TestResetContextClearPathWritesNoStampAndStartsTheHelperAfterTheReceipt4142(t *testing.T) {
	handStarted4142(t)
	url, rig := shedServer(t, nil)
	spy := &clearStart4142{}
	out, _, err := clearRun(t, url, spy, "--json")
	if err != nil {
		t.Fatalf("a hand-started chat resets: %v\n%s", err, out)
	}
	var d struct {
		Status, Relaunch, Exit, Claim, PromptFile string
		Node                                      *string
	}
	if jerr := json.Unmarshal([]byte(out), &d); jerr != nil {
		t.Fatalf("receipt: %v\n%s", jerr, out)
	}
	if d.Status != "written" || d.Relaunch != "none" || d.Exit != "clear-pending" || d.PromptFile != "none" || d.Claim != "written" {
		t.Fatalf("clear path receipt: %+v", d)
	}
	if _, serr := os.Stat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(serr) {
		t.Fatalf("a clear asks no host to relaunch anything, so no relaunch stamp is written (stat: %v)", serr)
	}
	if spy.calls != 1 || spy.handle != "term_c" || d.Node == nil || spy.checkpoint != *d.Node {
		t.Fatalf("the helper is started once, for the terminal the parent captured and the checkpoint it wrote: %+v node %v", spy, d.Node)
	}
	if !spy.receiptWasOut {
		t.Fatalf("the receipt is written before the helper starts; at the start the output was %q", spy.outAtStart)
	}
	if len(rig.calls) == 0 {
		t.Fatal("the checkpoint and the claim are written as ever")
	}
}

func TestResetContextClearPathRunsTheTerminalCheck4142(t *testing.T) {
	for name, c := range map[string]struct {
		in     tp.Input
		reason string
	}{"draft": {tp.InputDraft, "draft"}, "menu": {tp.InputMenu, "menu_or_question"}} {
		t.Run(name, func(t *testing.T) {
			handStarted4142(t)
			stubOwnInput4142(t, c.in)
			url, rig := shedServer(t, nil)
			spy := &clearStart4142{}
			_, _, err := clearRun(t, url, spy, "--json")
			if err == nil || exitCodeFor(err) != exitcode.Conflict || !strings.Contains(err.Error(), "("+c.reason+")") {
				t.Fatalf("a person typing refuses with exit 5 and the reason: %v", err)
			}
			if len(rig.calls) != 0 || spy.calls != 0 {
				t.Fatalf("a refusal writes nothing and starts nothing: server %v, helper %d", rig.calls, spy.calls)
			}
		})
	}
}

func TestResetContextWithNoTerminalHandleStaysExitNow4142(t *testing.T) {
	bindWorktree(t)
	t.Setenv(team.AgentPIDEnv, "")
	t.Setenv(team.OrcaTerminalHandleEnv, "")
	url, _ := shedServer(t, nil)
	spy := &clearStart4142{}
	out, _, err := clearRun(t, url, spy, "--json")
	if err != nil || !strings.Contains(out, `"exit": "exit-now"`) || !strings.Contains(out, `"relaunch": "pending"`) || spy.calls != 0 {
		t.Fatalf("without a terminal handle the reset is as before: %v helper %d\n%s", err, spy.calls, out)
	}
}

func TestResetContextClearHelperThatCannotStartSaysSoAfterTheReceipt4142(t *testing.T) {
	handStarted4142(t)
	url, _ := shedServer(t, nil)
	spy := &clearStart4142{err: os.ErrPermission}
	out, errOut, err := clearRun(t, url, spy, "--json")
	if err != nil || !strings.Contains(out, "clear-pending") {
		t.Fatalf("the receipt stands: %v\n%s", err, out)
	}
	if !strings.Contains(errOut, "could not be started") || !strings.Contains(errOut, "/clear") {
		t.Fatalf("stderr says the helper did not start and to clear by hand: %q", errOut)
	}
}

func TestResetContextClearTextSaysWhatHappensNext4142(t *testing.T) {
	handStarted4142(t)
	url, _ := shedServer(t, nil)
	out, _, err := clearRun(t, url, &clearStart4142{})
	if err != nil || !strings.Contains(out, "clear-pending") && !strings.Contains(out, "cleared") {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(strings.ToLower(out), "end your turn") {
		t.Errorf("the agent is told to end its turn so the helper finds an idle prompt: %q", out)
	}
}

func TestResetContextStatusReadsTheHelpersRecord4142(t *testing.T) {
	bindWorktree(t)
	url, _ := shedServer(t, nil)
	status := func() (string, string) {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"team", "session", "reset-context", "--status", "--json", "--server", url})
		if err := root.Execute(); err != nil {
			t.Fatalf("--status: %v", err)
		}
		var d map[string]any
		if err := json.Unmarshal([]byte(out.String()), &d); err != nil {
			t.Fatalf("--status --json: %v\n%s", err, out.String())
		}
		o, _ := d["outcome"].(string)
		return o, out.String()
	}
	dir := os.Getenv(team.GitDirEnv)
	if o, raw := status(); o != "none" {
		t.Fatalf("no record: %s", raw)
	}
	if err := os.WriteFile(filepath.Join(dir, "hadron-team-reset-request.json"), []byte(`{"version":1,"sessionId":"s","checkpoint":"c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if o, raw := status(); o != "pending" {
		t.Fatalf("a request with no record is pending: %s", raw)
	}
	_ = os.Remove(filepath.Join(dir, "hadron-team-reset-request.json"))
	rec := `{"version":1,"sessionId":"s","checkpoint":"c","startedAt":"` + time.Now().UTC().Format(time.RFC3339) + `","finishedAt":"` + time.Now().UTC().Format(time.RFC3339) + `","outcome":"blocked_dialog"}`
	if err := os.WriteFile(filepath.Join(dir, "hadron-team-reset-status.json"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	if o, raw := status(); o != "blocked_dialog" {
		t.Fatalf("the record's outcome: %s", raw)
	}
}

func TestResetContextClearHelperFlagIsHidden4142(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reset-context", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "clear-helper") {
		t.Errorf("the helper's re-exec flag is not a user surface:\n%s", out.String())
	}
}

// The help and the agent contract name the same new exit value and the status read, and the orca command that
// types /clear points at the right thing.
func TestResetContextHelpAndAgenticUsageAgreeOnTheClearPath4142(t *testing.T) {
	helpOf := func(args ...string) string {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(append(args, "--help"))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(out.String()), " ")
	}
	texts := map[string]string{
		"reset-context --help": helpOf("team", "session", "reset-context"),
		"agentic-usage":        strings.Join(strings.Fields(string(readContract(t))), " "),
	}
	for name, text := range texts {
		for _, want := range []string{"clear-pending", "--status", "hadron-team-reset-status.json", "blocked_dialog"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not mention %q", name, want)
			}
		}
	}
	if h := helpOf("orca", "terminal", "context", "reset"); !strings.Contains(h, "clears or relaunches") {
		t.Errorf("orca terminal context reset points at the reset that clears or relaunches: %s", h)
	}
}

// The hidden helper end to end: a request beside the binding, a fake `orca` on PATH that shows an idle Claude Code
// terminal, the real hidden flag. It types /clear, then the trigger, in that order, records cleared, and removes
// the request. (Nothing here ends anything.)
func TestResetContextClearHelperRunsEndToEndAgainstAFakeOrca4142(t *testing.T) {
	bindWorktree(t)
	dir := os.Getenv(team.GitDirEnv)
	worktree := t.TempDir()
	if real, err := filepath.EvalSymlinks(worktree); err == nil {
		worktree = real
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "orca.log")
	list, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"terminals": []map[string]any{
		{"handle": "term_c", "worktreePath": worktree, "agentIdentity": "claude", "connected": true, "writable": true, "incarnationId": "inc-1"},
	}}})
	rule := strings.Repeat("─", 60)
	read, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"terminal": map[string]any{"source": "screen", "tail": []string{
		"⏺ Done.", "✻ Worked for 1m 10s · done 3:54 PM", rule, "❯ ", rule, "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}}}})
	send := `{"ok":true,"result":{"send":{"accepted":true,"prompt":{"stages":["submitted","turn_started"]}}}}`
	for name, body := range map[string]string{"list.json": string(list), "read.json": string(read), "send.json": send} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\ncase \"$2\" in list) cat " + filepath.Join(bin, "list.json") + ";; read) cat " + filepath.Join(bin, "read.json") + ";; send) cat " + filepath.Join(bin, "send.json") + ";; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "orca"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	req := `{"version":1,"sessionId":"s-new","workerId":"wkr1","checkpoint":"hrn:node:acme.com:iris:checkpoints:2026-12-20-090958","handle":"term_c","worktree":` + strconv.Quote(worktree) + `,"startedAt":"2026-12-20T09:09:58Z"}`
	if err := os.WriteFile(filepath.Join(dir, "hadron-team-reset-request.json"), []byte(req), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reset-context", "--clear-helper"})
	if err := root.Execute(); err != nil {
		t.Fatalf("the helper: %v", err)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var sends []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(l, "terminal send") {
			sends = append(sends, l)
		}
	}
	if len(sends) != 2 || !strings.Contains(sends[0], "--text /clear --enter") || !strings.Contains(sends[1], "session boot-prompt") {
		t.Fatalf("/clear, then the trigger: %q", sends)
	}
	rec, err := os.ReadFile(filepath.Join(dir, "hadron-team-reset-status.json"))
	if err != nil || !strings.Contains(string(rec), `"outcome":"cleared"`) || !strings.Contains(string(rec), `"sessionId":"s-new"`) {
		t.Fatalf("the record: %v %s", err, rec)
	}
	if _, err := os.Stat(filepath.Join(dir, "hadron-team-reset-request.json")); !os.IsNotExist(err) {
		t.Errorf("the request is gone once the record is written: %v", err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "hadron-team-reset-status.json")); info == nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the record is 0600: %v", info)
	}
}

// A request left by a helper that died unrecorded must not read "pending" forever: the helper never outlives 15
// minutes, so an older request reads timeout.
func TestResetContextStatusReadsAnOldRequestAsTimeout4142(t *testing.T) {
	bindWorktree(t)
	url, _ := shedServer(t, nil)
	dir := os.Getenv(team.GitDirEnv)
	old := time.Now().Add(-40 * time.Minute).UTC().Format(time.RFC3339)
	if err := os.WriteFile(filepath.Join(dir, "hadron-team-reset-request.json"), []byte(`{"version":1,"sessionId":"s","checkpoint":"c","startedAt":"`+old+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reset-context", "--status", "--json", "--server", url})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"outcome": "timeout"`) && !strings.Contains(out.String(), `"outcome":"timeout"`) {
		t.Fatalf("a 40-minute-old request is a timeout, not pending: %s", out.String())
	}
}

// One helper per worktree, and a request of another session is never acted on.
func TestResetContextClearPathStartsOneHelperPerWorktree4142(t *testing.T) {
	handStarted4142(t)
	url, _ := shedServer(t, nil)
	spy := &clearStart4142{}
	if _, _, err := clearRun(t, url, spy, "--json"); err != nil {
		t.Fatal(err)
	}
	_, errText, err := clearRun(t, url, spy, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if spy.calls != 1 || !strings.Contains(errText, "already pending") {
		t.Fatalf("a second reset in the window starts no second helper: calls=%d stderr=%q", spy.calls, errText)
	}
}

func TestResetContextClearHelperIgnoresARequestOfAnotherSession4142(t *testing.T) {
	bindWorktree(t)
	dir := os.Getenv(team.GitDirEnv)
	req := `{"version":1,"sessionId":"some-other-session","workerId":"w","checkpoint":"c","handle":"term_c","worktree":"/w","startedAt":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
	if err := os.WriteFile(filepath.Join(dir, "hadron-team-reset-request.json"), []byte(req), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "orca"), []byte("#!/bin/sh\necho \"$@\" >> "+filepath.Join(bin, "log")+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reset-context", "--clear-helper"})
	if err := root.Execute(); err == nil {
		t.Errorf("a foreign request is refused")
	}
	if _, err := os.Stat(filepath.Join(bin, "log")); err == nil {
		t.Errorf("orca was called for a request of another session")
	}
	if _, err := os.Stat(filepath.Join(dir, "hadron-team-reset-request.json")); !os.IsNotExist(err) {
		t.Errorf("the foreign request is dropped: %v", err)
	}
}

// A receipt that cannot be written starts no helper: the agent was never told to end its turn, so a /clear typed
// into it would land mid-turn.
func TestResetContextClearPathStartsNoHelperWhenTheReceiptCannotBeWritten4142(t *testing.T) {
	handStarted4142(t)
	url, _ := shedServer(t, nil)
	calls := 0
	t.Cleanup(team.SetClearHelperStarterForTest(func(string, string) error { calls++; return nil }))
	f, _ := testFactory(t)
	f.IOStreams.Out = failingWriter3299{}
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reset-context", "--server", url, "--json"})
	_ = root.Execute()
	if calls != 0 || !strings.Contains(errOut.String(), "receipt could not be written") {
		t.Fatalf("no helper for an unwritten receipt: calls %d stderr %q", calls, errOut.String())
	}
}

// A helper that cannot start leaves a record --status reports, not the previous reset's.
func TestResetContextClearHelperThatCannotStartLeavesARecord4142(t *testing.T) {
	handStarted4142(t)
	url, _ := shedServer(t, nil)
	spy := &clearStart4142{err: errors.New("no exec")}
	if _, _, err := clearRun(t, url, spy, "--json"); err != nil {
		t.Fatal(err)
	}
	rec, err := os.ReadFile(filepath.Join(os.Getenv(team.GitDirEnv), "hadron-team-reset-status.json"))
	if err != nil || !strings.Contains(string(rec), `"outcome":"helper_not_started"`) {
		t.Fatalf("the record says the helper was not started: %v %s", err, rec)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv(team.GitDirEnv), "hadron-team-reset-request.json")); !os.IsNotExist(err) {
		t.Errorf("a helper that never started leaves no request behind: %v", err)
	}
}

// --status and --clear-helper are modes of ONE run: a reused command instance's next run is not in them.
func TestResetContextModeFlagsDoNotOutliveTheirRun4142(t *testing.T) {
	bindWorktree(t)
	url, _ := shedServer(t, nil)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reset-context", "--status", "--server", url})
	if err := root.Execute(); err != nil || !strings.Contains(out.String(), "last clear-based reset") {
		t.Fatalf("--status: %v %q", err, out.String())
	}
	out.Reset()
	root.SetArgs([]string{"team", "session", "reset-context", "--print-prompt", "--server", url})
	_ = root.Execute()
	if strings.Contains(out.String(), "last clear-based reset") {
		t.Fatalf("the second run is not a --status run: %q", out.String())
	}
}
