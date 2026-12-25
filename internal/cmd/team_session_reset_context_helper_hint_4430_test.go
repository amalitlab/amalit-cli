//go:build !windows

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
)

// cli#4430: session reset-context no longer reads session-exit-helper (cli#4418); a host that still has the file
// gets one stderr line per file saying so. The reset itself is unchanged.

// hintResult is what hintRun4430 saw: stderr, the config home, the error, and how many times the clear helper was started.
type hintResult struct {
	errOut string
	home   string
	err    error
	starts int
}

// hintRun4430 runs `team session reset-context` with each of dirs ("amalit", "hadron") holding a session-exit-helper
// file. The config home is set after testFactory, which chooses its own.
func hintRun4430(t *testing.T, dirs []string, args ...string) hintResult {
	t.Helper()
	return hintRunIn4430(t, func(t *testing.T, home string) {
		for _, d := range dirs {
			dir := filepath.Join(home, d)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "session-exit-helper"), []byte("/bin/true\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}, nil, args...)
}

// hintRunIn4430 is hintRun4430 with the files laid out by setup (it gets the config home) and an optional change to
// the root command before it runs.
func hintRunIn4430(t *testing.T, setup func(t *testing.T, home string), tweak func(root *cobra.Command), args ...string) hintResult {
	t.Helper()
	bindWorktree(t)
	t.Setenv(team.AgentPIDEnv, "")
	t.Setenv(team.OrcaTerminalHandleEnv, "term_c")
	stubOwnInput4142(t, "empty")
	url, _ := shedServer(t, nil)
	spy := &clearStart4142{}
	f, _ := testFactory(t)
	home := testConfigHome(t)
	setup(t, home)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	t.Cleanup(team.SetClearHelperStarterForTest(func(handle, checkpoint string) error { spy.calls++; return nil }))
	root := NewRootCmd(f)
	if tweak != nil {
		tweak(root)
	}
	root.SetArgs(append([]string{"team", "session", "reset-context", "--server", url}, args...))
	err := root.Execute()
	return hintResult{errOut: errOut.String(), home: home, err: err, starts: spy.calls}
}

// hintLines4430 are the hint lines: the ones carrying the hint's own text, not any line that mentions the file.
func hintLines4430(errOut string) []string {
	var got []string
	for _, l := range strings.Split(errOut, "\n") {
		if strings.Contains(l, "session-exit-helper") && strings.Contains(l, "is no longer used") {
			got = append(got, l)
		}
	}
	return got
}

// A file in either directory is named, once each, and the text says it is no longer used.
func TestResetContextNamesALeftoverHelperInEitherDirectory4430(t *testing.T) {
	for name, dirs := range map[string][]string{"amalit": {"amalit"}, "legacy hadron": {"hadron"}, "both": {"amalit", "hadron"}} {
		t.Run(name, func(t *testing.T) {
			r := hintRun4430(t, dirs)
			if r.err != nil {
				t.Fatalf("the reset must go ahead: %v", r.err)
			}
			if r.starts != 1 {
				t.Errorf("the hint must not stop the reset: the clear helper was started %d times, want 1", r.starts)
			}
			got := hintLines4430(r.errOut)
			if len(got) != len(dirs) {
				t.Fatalf("want one line per file (%d), got %d:\n%s", len(dirs), len(got), r.errOut)
			}
			// The order is the contract: the config directory (amalit) first, then the legacy one (hadron), and every
			// dirs slice above lists them in that order. Each line is also the whole hint, not only a mention of the file.
			for i, d := range dirs {
				want := filepath.Join(r.home, d, "session-exit-helper")
				wantLine := "amalit: team session reset-context: " + want + " is no longer used (a reset clears in place and runs no exit helper); you can delete it"
				if got[i] != wantLine {
					t.Errorf("line %d:\n got %q\nwant %q", i, got[i], wantLine)
				}
			}
		})
	}
}

// Nothing under --json (stderr stays clean for an agent that parses it) and nothing when no file exists.
func TestResetContextHelperHintIsSilentUnderJSONAndWhenAbsent4430(t *testing.T) {
	if r := hintRun4430(t, []string{"amalit", "hadron"}, "--json"); r.err != nil || len(hintLines4430(r.errOut)) != 0 || r.starts != 1 {
		t.Errorf("--json must print no hint and still reset (err=%v, starts=%d):\n%s", r.err, r.starts, r.errOut)
	}
	if r := hintRun4430(t, nil); r.err != nil || len(hintLines4430(r.errOut)) != 0 || r.starts != 1 {
		t.Errorf("no file, no hint, and still a reset (err=%v, starts=%d):\n%s", r.err, r.starts, r.errOut)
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

// --status and --print-prompt read or print and nothing else: neither is a reset, so neither says anything about a
// helper. This goes red if the hint moves to the top of RunE.
func TestResetContextHelperHintIsSilentOnStatusAndPrintPrompt4430(t *testing.T) {
	for _, mode := range []string{"--status", "--print-prompt"} {
		t.Run(mode, func(t *testing.T) {
			r := hintRun4430(t, []string{"amalit", "hadron"}, mode)
			if r.err != nil {
				t.Fatalf("%s: %v", mode, r.err)
			}
			if got := hintLines4430(r.errOut); len(got) != 0 {
				t.Errorf("%s must print no helper hint, got %v", mode, got)
			}
			if r.starts != 0 {
				t.Errorf("%s must start no clear helper, started %d", mode, r.starts)
			}
		})
	}
}

// When the config directory cannot be found at all (no XDG_CONFIG_HOME and no home), there is nothing to look in: no
// hint. The working directory holds a file of that name, which an unchecked error (an empty base joined to the name)
// would find.
func TestResetContextHelperHintSkipsAnUnresolvableConfigDir4430(t *testing.T) {
	r := hintRunIn4430(t, func(t *testing.T, home string) {
		cwd := t.TempDir()
		if err := os.WriteFile(filepath.Join(cwd, "session-exit-helper"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Chdir(cwd)
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("HOME", "")
	}, nil)
	if got := hintLines4430(r.errOut); len(got) != 0 {
		t.Errorf("no config directory, no hint: %v", got)
	}
}

// A symlink is followed the way a person's own tools follow it: a link to a file is a helper file (and is named by the
// path the config directory gives, not the target), a link to a directory is not, and a dangling link is a stat error.
func TestResetContextHelperHintFollowsSymlinks4430(t *testing.T) {
	t.Run("config directory is a symlink", func(t *testing.T) {
		r := hintRunIn4430(t, func(t *testing.T, home string) {
			real := filepath.Join(home, "real-config")
			if err := os.MkdirAll(real, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(real, "session-exit-helper"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, filepath.Join(home, "amalit")); err != nil {
				t.Fatal(err)
			}
		}, nil)
		got := hintLines4430(r.errOut)
		if len(got) != 1 || !strings.Contains(got[0], filepath.Join(r.home, "amalit", "session-exit-helper")) {
			t.Errorf("want one hint naming the path through the link, got %v", got)
		}
	})
	t.Run("the file is a symlink to a file", func(t *testing.T) {
		r := hintRunIn4430(t, func(t *testing.T, home string) {
			if err := os.MkdirAll(filepath.Join(home, "amalit"), 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(home, "elsewhere")
			if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(home, "amalit", "session-exit-helper")); err != nil {
				t.Fatal(err)
			}
		}, nil)
		if got := hintLines4430(r.errOut); len(got) != 1 {
			t.Errorf("a link to a file is a helper file: want one hint, got %v", got)
		}
	})
	t.Run("the file is a symlink to a directory or dangling", func(t *testing.T) {
		r := hintRunIn4430(t, func(t *testing.T, home string) {
			for d, target := range map[string]string{"amalit": filepath.Join(home, "somedir"), "hadron": filepath.Join(home, "missing")} {
				if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(home, d, "session-exit-helper")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(home, "somedir"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, nil)
		if got := hintLines4430(r.errOut); len(got) != 0 {
			t.Errorf("a link to a directory, or a dangling one, is not a helper file: %v", got)
		}
	})
}

// A host that points the legacy directory at the new one (a migration symlink) has ONE file, so one line, not two.
func TestResetContextHelperHintPrintsOnceWhenBothDirectoriesAreOne4430(t *testing.T) {
	r := hintRunIn4430(t, func(t *testing.T, home string) {
		if err := os.MkdirAll(filepath.Join(home, "amalit"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "amalit", "session-exit-helper"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(home, "amalit"), filepath.Join(home, "hadron")); err != nil {
			t.Fatal(err)
		}
	}, nil)
	got := hintLines4430(r.errOut)
	if len(got) != 1 || !strings.Contains(got[0], filepath.Join(r.home, "amalit", "session-exit-helper")) {
		t.Errorf("one file reached through two directories is one hint, naming the config directory's path: %v", got)
	}
}

// The hint's prefix is the command's own path, as every other line of this command is not (they are literals today):
// a binary under another name says its own name. For the ordinary name it is byte-identical to the literal.
func TestResetContextHelperHintPrefixIsTheCommandPath4430(t *testing.T) {
	r := hintRunIn4430(t, func(t *testing.T, home string) {
		if err := os.MkdirAll(filepath.Join(home, "amalit"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "amalit", "session-exit-helper"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}, func(root *cobra.Command) { root.Use = "othername" })
	got := hintLines4430(r.errOut)
	if len(got) != 1 || !strings.HasPrefix(got[0], "othername: team session reset-context: ") {
		t.Errorf("the prefix must come from the command path: %v", got)
	}
}
