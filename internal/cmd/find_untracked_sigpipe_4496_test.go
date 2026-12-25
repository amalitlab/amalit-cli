package cmd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// cli#4496 blind review F1: the progress lines are written to stderr while the run works, so a closed
// stderr pipe (`2>&1 | head`, a log shipper that exits) must not end the run by SIGPIPE, which Go raises on a
// broken pipe at fd 1 and 2. A run that dies there could leave a created-but-unmarked claim.
func TestCompiledBinaryClosedStderrDoesNotKillTheRun4496(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no SIGPIPE")
	}
	if testing.Short() {
		t.Skip("builds the binary and an adapter")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "amalit")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/amalitlab/amalit-cli/v2/cmd/amalit").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	adapter := filepath.Join(dir, "adapter")
	if out, err := exec.Command("go", "build", "-o", adapter, "../intake/testdata/adapter").CombinedOutput(); err != nil {
		t.Fatalf("build adapter: %v\n%s", err, out)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close() // nobody reads: every write to w is a broken pipe
	defer func() { _ = w.Close() }()

	cmd := exec.Command(bin, "team", "task", "find-untracked", "--adapter", adapter)
	cmd.Env = append(os.Environ(), "AMALIT_TOKEN=unused", "AMALIT_INTAKE_ADAPTER=", "HOME="+dir)
	cmd.Stderr = w
	err = cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			t.Fatalf("the run was killed by %v on a closed stderr", ws.Signal())
		}
	}
}
