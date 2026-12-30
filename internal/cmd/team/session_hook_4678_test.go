//go:build !windows

package team

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4678 (Holger, QAQI a): a build running from the temp folder does not take over a live hook at `session start`;
// `session hook --install` still replaces it. Each test sets the temp folder itself (hookTempDir), so none depends on
// where the suite's own temp folder is.

// hook4678 is a worktree bound to a Claude session, the test binary as the running build, and a seam that counts the
// installs `session start` makes.
type hook4678 struct {
	dir      string
	exe      string
	installs int
}

func newHook4678(t *testing.T, tempHoldsTheRunningBuild bool) *hook4678 {
	t.Helper()
	dir, _ := bound4578(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := &hook4678{dir: dir, exe: exe}
	restore := SetSessionHookInstaller(func(context.Context, string, string) (bool, error) {
		h.installs++
		return true, nil
	})
	t.Cleanup(restore)
	old := hookTempDir
	t.Cleanup(func() { hookTempDir = old })
	if tempHoldsTheRunningBuild {
		hookTempDir = func() string { return filepath.Dir(exe) }
	} else {
		other := t.TempDir()
		hookTempDir = func() string { return other }
	}
	return h
}

func (h *hook4678) start(t *testing.T) string {
	t.Helper()
	io, _, errOut := output.Test()
	installSessionHookAtStart(context.Background(), &cmdutil.Factory{IOStreams: io}, "claude-code")
	return errOut.String()
}

// otherHook is an executable file outside the temp folder, and a hook for it in the worktree.
func (h *hook4678) otherHook(t *testing.T, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stable", "amalit")
	if hostpoller.UnderDir(p, hookTempDir()) {
		// The suite binary itself sits in the folder the test calls "temp" (go test -c -o /tmp/x), so a second binary made
		// under t.TempDir() would be inside it too, and the case would not be the one it names.
		t.Skip("the test binary runs from the temp folder, so no binary can be made outside it")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), mode); err != nil {
		t.Fatal(err)
	}
	if _, err := hostpoller.InstallSessionHook(context.Background(), h.dir, p); err != nil {
		t.Fatal(err)
	}
	return p
}

func (h *hook4678) settings(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(hostpoller.SessionHookFile(h.dir))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Case 1: the hook's binary exists, can be run and is outside the temp folder, and the running build is inside it:
// `session start` leaves the file as it is, says so on stderr and names the hook's binary.
func TestATempBuildLeavesALiveHookAlone4678(t *testing.T) {
	h := newHook4678(t, true)
	other := h.otherHook(t, 0o755)
	before := h.settings(t)
	// The installer is stubbed here, so the byte comparison below cannot fail by itself: installs == 0 is what carries the
	// case, and the comparison only shows the start did not write the file some other way.
	note := h.start(t)
	if h.installs != 0 {
		t.Fatalf("the temp build installed over a live hook (%d installs)", h.installs)
	}
	if string(h.settings(t)) != string(before) {
		t.Error("the settings file changed")
	}
	if !strings.Contains(note, other) || !strings.Contains(note, "session hook --install") {
		t.Errorf("the note must name the hook's binary and the way to replace it: %q", note)
	}
}

// Case 2: a build outside the temp folder (an installed one) takes over as before.
func TestABuildOutsideTheTempFolderStillTakesTheHookOver4678(t *testing.T) {
	h := newHook4678(t, false)
	h.otherHook(t, 0o755)
	h.start(t)
	if h.installs != 1 {
		t.Fatalf("installs = %d, want 1", h.installs)
	}
}

// Case 3: `session hook --install` replaces the live hook even from the temp build.
func TestInstallReplacesALiveHookFromATempBuild4678(t *testing.T) {
	h := newHook4678(t, true)
	other := h.otherHook(t, 0o755)
	io, _, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io}
	if err := runSessionHookCommand(context.Background(), f, false, true); err != nil {
		t.Fatal(err)
	}
	got := string(h.settings(t))
	if strings.Contains(got, other) || !strings.Contains(got, h.exe) {
		t.Errorf("--install must leave the hook running this build, not %s:\n%s", other, got)
	}
}

