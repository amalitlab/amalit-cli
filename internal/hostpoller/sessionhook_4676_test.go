//go:build !windows

package hostpoller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cli#4676: the stable-link decision looks at the running binary's own link, not at any link anywhere in its path; two
// hooks of this CLI for one event are not an installed hook; and the resolved-path comparison is pinned.

// layout4676 is a binary B at <real>/cellar/2.1.0/amalit, a stable link <real>/bin/amalit to it, and a link <home> to
// <real> so that every path under <home> passes through a symlinked parent.
type layout4676 struct {
	real, home                  string
	resolved, stable            string // under <real>
	viaHomeResolved, viaHomeBin string // the same two, reached through the symlinked parent
}

func newLayout4676(t *testing.T) layout4676 {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(base, "real")
	home := filepath.Join(base, "home")
	for _, d := range []string{filepath.Join(real, "cellar", "2.1.0"), filepath.Join(real, "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	l := layout4676{real: real, home: home}
	l.resolved = filepath.Join(real, "cellar", "2.1.0", "amalit")
	l.stable = filepath.Join(real, "bin", "amalit")
	if err := os.WriteFile(l.resolved, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(l.resolved, l.stable); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if err := os.Symlink(real, home); err != nil {
		t.Skip("no symlinks here:", err)
	}
	l.viaHomeResolved = filepath.Join(home, "cellar", "2.1.0", "amalit")
	l.viaHomeBin = filepath.Join(home, "bin", "amalit")
	return l
}

// Item 1: a versioned path reached through a symlinked parent is not a stable link, so it does not replace the stable-link
// hook. (The old test asked whether any part of the path is a link, and a symlinked /home made every path one.)
func TestAVersionedPathUnderASymlinkedParentKeepsTheStableLinkHook4676(t *testing.T) {
	l := newLayout4676(t)
	root := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), root, l.viaHomeBin); err != nil {
		t.Fatal(err)
	}
	if wrote, err := InstallSessionHook(t.Context(), root, l.viaHomeResolved); err != nil || wrote {
		t.Fatalf("the versioned path must leave the stable-link hook: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, root, l.viaHomeBin)
}

// A link that is a FOLDER still counts as stable (/opt/amalit/current/bin/amalit): the hook that names it is kept when the
// binary runs by its versioned path, and a resolved-path hook moves to it when it is what runs.
func TestAFolderLinkStillCountsAsStable4676(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	versioned := filepath.Join(base, "amalit", "2.1.0", "bin", "amalit")
	if err := os.MkdirAll(filepath.Dir(versioned), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(versioned, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(base, "amalit", "current")
	if err := os.Symlink(filepath.Join(base, "amalit", "2.1.0"), current); err != nil {
		t.Skip("no symlinks here:", err)
	}
	folderLinked := filepath.Join(current, "bin", "amalit")

	keep := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), keep, folderLinked); err != nil {
		t.Fatal(err)
	}
	if wrote, err := InstallSessionHook(t.Context(), keep, versioned); err != nil || wrote {
		t.Fatalf("the folder-link hook is kept when the versioned path runs: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, keep, folderLinked)

	move := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), move, versioned); err != nil {
		t.Fatal(err)
	}
	if wrote, err := InstallSessionHook(t.Context(), move, folderLinked); err != nil || !wrote {
		t.Fatalf("a resolved-path hook moves to the folder link: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, move, folderLinked)
}

// A resolved-path hook still moves to the stable link when the link is what runs, symlinked parent or not.
func TestAResolvedPathHookStillMovesToTheLinkUnderASymlinkedParent4676(t *testing.T) {
	l := newLayout4676(t)
	root := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), root, l.viaHomeResolved); err != nil {
		t.Fatal(err)
	}
	if wrote, err := InstallSessionHook(t.Context(), root, l.viaHomeBin); err != nil || !wrote {
		t.Fatalf("wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, root, l.viaHomeBin)
}

// Gate rule for item 1: when the running path and the installed hook's path both end in a link to one binary, the installed
// hook is kept; only a running path that ends in a link while the installed one does not replaces it.
func TestTwoStableLinksToOneBinaryKeepTheInstalledOne4676(t *testing.T) {
	l := newLayout4676(t)
	second := filepath.Join(l.real, "bin2", "amalit")
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(l.resolved, second); err != nil {
		t.Skip("no symlinks here:", err)
	}
	root := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), root, l.stable); err != nil {
		t.Fatal(err)
	}
	if wrote, err := InstallSessionHook(t.Context(), root, second); err != nil || wrote {
		t.Fatalf("a second link to the same binary must leave the installed link hook: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, root, l.stable)
}

// Item 4: the resolved-path comparison in sameBinary. A link hook for ANOTHER binary is never kept for this one, and a
// link hook that resolves to this binary is, with no accept list to say so.
func TestSameBinaryComparesWhatThePathsResolveTo4676(t *testing.T) {
	l := newLayout4676(t)
	other := filepath.Join(l.real, "cellar", "9.9.9", "amalit-other")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("y"), 0o755); err != nil {
		t.Fatal(err)
	}
	otherLink := filepath.Join(l.real, "bin", "amalit-other")
	if err := os.Symlink(other, otherLink); err != nil {
		t.Skip("no symlinks here:", err)
	}

	foreign := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), foreign, otherLink); err != nil {
		t.Fatal(err)
	}
	if wrote, err := InstallSessionHook(t.Context(), foreign, l.resolved); err != nil || !wrote {
		t.Fatalf("a link hook for another binary is replaced: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, foreign, l.resolved)

	mine := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), mine, l.stable); err != nil {
		t.Fatal(err)
	}
	if wrote, err := InstallSessionHook(t.Context(), mine, l.resolved); err != nil || wrote {
		t.Fatalf("a link hook that resolves to this binary is kept: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, mine, l.stable)
}

// The accept list names paths known to be this binary even when they do not resolve to it (not on disk, say): an installed
// link hook that is on it is kept. Ignoring the list inside sameBinary leaves the other tests green (BLIND P3-1).
func TestAnAcceptedLinkHookIsKept4676(t *testing.T) {
	l := newLayout4676(t)
	elsewhere := filepath.Join(l.real, "cellar", "9.9.9", "amalit-other")
	if err := os.MkdirAll(filepath.Dir(elsewhere), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(elsewhere, []byte("y"), 0o755); err != nil {
		t.Fatal(err)
	}
	named := filepath.Join(l.real, "bin", "named")
	if err := os.Symlink(elsewhere, named); err != nil {
		t.Skip("no symlinks here:", err)
	}
	root := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), root, named); err != nil {
		t.Fatal(err)
	}
	// Not accepted: it resolves to another binary, so it is replaced.
	other := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), other, named); err != nil {
		t.Fatal(err)
	}
	if wrote, err := InstallSessionHook(t.Context(), other, l.resolved); err != nil || !wrote {
		t.Fatalf("a link to another binary is replaced: wrote=%v err=%v", wrote, err)
	}
	// Accepted: the caller says the link is this binary, so it stays.
	if wrote, err := InstallSessionHook(t.Context(), root, l.resolved, named); err != nil || wrote {
		t.Fatalf("an accepted link hook is kept: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, root, named)
}

// Item 2: two hooks of this CLI for one event are not an installed hook; after an install there is one per event, and it
// is installed.
func TestTwoHooksForOneEventAreNotInstalled4676(t *testing.T) {
	root := t.TempDir()
	const old, cur = "/cellar/amalit/2.0.0/bin/amalit", "/opt/homebrew/bin/amalit"
	file := filepath.Join(root, claudeHookRel)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	groups := func(ev string, exes ...string) string {
		var parts []string
		for _, e := range exes {
			for _, h := range sessionHooks(e) {
				if h.event == ev {
					c, _ := json.Marshal(h.command)
					parts = append(parts, `{"hooks":[{"type":"command","command":`+string(c)+`}]}`)
				}
			}
		}
		return `"` + ev + `":[` + strings.Join(parts, ",") + `]`
	}
	write := func(exes ...string) {
		body := `{"hooks":{` + groups("SessionStart", exes...) + "," + groups("UserPromptSubmit", exes...) + "," + groups("Stop", exes...) + `}}`
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(cur)
	if has, err := HasSessionHook(root, cur); err != nil || !has {
		t.Fatalf("one hook per event is installed: has=%v err=%v", has, err)
	}
	write(old, cur)
	for _, ask := range [][]string{{cur}, {old}, {cur, old}} {
		if has, err := HasSessionHook(root, ask...); err != nil || has {
			t.Fatalf("two hooks per event must not read installed (asked %v): has=%v err=%v", ask, has, err)
		}
	}
	// Two hooks for ONE event only is the same.
	write(cur)
	b, _ := os.ReadFile(file)
	var cfg map[string]map[string][]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	var stopOld string
	for _, h := range sessionHooks(old) {
		if h.event == "Stop" {
			stopOld = h.command
		}
	}
	var dup map[string]any
	_ = json.Unmarshal([]byte(`{"hooks":[{"type":"command","command":`+mustJSON4676(stopOld)+`}]}`), &dup)
	cfg["hooks"]["Stop"] = append(cfg["hooks"]["Stop"], dup)
	nb, _ := json.Marshal(cfg)
	if err := os.WriteFile(file, nb, 0o600); err != nil {
		t.Fatal(err)
	}
	if has, err := HasSessionHook(root, cur); err != nil || has {
		t.Fatalf("a second hook on Stop alone must not read installed: has=%v err=%v", has, err)
	}
	if wrote, err := InstallSessionHook(t.Context(), root, cur, old); err != nil || !wrote {
		t.Fatalf("the install repairs it: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, root, cur)
	if has, err := HasSessionHook(root, cur); err != nil || !has {
		t.Fatalf("after the repair it is installed: has=%v err=%v", has, err)
	}
}

func mustJSON4676(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
