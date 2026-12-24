package team

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// hadron-cli#4418: `session reset-context` types /clear and ends nothing, so its sources must hold no call that can
// signal a process. A behavioural test cannot pin this safely: a regression would signal the pid the host exported,
// and only a REAL ancestor (the test runner, a shell) proves the old code would have acted, which is exactly the
// process a failing test must never be able to kill. So the guard is static: the only allowed signal use is the
// liveness probe kill(pid, 0).
func TestResetContextSourcesHoldNoSignalCall4418(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	probe := regexp.MustCompile(`syscall\.Kill\([^,()]+,\s*0\)`)
	bad := regexp.MustCompile(`syscall\.Kill\(|\.Signal\(|SignalWithin|Pidfd|pidfd|Process\.Kill|killpg|syscall\.SIGTERM|syscall\.SIGKILL|os\.Interrupt`)
	scanned := 0
	for _, f := range files {
		base := filepath.Base(f)
		if strings.HasSuffix(base, "_test.go") || (base != "session_reset_context.go" && !strings.HasPrefix(base, "reset_context_")) {
			continue
		}
		scanned++
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			code, _, _ := strings.Cut(line, "//")
			code = probe.ReplaceAllString(code, "")
			if bad.MatchString(code) {
				t.Errorf("%s:%d can signal a process, and reset-context must end nothing: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if scanned < 4 {
		t.Fatalf("the guard scanned %d reset-context sources; the file set moved, fix the glob", scanned)
	}
}
