package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
)

// cli#4430: session reset-context no longer reads session-exit-helper (cli#4418); a host that still has the file
// gets one stderr line per file saying so. The reset itself is unchanged.

// hintRun4430 runs `team session reset-context` with each of dirs ("amalit", "hadron") holding a session-exit-helper
// file, and returns stdout, stderr and the error. The config home is set after testFactory, which chooses its own.
func hintRun4430(t *testing.T, dirs []string, args ...string) (string, string, string, error) {
	t.Helper()
	bindWorktree(t)
	t.Setenv(team.AgentPIDEnv, "")
	t.Setenv(team.OrcaTerminalHandleEnv, "term_c")
	stubOwnInput4142(t, "empty")
	url, _ := shedServer(t, nil)
	spy := &clearStart4142{}
	f, out := testFactory(t)
	home := testConfigHome(t)
	for _, d := range dirs {
		dir := filepath.Join(home, d)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "session-exit-helper"), []byte("/bin/true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	t.Cleanup(team.SetClearHelperStarterForTest(func(handle, checkpoint string) error { spy.calls++; return nil }))
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "reset-context", "--server", url}, args...))
	err := root.Execute()
	return out.String(), errOut.String(), home, err
}

func hintLines4430(errOut string) []string {
	var got []string
	for _, l := range strings.Split(errOut, "\n") {
		if strings.Contains(l, "session-exit-helper") {
			got = append(got, l)
		}
	}
	return got
}

// A file in either directory is named, once each, and the text says it is no longer used.
func TestResetContextNamesALeftoverHelperInEitherDirectory4430(t *testing.T) {
	for name, dirs := range map[string][]string{"amalit": {"amalit"}, "legacy hadron": {"hadron"}, "both": {"amalit", "hadron"}} {
		t.Run(name, func(t *testing.T) {
			_, errOut, home, err := hintRun4430(t, dirs)
			if err != nil {
				t.Fatalf("the reset must go ahead: %v", err)
			}
			got := hintLines4430(errOut)
			if len(got) != len(dirs) {
				t.Fatalf("want one line per file (%d), got %d:\n%s", len(dirs), len(got), errOut)
			}
			for i, d := range dirs {
				want := filepath.Join(home, d, "session-exit-helper")
				if !strings.Contains(got[i], want) || !strings.Contains(got[i], "no longer used") {
					t.Errorf("line %d must name %s and say it is no longer used: %q", i, want, got[i])
				}
			}
		})
	}
}

// Nothing under --json (stderr stays clean for an agent that parses it) and nothing when no file exists.
func TestResetContextHelperHintIsSilentUnderJSONAndWhenAbsent4430(t *testing.T) {
	if _, errOut, _, err := hintRun4430(t, []string{"amalit", "hadron"}, "--json"); err != nil || len(hintLines4430(errOut)) != 0 {
		t.Errorf("--json must print no hint (err=%v):\n%s", err, errOut)
	}
	if _, errOut, _, err := hintRun4430(t, nil); err != nil || len(hintLines4430(errOut)) != 0 {
		t.Errorf("no file, no hint (err=%v):\n%s", err, errOut)
	}
}

// A stat error other than "does not exist" is ignored, and a directory of that name is not a helper file.
func TestResetContextHelperHintIgnoresStatErrorsAndDirectories4430(t *testing.T) {
	bindWorktree(t)
	t.Setenv(team.AgentPIDEnv, "")
	t.Setenv(team.OrcaTerminalHandleEnv, "term_c")
	stubOwnInput4142(t, "empty")
	url, _ := shedServer(t, nil)
	f, _ := testFactory(t)
	home := testConfigHome(t)
	// "amalit" is a file, so stat of amalit/session-exit-helper fails with ENOTDIR, not ENOENT.
	if err := os.WriteFile(filepath.Join(home, "amalit"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "hadron", "session-exit-helper"), 0o700); err != nil {
		t.Fatal(err)
	}
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	t.Cleanup(team.SetClearHelperStarterForTest(func(string, string) error { return nil }))
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reset-context", "--server", url})
	if err := root.Execute(); err != nil {
		t.Fatalf("a stat error must never change the result: %v", err)
	}
	if got := hintLines4430(errOut.String()); len(got) != 0 {
		t.Errorf("no hint for a stat error or a directory: %v", got)
	}
}
