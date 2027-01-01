//go:build !windows

package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4578 part 1: the session hook. Its contract: local only, one line at most, exit 0 always, nothing in a directory
// with no binding, and fast.

var t0 = time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time  { return t0.Add(d) }
func tstamp(t time.Time) *time.Time { return &t }

func TestStampRulesForTheResetSignal4578(t *testing.T) {
	req := func(typed *time.Time) clearRequest {
		return clearRequest{Version: 1, SessionID: "s1", ResetID: "r1", StartedAt: at(0), ClearTypedAt: typed}
	}
	stop, start, prompt := hookEvent{Name: "Stop"}, hookEvent{Name: "SessionStart", Source: "clear"}, hookEvent{Name: "UserPromptSubmit"}
	type step struct {
		ev      hookEvent
		now     time.Duration
		changed bool
	}
	for name, c := range map[string]struct {
		req   clearRequest
		steps []step
		want  func(s resetSignal) bool
	}{
		"a Stop after the request, before the clear, ends the turn":              {req(nil), []step{{stop, time.Second, true}}, func(s resetSignal) bool { return s.TurnStoppedAt != nil }},
		"a Stop BEFORE the request is an earlier turn's":                         {req(nil), []step{{stop, -time.Second, false}}, func(s resetSignal) bool { return s.TurnStoppedAt == nil }},
		"a Stop after the clear was typed is not the turn that asked":            {req(tstamp(at(5 * time.Second))), []step{{stop, 6 * time.Second, false}}, func(s resetSignal) bool { return s.TurnStoppedAt == nil }},
		"a clear a person typed first (before the helper's) is not this reset's": {req(tstamp(at(10 * time.Second))), []step{{start, 5 * time.Second, false}}, func(s resetSignal) bool { return s.ClearFinishedAt == nil }},
		"no clear typed yet: a SessionStart clear stamps nothing":                {req(nil), []step{{start, 5 * time.Second, false}}, func(s resetSignal) bool { return s.ClearFinishedAt == nil }},
		"the helper's clear finishes":                                            {req(tstamp(at(10 * time.Second))), []step{{start, 11 * time.Second, true}}, func(s resetSignal) bool { return s.ClearFinishedAt != nil }},
		"a startup or resume is not a clear":                                     {req(tstamp(at(10 * time.Second))), []step{{hookEvent{Name: "SessionStart", Source: "startup"}, 11 * time.Second, false}}, func(s resetSignal) bool { return s.ClearFinishedAt == nil }},
		"a prompt before the clear finished went to the old context":             {req(tstamp(at(10 * time.Second))), []step{{prompt, 9 * time.Second, false}}, func(s resetSignal) bool { return s.PromptSubmittedAt == nil }},
		"a prompt after the clear finished is in the new one":                    {req(tstamp(at(10 * time.Second))), []step{{start, 11 * time.Second, true}, {prompt, 12 * time.Second, true}}, func(s resetSignal) bool { return s.PromptSubmittedAt != nil }},
	} {
		t.Run(name, func(t *testing.T) {
			var sig resetSignal
			for _, st := range c.steps {
				var changed bool
				sig, changed = stampResetSignal(c.req, sig, st.ev, at(st.now))
				if changed != st.changed {
					t.Fatalf("%s at %v: changed=%v, want %v", st.ev.Name, st.now, changed, st.changed)
				}
			}
			if !c.want(sig) {
				t.Fatalf("stamps %+v", sig)
			}
		})
	}
	// a request with no reset id (an older release wrote it) is left alone
	if _, changed := stampResetSignal(clearRequest{SessionID: "s1", StartedAt: at(0)}, resetSignal{}, stop, at(time.Second)); changed {
		t.Error("a request with no reset id was stamped")
	}
	// stamps of another reset never carry over
	old := resetSignal{ResetID: "r0", SessionID: "s1", TurnStoppedAt: tstamp(at(time.Second))}
	if sig, _ := stampResetSignal(req(nil), old, hookEvent{Name: "Other"}, at(2*time.Second)); sig.TurnStoppedAt != nil {
		t.Error("the previous reset's Stop stamp carried over")
	}
}

