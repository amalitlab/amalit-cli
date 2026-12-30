//go:build !windows

package team

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4601 item 1, choice (a): the hook bakes in the stable link the user ran (a package manager's link survives an
// upgrade, its versioned target does not), and only when that name is this very binary.
func TestStableBinaryResolvesTheLinkTheUserRan4601(t *testing.T) {
	dir := t.TempDir()
	versioned := filepath.Join(dir, "Cellar", "amalit", "2.1.0", "bin", "amalit")
	if err := os.MkdirAll(filepath.Dir(versioned), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(versioned, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other", "amalit")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("y"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "bin", "amalit")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(versioned, link); err != nil {
		t.Fatal(err)
	}
	found := func(p string) func(string) (string, error) {
		return func(string) (string, error) { return p, nil }
	}
	failing := func(string) (string, error) { return "", os.ErrNotExist }
	for name, c := range map[string]struct {
		arg0 string
		look func(string) (string, error)
		want string
	}{
		"invoked by name through a link on PATH": {"amalit", found(link), link},
		"invoked by an absolute link":            {link, failing, link},
		"the name on PATH is another binary":     {"amalit", found(other), versioned},
		"the name is not on PATH":                {"amalit", failing, versioned},
		"no invoked name":                        {"", failing, versioned},
		"a relative PATH hit becomes absolute":   {"amalit", found(filepath.Join(dir, "bin", "..", "bin", "amalit")), link},
	} {
		t.Run(name, func(t *testing.T) {
			if got := stableBinary(versioned, c.arg0, c.look); got != c.want {
				t.Fatalf("stableBinary = %q, want %q", got, c.want)
			}
		})
	}
}

// P3: a prompt-first trigger_not_started says why in its receipt.
func TestPromptFirstWithNoPointerCarriesAReason4601(t *testing.T) {
	for name, c := range map[string]struct {
		pointer bool
		reason  string
	}{"no pointer": {false, reasonNoPointer}, "pointer printed": {true, ""}} {
		t.Run(name, func(t *testing.T) {
			fakeTyping(t, sent("i"))
			w := newWorld()
			w.prompt, w.pointer = true, c.pointer
			if got := w.run(t); got.Reason != c.reason {
				t.Fatalf("reason %q, want %q: %+v", got.Reason, c.reason, got)
			}
		})
	}
}

// P3: the real signal reader (not the test stub) ignores another reset's or another session's file, and sees this one.
func TestTheHelperReadsOnlyThisResetsSignalThroughTheRealPath4601(t *testing.T) {
	_, loc := bound4578(t)
	req := clearRequest{Version: 1, SessionID: "s1", ResetID: "r1", StartedAt: at(0), ClearTypedAt: tstamp(time.Now().Add(-time.Minute))}
	if err := writeClearRequest(loc, req); err != nil {
		t.Fatal(err)
	}
	sig := clearHelperDepsFor(&cmdutil.Factory{}, loc, req).signal
	if _, ok := sig(); ok {
		t.Fatal("no stamp file yet: nothing to read")
	}
	stamp := func(id, sess string) {
		t.Helper()
		fin := time.Now()
		err := withBindingLockAt(loc, func(h cacheHandle) error {
			return writeHandleJSON(h, resetSignalFile, resetSignal{Version: 1, ResetID: id, SessionID: sess, ClearFinishedAt: &fin})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	stamp("r0", "s1")
	if _, ok := sig(); ok {
		t.Fatal("an earlier reset's stamp ended the wait")
	}
	stamp("r1", "other")
	if _, ok := sig(); ok {
		t.Fatal("another session's stamp ended the wait")
	}
	stamp("r1", "s1")
	if got, ok := sig(); !ok || got.ClearFinishedAt == nil {
		t.Fatalf("this reset's own stamp must be read: %+v ok=%v", got, ok)
	}
}

// P3: SessionStart (clear), then a prompt, then the helper's read of the signal: the order the fresh conversation lives.
func TestSessionStartThenAPromptThenTheSignalRead4601(t *testing.T) {
	dir, loc := bound4578(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(dir, ".amalit"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, recoverFileRel), []byte("# recover\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed := time.Now().Add(-time.Minute)
	req := clearRequest{Version: 1, SessionID: "s1", ResetID: "r1", StartedAt: at(0), ClearTypedAt: &typed}
	if err := writeClearRequest(loc, req); err != nil {
		t.Fatal(err)
	}
	read := clearHelperDepsFor(&cmdutil.Factory{}, loc, req).signal
	// a prompt BEFORE the clear finished is not the fresh conversation's: it stamps nothing. The stamp file itself is
	// read (a zero value from a missing file would pass a nil check by itself): it must not exist yet.
	handleHookEvent(ctx, []byte(`{"hook_event_name":"UserPromptSubmit","cwd":"`+dir+`"}`))
	if sg, ok := readResetSignalAt(loc); ok {
		t.Fatalf("a prompt before SessionStart wrote a stamp: %+v", sg)
	}
	line := handleHookEvent(ctx, []byte(`{"hook_event_name":"SessionStart","source":"clear","cwd":"`+dir+`"}`))
	sg, ok := read()
	if !ok || sg.ClearFinishedAt == nil || sg.PointerPrintedAt == nil || sg.PromptSubmittedAt != nil || line != recoverLine {
		t.Fatalf("after SessionStart: %+v ok=%v line=%q", sg, ok, line)
	}
	handleHookEvent(ctx, []byte(`{"hook_event_name":"UserPromptSubmit","cwd":"`+dir+`"}`))
	sg, ok = read()
	if !ok || sg.PromptSubmittedAt == nil || sg.PromptSubmittedAt.Before(*sg.ClearFinishedAt) {
		t.Fatalf("the prompt after SessionStart must be stamped after it: %+v ok=%v", sg, ok)
	}
}

// P3: a stamp write that fails must not print the pointer (the helper would read "prompt first, pointer printed" and
// record cleared on a conversation that holds no pointer).
func TestAFailedStampWritePrintsNoPointer4601(t *testing.T) {
	dir, loc := bound4578(t)
	if err := os.MkdirAll(filepath.Join(dir, ".amalit"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, recoverFileRel), []byte("# recover\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed := time.Now().Add(-time.Minute)
	if err := writeClearRequest(loc, clearRequest{Version: 1, SessionID: "s1", ResetID: "r1", StartedAt: at(0), ClearTypedAt: &typed}); err != nil {
		t.Fatal(err)
	}
	// a directory where the stamp file goes: the write cannot land
	if err := os.MkdirAll(filepath.Join(loc.dir, resetSignalFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if line := handleHookEvent(context.Background(), []byte(`{"hook_event_name":"SessionStart","source":"clear","cwd":"`+dir+`"}`)); line != "" {
		t.Fatalf("the stamp was not written, yet the pointer printed: %q", line)
	}
}

func checkInstalled4601(t *testing.T) bool {
	t.Helper()
	io, out, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io, JSON: true}
	if err := runSessionHookCommand(context.Background(), f, true, false); err != nil {
		t.Fatal(err)
	}
	var dto sessionHookCheckDTO
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	return dto.Installed
}

// cli#4601, the stale-path case through the commands: a hook baked with a path that no longer exists reads as not
// installed, the next install repairs it, and the file then holds one session hook per event, never two.
func TestAStalePathHookIsReportedAndRepairedWithOneHookPerEvent4601(t *testing.T) {
	dir, _ := bound4578(t)
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hostpoller.InstallSessionHook(context.Background(), root, "/gone/Cellar/amalit/0.9.0/bin/amalit"); err != nil {
		t.Fatal(err)
	}
	if checkInstalled4601(t) {
		t.Fatal("a hook baked with a path that is gone was reported installed")
	}
	io, _, _ := output.Test()
	if err := runSessionHookCommand(context.Background(), &cmdutil.Factory{IOStreams: io, JSON: true}, false, true); err != nil {
		t.Fatal(err)
	}
	if !checkInstalled4601(t) {
		t.Fatal("the install did not repair the hook")
	}
	raw, err := os.ReadFile(hostpoller.SessionHookFile(root))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "team session hook"); n != 3 {
		t.Fatalf("%d session hook commands in the file, want 3 (one per event):\n%s", n, raw)
	}
	if strings.Contains(string(raw), "/gone/") {
		t.Fatalf("the stale path is still in the file:\n%s", raw)
	}
}

// A hook that an earlier release installed with the resolved path of THIS binary is still reported installed, and the
// installer leaves it alone.
func TestAnEarlierReleasesResolvedFormIsStillInstalled4601(t *testing.T) {
	dir, _ := bound4578(t)
	root, _ := filepath.EvalSymlinks(dir)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hostpoller.InstallSessionHook(context.Background(), root, resolved); err != nil {
		t.Fatal(err)
	}
	if !checkInstalled4601(t) {
		t.Fatal("the resolved form an earlier release baked in must read as installed")
	}
}

// runningBinary is what the hook bakes in: run under the name of a link to this binary, it is that link, not the target.
func TestRunningBinaryBakesInTheLinkItWasRunBy4601(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "amalit")
	if err := os.Symlink(self, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	old := os.Args[0]
	os.Args[0] = link
	t.Cleanup(func() { os.Args[0] = old })
	got, err := runningBinary()
	if err != nil || got != link {
		t.Fatalf("runningBinary = %q (%v), want the link %q", got, err, link)
	}
	exe, accept, err := hookBinaries()
	if err != nil || exe != link {
		t.Fatalf("hookBinaries exe = %q (%v)", exe, err)
	}
	if r, _ := filepath.EvalSymlinks(self); r != link && !slices.Contains(accept, r) {
		t.Fatalf("the resolved target %q must be an accepted form: %v", r, accept)
	}
}

// `session start` passes the accepted forms of this binary to the installer: run by a link, the resolved target is the form
// an earlier release baked in, and without it a start would downgrade or duplicate that hook (cli#4676 item 5). The seam
// used by most tests discards `accept`, so this one replaces the installer variable itself.
func TestSessionStartPassesTheAcceptedFormsToTheInstaller4676(t *testing.T) {
	bound4578(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "amalit")
	if err := os.Symlink(self, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	old := os.Args[0]
	os.Args[0] = link
	t.Cleanup(func() { os.Args[0] = old })
	var gotExe string
	var gotAccept []string
	prev := sessionHookInstaller
	t.Cleanup(func() { sessionHookInstaller = prev })
	sessionHookInstaller = func(_ context.Context, _, exe string, accept ...string) (bool, error) {
		gotExe, gotAccept = exe, accept
		return false, nil
	}
	io, _, _ := output.Test()
	installSessionHookAtStart(context.Background(), &cmdutil.Factory{IOStreams: io}, "claude-code")
	resolved, _ := filepath.EvalSymlinks(self)
	if gotExe != link || !slices.Contains(gotAccept, resolved) {
		t.Errorf("installer got exe=%q accept=%v, want the link %q with the resolved target %q accepted", gotExe, gotAccept, link, resolved)
	}
}
