//go:build !windows

package resete2e

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func scratchTarget(t *testing.T) Target {
	t.Helper()
	root := t.TempDir()
	return Target{Worker: "e2e-disposable-x", App: "a", TestApp: "a", Worktree: filepath.Join(root, "w"), ScratchRoot: root}
}

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "driver")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTheExecEnvDelegatesToTheDriverAndJudgesItsEvidence(t *testing.T) {
	ev, _ := json.Marshal(goodEvidence())
	log := filepath.Join(t.TempDir(), "log")
	d := script(t, `[ "$1" = supports ] && exit 0
echo "$1 $RESET_E2E_CASE $RESET_E2E_SHAPE $RESET_E2E_TOOL $RESET_E2E_WORKER" >> `+log+`
case "$CLAUDE_CONFIG_DIR" in */home-*/claude) ;; *) echo "config home not set: $CLAUDE_CONFIG_DIR" >> `+log+` ;; esac
if [ "$1" = reset ]; then cat <<'EOF'
`+string(ev)+`
EOF
fi
`)
	env := &ExecEnv{Driver: d, Timeout: 10 * time.Second, Tgt: scratchTarget(t)}
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHandStarted}, Tool: ToolCodex, Post: func(string) {}})
	if res.Passed != 1 {
		t.Fatalf("%+v", res)
	}
	b, _ := os.ReadFile(log)
	want := "start normal hand-started codex e2e-disposable-x\nreset normal hand-started codex e2e-disposable-x\ncleanup normal hand-started codex e2e-disposable-x\n"
	if strings.Contains(string(b), "config home not set") {
		t.Fatalf("the driver was not given a throwaway config home:\n%s", b)
	}
	if string(b) != want {
		t.Fatalf("driver calls:\n%s\nwant\n%s", b, want)
	}
}

func TestADriverThatReportsWhatTheJudgeDoesNotReadIsRefused(t *testing.T) {
	d := script(t, `[ "$1" = reset ] && echo '{"ScreenText":"x"}'
exit 0
`)
	env := &ExecEnv{Driver: d, Timeout: 10 * time.Second, Tgt: scratchTarget(t)}
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude, Post: func(string) {}})
	if res.Failed != 1 || res.Results[0].Reasons[0] != ReasonRunFailed {
		t.Fatalf("%+v", res)
	}
}

func TestACleanupFailureNeverHidesTheResult(t *testing.T) {
	ev, _ := json.Marshal(goodEvidence())
	d := script(t, `if [ "$1" = reset ]; then echo '`+string(ev)+`'; fi
[ "$1" = cleanup ] && exit 3
exit 0
`)
	var errs bytes.Buffer
	env := &ExecEnv{Driver: d, Timeout: 10 * time.Second, Stderr: &errs, Tgt: scratchTarget(t)}
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude, Post: func(string) {}})
	if res.Passed != 1 || !strings.Contains(errs.String(), "cleanup") {
		t.Fatalf("%+v / %q", res, errs.String())
	}
}

func TestTheShimBinaryPassesThroughAndFaultsByPlan(t *testing.T) {
	real := script(t, "echo \"real $*\"\n")
	logf := filepath.Join(t.TempDir(), "calls")
	plan, _ := Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultRefuse}}}.Encode()
	env := map[string]string{PlanEnv: plan, RealOrcaEnv: real, CallLogEnv: logf}
	get := func(k string) string { return env[k] }

	var out, errOut bytes.Buffer
	if code := RunShim(get, []string{"terminal", "list"}, &out, &errOut); code != 0 || out.String() != "real terminal list\n" {
		t.Fatalf("code %d out %q", code, out.String())
	}
	out.Reset()
	if code := RunShim(get, []string{"terminal", "send", "--text", "private words"}, &out, &errOut); code == 0 || out.Len() != 0 {
		t.Fatalf("a refused call: code %d out %q", code, out.String())
	}
	b, _ := os.ReadFile(logf)
	if string(b) != "terminal list\nterminal send refuse\n" {
		t.Fatalf("call log %q", b)
	}
	if strings.Contains(string(b), "private") {
		t.Fatal("the log carries argument text")
	}
	env[RealOrcaEnv] = ""
	if RunShim(get, []string{"x"}, &out, &errOut) != 2 {
		t.Fatal("a shim with no real orca must say so and fail")
	}
}

func TestTheNthFaultSpansTheShimProcessesOfOneRun(t *testing.T) {
	real := script(t, "echo \"real $*\"\n")
	logf := filepath.Join(t.TempDir(), "calls")
	plan, _ := Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultRefuse, Nth: 2}}}.Encode()
	env := map[string]string{PlanEnv: plan, RealOrcaEnv: real, CallLogEnv: logf}
	get := func(k string) string { return env[k] }
	var codes []int
	for i := 0; i < 3; i++ {
		var out, errOut bytes.Buffer
		codes = append(codes, RunShim(get, []string{"terminal", "send", "--text", "x"}, &out, &errOut))
	}
	if codes[0] != 0 || codes[1] == 0 || codes[2] != 0 {
		t.Fatalf("Nth 2 over three calls: exit codes %v (only the second is refused)", codes)
	}
	b, _ := os.ReadFile(logf)
	if string(b) != "terminal send\nterminal send refuse\nterminal send\n" {
		t.Fatalf("call log %q", b)
	}
}

func TestACombinationTheDriverDoesNotSupportIsSkippedNotFailed(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	d := script(t, `echo "$1" >> `+log+`
[ "$1" = supports ] && exit 64
exit 0
`)
	var posts []string
	env := &ExecEnv{Driver: d, Timeout: 10 * time.Second, Tgt: scratchTarget(t)}
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude, Post: func(l string) { posts = append(posts, l) }})
	if res.Skipped != 1 || res.Failed != 0 || res.Passed != 0 || len(posts) != 0 {
		t.Fatalf("%+v posts %v", res, posts)
	}
	if b, _ := os.ReadFile(log); string(b) != "supports\n" {
		t.Fatalf("the driver was asked for more than supports: %q", b)
	}
}