// A hook whose binary is gone, one that cannot be run, and one that sits inside the temp folder itself are replaced even
// by a temp build.
func TestATempBuildReplacesAHookThatCannotRun4678(t *testing.T) {
	for name, set := range map[string]func(t *testing.T, h *hook4678){
		"binary gone": func(t *testing.T, h *hook4678) {
			if err := os.Remove(h.otherHook(t, 0o755)); err != nil {
				t.Fatal(err)
			}
		},
		"not executable": func(t *testing.T, h *hook4678) { h.otherHook(t, 0o644) },
		"inside the temp folder": func(t *testing.T, h *hook4678) {
			p := filepath.Join(filepath.Dir(h.exe), "scratch-amalit-4678")
			if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(p) })
			if _, err := hostpoller.InstallSessionHook(context.Background(), h.dir, p); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHook4678(t, true)
			set(t, h)
			h.start(t)
			if h.installs != 1 {
				t.Fatalf("installs = %d, want 1: a hook that cannot run is replaced", h.installs)
			}
		})
	}
}

// A directory with an executable bit is not a binary that can be run, so a hook for one is replaced.
func TestATempBuildReplacesAHookForADirectory4678(t *testing.T) {
	h := newHook4678(t, true)
	other := h.otherHook(t, 0o755)
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	h.start(t)
	if h.installs != 1 {
		t.Fatalf("installs = %d, want 1: a directory is not a runnable hook binary", h.installs)
	}
}

// `--check` is asked about every other binary's live hook, one in the temp folder included: it reports what is installed,
// and only `session start` keeps a temp build out.
func TestCheckNamesAHookInsideTheTempFolderToo4678(t *testing.T) {
	h := newHook4678(t, true)
	p := filepath.Join(filepath.Dir(h.exe), "scratch-amalit-4678b")
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(p) })
	if _, err := hostpoller.InstallSessionHook(context.Background(), h.dir, p); err != nil {
		t.Fatal(err)
	}
	io, out, _ := output.Test()
	if err := runSessionHookCommand(context.Background(), &cmdutil.Factory{IOStreams: io, JSON: true}, true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), p) {
		t.Errorf("--check must name the other binary's hook even inside the temp folder: %s", out.String())
	}
}

// A person's own hooks and settings are never read as ours: a command that merely mentions the subcommand is no hook of
// this CLI, so a temp build neither leaves it as a reason to stay out nor touches it.
func TestAPersonsOwnHooksAreNeverTheReasonToStayOut4678(t *testing.T) {
	h := newHook4678(t, true)
	file := hostpoller.SessionHookFile(h.dir)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	own := map[string]any{"hooks": map[string]any{"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "/bin/echo '/bin/sh' team session hook"}}}}}, "model": "haiku"}
	raw, _ := json.Marshal(own)
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	h.start(t)
	if h.installs != 1 {
		t.Fatalf("installs = %d, want 1: only a hook of this CLI keeps a temp build out", h.installs)
	}
	if string(h.settings(t)) != string(raw) {
		t.Error("the start changed a person's own settings itself")
	}
}

// `--check` from the temp build says a hook for another binary is installed, and names its path.
func TestCheckNamesTheOtherBinarysHook4678(t *testing.T) {
	h := newHook4678(t, true)
	other := h.otherHook(t, 0o755)
	io, out, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io, JSON: true}
	if err := runSessionHookCommand(context.Background(), f, true, false); err != nil {
		t.Fatal(err)
	}
	var dto struct {
		Installed   bool    `json:"installed"`
		OtherBinary *string `json:"otherBinary"`
		Note        string  `json:"note"`
	}
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if dto.Installed || dto.OtherBinary == nil || *dto.OtherBinary != other || !strings.Contains(dto.Note, other) {
		t.Errorf("want installed=false, otherBinary=%s and a note that names it: %+v", other, dto)
	}
	// Nothing else installed: otherBinary is null.
	newHook4678(t, true)
	io2, out2, _ := output.Test()
	if err := runSessionHookCommand(context.Background(), &cmdutil.Factory{IOStreams: io2, JSON: true}, true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2.String(), `"otherBinary": null`) {
		t.Errorf("no hook at all: otherBinary must be null: %s", out2.String())
	}
}
