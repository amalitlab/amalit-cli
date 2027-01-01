package resete2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeHost struct {
	t      *testing.T
	calls  []string
	status []string // the --status answers, in order
	home   string
	wt     string
}

func (f *fakeHost) run(_ context.Context, _ string, _ []string, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch {
	case name == "which":
		return []byte("/usr/bin/orca\n"), nil
	case name == "orca" && args[1] == "send" && strings.Contains(strings.Join(args, " "), "echo $$"):
		// the launch line: the shell in the terminal writes the pid file
		_ = os.WriteFile(filepath.Join(f.home, "agent.pid"), []byte("4242\n"), 0o600)
		dir := filepath.Join(f.home, "claude", "projects", "p")
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(filepath.Join(dir, "s-old.jsonl"), []byte(tsOld), 0o600)
	case name == "orca" && args[1] == "send" && strings.Contains(strings.Join(args, " "), "reset-context"):
		dir := filepath.Join(f.home, "claude", "projects", "p")
		_ = os.WriteFile(filepath.Join(dir, "s-new.jsonl"), []byte(tsNew), 0o600)
		_ = os.Chtimes(filepath.Join(dir, "s-new.jsonl"), time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	case name == "amalit" && args[2] == "whoami":
		return []byte(`{"sessionId":"sess-1","bindingPath":"/b/binding.json"}`), nil
	case name == "amalit" && args[2] == "reset-context":
		if len(f.status) == 0 {
			return []byte(`{"outcome":"none"}`), nil
		}
		s := f.status[0]
		if len(f.status) > 1 {
			f.status = f.status[1:]
		}
		return []byte(s), nil
	}
	return nil, nil
}

func newDriver(t *testing.T) (*Driver, *fakeHost, map[string]string) {
	home, wt := t.TempDir(), t.TempDir()
	f := &fakeHost{t: t, home: home, wt: wt, status: []string{
		`{"outcome":"none"}`,
		`{"resetId":"r1","outcome":"pending"}`,
		`{"resetId":"r1","outcome":"cleared","finishedAt":"2027-01-01T10:00:09Z","logFile":""}`,
	}}
	env := map[string]string{
		"RESET_E2E_TERMINAL": "term_x", "RESET_E2E_KEY_FILE": "/keys/e2e.key", "RESET_E2E_CONFIG_HOME": home,
		"RESET_E2E_WORKTREE": wt, "RESET_E2E_WORKER": "e2e-disposable-01", ToolEnv: "claude", ShapeEnv: string(ShapeHostOrca),
		PlanEnv: "", SwitchesEnv: "", "RESET_E2E_BIN": "/opt/reset-e2e",
	}
	d := &Driver{
		Getenv: func(k string) string { return env[k] }, Run: f.run, Sleep: func(time.Duration) {},
		PidAlive: func(pid int) bool { return pid == 4242 }, Poll: time.Millisecond, Wait: time.Second,
	}
	return d, f, env
}

func TestDriverStartLaunchesUnderTheThrowawayHomeAndNeverReadsTheKey(t *testing.T) {
	d, f, env := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var launch string
	for _, c := range f.calls {
		if strings.Contains(c, "echo $$") {
			launch = c
		}
	}
	for _, want := range []string{"CLAUDE_CONFIG_DIR='" + filepath.Join(env["RESET_E2E_CONFIG_HOME"], "claude") + "'", `ANTHROPIC_API_KEY="$(cat '/keys/e2e.key')"`, "exec claude --model", "cd '" + env["RESET_E2E_WORKTREE"] + "'"} {
		if !strings.Contains(launch, want) {
			t.Errorf("launch line lacks %q:\n%s", want, launch)
		}
	}
	w, err := os.ReadFile(filepath.Join(env["RESET_E2E_CONFIG_HOME"], "bin", "orca"))
	if err != nil || !strings.Contains(string(w), "'/opt/reset-e2e' orca-shim") {
		t.Fatalf("orca wrapper: %q %v", w, err)
	}
}

func TestDriverResetBuildsTheEvidenceTheJudgePasses(t *testing.T) {
	d, _, _ := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ev, err := d.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v := Judge(ev); !v.Pass() {
		t.Fatalf("a normal reset did not pass: %v\n%+v", v.Reasons, ev)
	}
	if ev.ResetID != "r1" || ev.Old.ID != "s-old" || ev.New.ID != "s-new" || ev.AgentPIDBefore != 4242 || ev.AgentPIDAfter != 4242 {
		t.Fatalf("%+v", ev)
	}
}

func TestDriverJudgesAChangedAgentProcessAndARemainingRecoverFile(t *testing.T) {
	d, f, _ := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	d.PidAlive = func(int) bool { return false }
	_ = os.MkdirAll(filepath.Join(f.wt, ".amalit"), 0o700)
	_ = os.WriteFile(filepath.Join(f.wt, ".amalit", "recover.md"), []byte("x"), 0o600)
	ev, err := d.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	v := Judge(ev)
	has := func(r Reason) bool {
		for _, x := range v.Reasons {
			if x == r {
				return true
			}
		}
		return false
	}
	if !has(ReasonAgentProcessChanged) || !has(ReasonRecoverFilePresent) {
		t.Fatalf("reasons %v", v.Reasons)
	}
}

func TestDriverRefusesWhatItCannotFill(t *testing.T) {
	for name, mut := range map[string]func(map[string]string){
		"not disposable": func(e map[string]string) { e["RESET_E2E_WORKER"] = "hugo" },
		"other tool":     func(e map[string]string) { e[ToolEnv] = "codex" },
		"other shape":    func(e map[string]string) { e[ShapeEnv] = string(ShapeSupervise) },
		"no terminal":    func(e map[string]string) { e["RESET_E2E_TERMINAL"] = "" },
	} {
		d, f, env := newDriver(t)
		mut(env)
		if err := d.Start(context.Background()); err == nil {
			t.Errorf("%s: started", name)
		}
		for _, c := range f.calls {
			if strings.Contains(c, "send") {
				t.Errorf("%s: typed into a terminal: %s", name, c)
			}
		}
	}
}

func TestDriverWaitsForTheNewResetNotAnEarlierOnesRecord(t *testing.T) {
	d, f, _ := newDriver(t)
	f.status = []string{
		`{"resetId":"r0","outcome":"cleared"}`, // the earlier reset, read before asking
		`{"resetId":"r0","outcome":"cleared"}`, // still the earlier one: not this reset's answer
		`{"resetId":"r1","outcome":"cleared"}`,
	}
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ev, err := d.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ev.ResetID != "r1" {
		t.Fatalf("judged the earlier reset %q", ev.ResetID)
	}
}