// bound4578 is a bound plain directory, the hook's working directory.
func bound4578(t *testing.T) (dir string, loc bindingLoc) {
	t.Helper()
	dir = plainDir1391(t)
	if _, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "w1", WorkerName: "Jibril", AppID: "app1", Tool: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	l, err := locateBinding(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	return dir, l
}

func withHookClock(t *testing.T, now func() time.Time) {
	t.Helper()
	old := hookNow
	hookNow = now
	t.Cleanup(func() { hookNow = old })
}

func TestTheHookStampsThroughTheBindingAndRecordsThatItFired4578(t *testing.T) {
	_, loc := bound4578(t)
	cur := at(time.Minute)
	withHookClock(t, func() time.Time { return cur })
	if hookFiredIn(loc, "s1") {
		t.Fatal("fired before it ran")
	}
	// any event of a bound session says the hook fired, with no reset pending
	if line := handleHookEvent(context.Background(), []byte(`{"hook_event_name":"UserPromptSubmit"}`)); line != "" {
		t.Fatalf("printed %q", line)
	}
	if !hookFiredIn(loc, "s1") || hookFiredIn(loc, "another-session") {
		t.Fatal("the record names the session it fired in")
	}
	if _, ok := readResetSignalAt(loc); ok {
		t.Fatal("a stamp with no reset pending")
	}
	// a pending reset: Stop, then the clear typed, then SessionStart clear, then a prompt
	req := clearRequest{Version: 1, SessionID: "s1", ResetID: "r1", StartedAt: at(0), Handle: "term_x", Worktree: "/w"}
	if err := writeClearRequest(loc, req); err != nil {
		t.Fatal(err)
	}
	cur = at(2 * time.Minute)
	handleHookEvent(context.Background(), []byte(`{"hook_event_name":"Stop"}`))
	req.ClearTypedAt = tstamp(at(3 * time.Minute))
	if err := writeClearRequest(loc, req); err != nil {
		t.Fatal(err)
	}
	cur = at(4 * time.Minute)
	handleHookEvent(context.Background(), []byte(`{"hook_event_name":"SessionStart","source":"clear","cwd":"/w"}`))
	cur = at(5 * time.Minute)
	handleHookEvent(context.Background(), []byte(`{"hook_event_name":"UserPromptSubmit","prompt":"secret text the hook must never keep"}`))
	sig, ok := readResetSignalAt(loc)
	if !ok || sig.ResetID != "r1" || sig.TurnStoppedAt == nil || sig.ClearFinishedAt == nil || sig.PromptSubmittedAt == nil {
		t.Fatalf("stamps %+v ok=%v", sig, ok)
	}
	raw, _ := os.ReadFile(filepath.Join(loc.dir, resetSignalFile))
	if strings.Contains(string(raw), "secret") {
		t.Fatalf("the stamp file holds prompt text: %s", raw)
	}
	// another session's request is never stamped
	other := clearRequest{Version: 1, SessionID: "s-other", ResetID: "r9", StartedAt: at(0)}
	if err := writeClearRequest(loc, other); err != nil {
		t.Fatal(err)
	}
	handleHookEvent(context.Background(), []byte(`{"hook_event_name":"Stop"}`))
	if sig2, _ := readResetSignalAt(loc); sig2.ResetID != "r1" {
		t.Fatalf("stamped another session's reset: %+v", sig2)
	}
}

func TestTheHookPrintsOneLineOnlyOnSessionStartWithARecoverFile4578(t *testing.T) {
	dir, _ := bound4578(t)
	ctx := context.Background()
	start := []byte(`{"hook_event_name":"SessionStart","source":"clear","cwd":"` + dir + `"}`)
	if line := handleHookEvent(ctx, start); line != "" {
		t.Fatalf("no recover file, yet it printed %q", line)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".amalit"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, recoverFileRel), []byte("# recover\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// the file exists, but no reset is pending: a compaction, start or resume must print nothing (Victor, cor:agt:050:27)
	if line := handleHookEvent(ctx, start); line != "" {
		t.Fatalf("no pending reset, yet it printed %q", line)
	}
	_, loc := bound4578Loc(t)
	req := clearRequest{Version: 1, SessionID: "s1", ResetID: "r1", StartedAt: at(0)}
	if err := writeClearRequest(loc, req); err != nil {
		t.Fatal(err)
	}
	if line := handleHookEvent(ctx, start); line != "" {
		t.Fatalf("the reset has not typed its clear yet (this is the conversation that asked), yet it printed %q", line)
	}
	req.ClearTypedAt = tstamp(time.Now().Add(-time.Minute))
	if err := writeClearRequest(loc, req); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{"startup", "resume", "compact"} {
		if line := handleHookEvent(ctx, []byte(`{"hook_event_name":"SessionStart","source":"`+src+`","cwd":"`+dir+`"}`)); line != "" {
			t.Fatalf("source %s printed %q", src, line)
		}
	}
	line := handleHookEvent(ctx, start)
	if sg, ok := readResetSignalAt(loc); !ok || sg.PointerPrintedAt == nil || sg.ResetID != "r1" {
		t.Fatalf("printing the pointer is stamped (a prompt first is recovery only then): %+v ok=%v", sg, ok)
	}
	if line != recoverLine || strings.Contains(line, "\n") || !strings.Contains(line, ".amalit/recover.md") {
		t.Fatalf("one line naming the file, got %q", line)
	}
	for _, other := range []string{"UserPromptSubmit", "Stop"} {
		if got := handleHookEvent(ctx, []byte(`{"hook_event_name":"`+other+`","cwd":"`+dir+`"}`)); got != "" {
			t.Errorf("%s printed %q", other, got)
		}
	}
	// a directory called recover.md is not a recover file
	if err := os.Remove(filepath.Join(dir, recoverFileRel)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, recoverFileRel), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := handleHookEvent(ctx, start); got != "" {
		t.Errorf("a directory counted as the recover file: %q", got)
	}
}

func bound4578Loc(t *testing.T) (string, bindingLoc) {
	t.Helper()
	l, err := locateBinding(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	return "", l
}

func hookRun4578(t *testing.T, stdin string) (out string, elapsed time.Duration) {
	t.Helper()
	io, in, o := output.Test()
	_ = in
	io.In = strings.NewReader(stdin)
	f := &cmdutil.Factory{IOStreams: io}
	cmd := newCmdSessionHook(f)
	cmd.SetArgs(nil)
	cmd.SetOut(o)
	cmd.SetErr(o)
	start := time.Now()
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("the hook returned %v: it exits 0 in every case", err)
	}
	return o.String(), time.Since(start)
}

func TestTheHookExitsZeroPrintsNothingAndIsFastWithNoBindingOrBadInput4578(t *testing.T) {
	plainDir1391(t) // a directory with no session binding
	for name, in := range map[string]string{
		"no binding, a real event":    `{"hook_event_name":"SessionStart","source":"clear"}`,
		"no binding, malformed":       `{"hook_event_name":`,
		"no binding, empty":           ``,
		"no binding, binary":          "\x00\x01\x02\xff",
		"no binding, an array":        `[1,2,3]`,
		"no binding, an unknown name": `{"hook_event_name":"Nope"}`,
	} {
		t.Run(name, func(t *testing.T) {
			best := time.Hour
			for i := 0; i < 3; i++ {
				out, d := hookRun4578(t, in)
				if out != "" {
					t.Fatalf("printed %q", out)
				}
				best = min(best, d)
			}
			if best > 100*time.Millisecond {
				t.Fatalf("took %v, want under 100ms", best)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(".", plainDirCacheName)); err == nil {
		t.Fatal("the hook created a binding cache in a directory with none")
	}
	// bound, but malformed input: still silent, and nothing recorded
	_, loc := bound4578(t)
	if out, _ := hookRun4578(t, `{"hook_event_name":`); out != "" {
		t.Fatalf("printed %q", out)
	}
	if hookFiredIn(loc, "s1") {
		t.Fatal("malformed input counted as the hook firing")
	}
}

// Victor: the newest stamp decides. A prompt after the Stop (a queued message starts the next turn) takes the stop back.
func TestAPromptAfterTheStopTakesTheTurnEndedStampBack4578(t *testing.T) {
	req := clearRequest{Version: 1, SessionID: "s1", ResetID: "r1", StartedAt: at(0)}
	sig, _ := stampResetSignal(req, resetSignal{}, hookEvent{Name: "Stop"}, at(time.Second))
	if sig.TurnStoppedAt == nil {
		t.Fatal("stopped")
	}
	sig, changed := stampResetSignal(req, sig, hookEvent{Name: "UserPromptSubmit"}, at(2*time.Second))
	if !changed || sig.TurnStoppedAt != nil {
		t.Fatalf("stopped, then submitted: the turn has not ended: %+v", sig)
	}
	sig, _ = stampResetSignal(req, sig, hookEvent{Name: "Stop"}, at(3*time.Second))
	if sig.TurnStoppedAt == nil {
		t.Fatal("stopped again: ended")
	}
}

// `session start` installs the hook for Claude Code only, tells on stderr when it wrote it, and a failure is a note,
// never a refusal.
func TestSessionStartInstallsTheHookForClaudeOnlyAndNeverRefuses4578(t *testing.T) {
	dir, _ := bound4578(t)
	var roots []string
	fail := false
	defer SetSessionHookInstaller(func(_ context.Context, root, exe string) (bool, error) {
		roots = append(roots, root)
		if fail {
			return false, errors.New("boom")
		}
		return true, nil
	})()
	io, _, errOut := output.Test()
	f := &cmdutil.Factory{IOStreams: io}
	installSessionHookAtStart(context.Background(), f, "codex")
	if len(roots) != 0 {
		t.Fatalf("a Codex start installed a hook: %v", roots)
	}
	installSessionHookAtStart(context.Background(), f, "claude-code")
	if len(roots) != 1 || !strings.HasPrefix(errOut.String(), "note: added the reset session hook") {
		t.Fatalf("roots %v, stderr %q", roots, errOut.String())
	}
	if r, _ := filepath.EvalSymlinks(roots[0]); r != func() string { d, _ := filepath.EvalSymlinks(dir); return d }() {
		t.Errorf("installed in %s, the bound directory is %s", roots[0], dir)
	}
	errOut.Reset()
	fail = true
	installSessionHookAtStart(context.Background(), f, "claude-code")
	if !strings.Contains(errOut.String(), "boom") || !strings.Contains(errOut.String(), "screen check") {
		t.Fatalf("a failure is a note: %q", errOut.String())
	}
}

// cli#4601: finding the recover file can run git, so it must run while no binding lock is held; a slow git then holds up
// nothing but the hook itself. The probe here takes the lock from another goroutine: it can only succeed when the hook's
// own call is not holding it.
func TestTheRecoverFileIsLookedForBeforeTheBindingLockIsTaken4601(t *testing.T) {
	dir, loc := bound4578(t)
	req := clearRequest{Version: 1, SessionID: "s1", ResetID: "r1", StartedAt: at(0), ClearTypedAt: tstamp(time.Now().Add(-time.Minute))}
	if err := writeClearRequest(loc, req); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".amalit"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, recoverFileRel), []byte("# recover\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls int
	var lockFree bool
	old := recoverProbe
	recoverProbe = func(ctx context.Context, cwd string) bool {
		calls++
		time.Sleep(50 * time.Millisecond) // a slow git
		done := make(chan struct{})
		go func() {
			_ = withBindingLockAt(loc, func(cacheHandle) error { close(done); return nil })
		}()
		select {
		case <-done:
			lockFree = true
		case <-time.After(2 * time.Second):
		}
		return old(ctx, cwd)
	}
	t.Cleanup(func() { recoverProbe = old })
	line := handleHookEvent(context.Background(), []byte(`{"hook_event_name":"SessionStart","source":"clear","cwd":"`+dir+`"}`))
	if calls != 1 || !lockFree {
		t.Fatalf("the probe ran %d times; the binding lock was free while it ran: %v", calls, lockFree)
	}
	if line != recoverLine {
		t.Fatalf("the pointer is still printed, got %q", line)
	}
	// events that cannot print the pointer do not pay for the probe
	calls = 0
	for _, in := range []string{`{"hook_event_name":"Stop","cwd":"` + dir + `"}`, `{"hook_event_name":"SessionStart","source":"resume","cwd":"` + dir + `"}`} {
		handleHookEvent(context.Background(), []byte(in))
	}
	if calls != 0 {
		t.Fatalf("the probe ran %d times for an event that cannot print the pointer", calls)
	}
}
