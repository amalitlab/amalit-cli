package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// #4130: what the copy did is said on stderr, one line per copy and one per
// entry left out; a failed copy is exit 1 and says that nothing was run.
func TestMigrateFromHadronReports4130(t *testing.T) {
	var errOut strings.Builder
	err := migrateFromHadron(func() ([]config.Moved, error) {
		return []config.Moved{{
			What: "state", From: "/h/.local/state/hadron", To: "/h/.local/state/amalit",
			Skipped: []config.Skipped{{Path: "hosts/x/root.lock", Reason: "unreadable"}},
		}}, nil
	}, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"amalit: copied hadron's state from /h/.local/state/hadron to /h/.local/state/amalit",
		"amalit: not copied, unreadable: /h/.local/state/hadron/hosts/x/root.lock",
	} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr %q lacks %q", errOut.String(), want)
		}
	}

	errOut.Reset()
	err = migrateFromHadron(func() ([]config.Moved, error) { return nil, errors.New("copying: disk full") }, &errOut)
	if exitCodeFor(err) != exitcode.Error || !strings.Contains(err.Error(), "disk full") || !strings.Contains(err.Error(), "Nothing was run") {
		t.Fatalf("err = %v (exit %d), want exit 1 saying nothing was run", err, exitCodeFor(err))
	}
}

// The copy is wired into the binary before any command: it runs, speaks on
// stderr only (stdout stays the command's own --json), and a failed copy
// stops the command with exit 1 in the --json error shape.
func TestMigrateFromHadronFromTheBinary4130(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "amalit")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/amalit").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	cfg, state := t.TempDir(), t.TempDir()
	run := func(args ...string) (string, string, int) {
		cmd := exec.Command(bin, args...)
		var env []string
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "HADRON_") && !strings.HasPrefix(kv, "AMALIT_") && !strings.HasPrefix(kv, "XDG_") {
				env = append(env, kv)
			}
		}
		cmd.Env = append(env, "XDG_CONFIG_HOME="+cfg, "XDG_STATE_HOME="+state)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		var xe *exec.ExitError
		if errors.As(err, &xe) {
			code = xe.ExitCode()
		}
		return stdout.String(), stderr.String(), code
	}

	if err := os.MkdirAll(filepath.Join(cfg, "hadron"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "hadron", "config.toml"), []byte("org = \"acme.com\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := run("config", "list", "--json")
	if code != 0 || !json.Valid([]byte(stdout)) || !strings.Contains(stderr, "amalit: copied hadron's configuration and sign-in from ") {
		t.Fatalf("exit %d, stdout %q, stderr %q; want the copy on stderr and clean --json on stdout", code, stdout, stderr)
	}
	if got, err := os.ReadFile(filepath.Join(cfg, "amalit", "config.toml")); err != nil || string(got) != "org = \"acme.com\"\n" {
		t.Fatalf("amalit/config.toml = %q (%v)", got, err)
	}

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return // the failure leg needs POSIX permissions and a non-root user
	}
	// hadron's state directory cannot be listed: the copy fails, nothing runs.
	if err := os.MkdirAll(filepath.Join(state, "hadron"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(state, "hadron"), 0o700) })
	stdout, stderr, code = run("config", "list", "--json")
	var doc struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if code != exitcode.Error || json.Unmarshal([]byte(strings.TrimSpace(stdout+stderr)), &doc) != nil || !strings.Contains(doc.Error.Message, "Nothing was run") {
		t.Fatalf("exit %d, want exit 1 in the --json error shape: stdout %q stderr %q", code, stdout, stderr)
	}
	// A command that reads no settings is not held up by the failed copy.
	if vout, _, vcode := run("version", "--json"); vcode != 0 || !json.Valid([]byte(vout)) {
		t.Fatalf("version after a failed copy: exit %d, stdout %q", vcode, vout)
	}
	if _, err := os.Lstat(filepath.Join(state, "amalit")); !os.IsNotExist(err) {
		t.Fatalf("a failed copy left amalit's state directory (%v)", err)
	}
}
