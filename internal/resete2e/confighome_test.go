package resete2e

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// cli#4579 re-gate condition 2: the clause and hook cases run under a throwaway agent config directory and settings home,
// never the operator's real CLAUDE.md, AGENTS.md or settings, with a test that a run leaves the real ones byte-identical.

func TestAThrowawayHomeLivesInsideTheScratchRootAndIsRemoved(t *testing.T) {
	scratch := t.TempDir()
	h, err := NewConfigHome(scratch)
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Join(h.Env(), "\n")
	for _, k := range []string{"CLAUDE_CONFIG_DIR=", "CODEX_HOME=", "XDG_CONFIG_HOME="} {
		if !strings.Contains(env, k+h.Root) {
			t.Errorf("%s is not inside the throwaway home %s:\n%s", k, h.Root, env)
		}
	}
	if strings.Contains(env, "XDG_STATE_HOME") {
		t.Errorf("the worker's own credential lives under XDG_STATE_HOME; it must not be redirected:\n%s", env)
	}
	if !strings.HasPrefix(h.Root, scratch+string(filepath.Separator)) {
		t.Fatalf("the home %s is outside the scratch root %s", h.Root, scratch)
	}
	if err := os.WriteFile(filepath.Join(h.Root, "claude", "CLAUDE.md"), []byte("x"), 0o600); err != nil {
		t.Fatalf("the claude config directory does not exist: %v", err)
	}
	h.Cleanup()
	if _, err := os.Stat(h.Root); !os.IsNotExist(err) {
		t.Fatalf("the home was left behind: %v", err)
	}
}

func TestAHomeIsRefusedWithoutAScratchRoot(t *testing.T) {
	for _, root := range []string{"", "relative/dir", "/"} {
		if _, err := NewConfigHome(root); err == nil {
			t.Errorf("a home under %q was made", root)
		}
	}
}

func TestTheRealConfigFilesAreWatchedByteForByte(t *testing.T) {
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "CLAUDE.md"), filepath.Join(dir, "settings.json"), filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(a, []byte("clause"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := []string{a, b, c} // c does not exist: staying absent is also unchanged
	snap, err := SnapshotFiles(paths)
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Changed(paths); len(got) != 0 {
		t.Fatalf("nothing changed, yet %v", got)
	}
	edits := map[string]func(){
		"edited":   func() { _ = os.WriteFile(a, []byte("clause!"), 0o600) },
		"deleted":  func() { _ = os.Remove(b) },
		"created":  func() { _ = os.WriteFile(c, []byte("x"), 0o600) },
		"one byte": func() { _ = os.WriteFile(a, []byte("clausE"), 0o600) },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			_ = os.WriteFile(a, []byte("clause"), 0o600)
			_ = os.WriteFile(b, []byte("{}"), 0o600)
			_ = os.Remove(c)
			edit()
			if got := snap.Changed(paths); len(got) != 1 {
				t.Fatalf("changed = %v", got)
			}
		})
	}
}

func TestTheRealPathsAreTheOperatorsOwnInstructionAndSettingsFiles(t *testing.T) {
	got := RealConfigPaths("/home/op")
	for _, want := range []string{"/home/op/.claude/CLAUDE.md", "/home/op/.claude/settings.json", "/home/op/.codex/AGENTS.md", "/home/op/.codex/config.toml"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is not watched", want)
		}
	}
}

func TestARunThatTouchesTheRealConfigFails(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "CLAUDE.md")
	if err := os.WriteFile(real, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := &fakeEnv{evidence: map[string]Evidence{"normal": goodEvidence()}, onReset: func() { _ = os.WriteFile(real, []byte("changed by the run"), 0o600) }}
	var posts []string
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude,
		Post: func(s string) { posts = append(posts, s) }, RealPaths: []string{real}})
	if res.Failed != 1 || !slices.Contains(res.Results[0].Reasons, ReasonRealConfigTouched) || len(posts) != 1 {
		t.Fatalf("%+v %v", res, posts)
	}
	if strings.Contains(posts[0], "changed by the run") {
		t.Fatal("the post carries file text")
	}
}

func TestARunThatLeavesTheRealConfigAloneStillPasses(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "CLAUDE.md")
	_ = os.WriteFile(real, []byte("mine"), 0o600)
	env := &fakeEnv{evidence: map[string]Evidence{"normal": goodEvidence()}}
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude, Post: func(string) {}, RealPaths: []string{real}})
	if res.Passed != 1 {
		t.Fatalf("%+v", res)
	}
}

// Re-gate condition 6: the harness records the versions of Claude Code, Codex, Orca and the CLI and reports a change on the
// next run, pass or fail; a model-using case states its cost and the run keeps a daily cap.

func TestVersionsAreCollectedFromTheFourToolsAndSaved(t *testing.T) {
	seen := map[string]bool{}
	v := CollectVersions(func(name string, args ...string) (string, error) {
		seen[name] = true
		return name + " 9.9\n", nil
	})
	for _, k := range []string{"claude", "codex", "orca", "amalit"} {
		if !seen[k] || v[k] == "" {
			t.Errorf("%s version not collected: %v", k, v)
		}
	}
	p := filepath.Join(t.TempDir(), "state.json")
	if err := SaveState(p, State{Versions: v}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(p)
	if err != nil || got.Versions["claude"] != v["claude"] {
		t.Fatalf("%+v %v", got, err)
	}
	if st, err := LoadState(filepath.Join(t.TempDir(), "none.json")); err != nil || len(st.Versions) != 0 {
		t.Fatalf("a missing state is an empty one: %+v %v", st, err)
	}
}

func TestAMissingToolIsRecordedAsAbsentNotAnError(t *testing.T) {
	v := CollectVersions(func(name string, args ...string) (string, error) {
		if name == "codex" {
			return "", os.ErrNotExist
		}
		return "1\n", nil
	})
	if v["codex"] != "absent" {
		t.Fatalf("%v", v)
	}
}

func TestAChangeIsPostedOncePassOrFail(t *testing.T) {
	for _, pass := range []bool{true, false} {
		ev := goodEvidence()
		if !pass {
			ev.RecoverFilePresent = true
		}
		var posts []string
		Run(RunOptions{Env: &fakeEnv{evidence: map[string]Evidence{"normal": ev}}, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude,
			Post:     func(s string) { posts = append(posts, s) },
			Versions: Versions{"claude": "2"}, PrevVersions: Versions{"claude": "1"}})
		n := 0
		for _, p := range posts {
			if strings.Contains(p, "VERSIONS-CHANGED") && strings.Contains(p, "claude: 1 -> 2") {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("pass=%v: the change was posted %d times: %v", pass, n, posts)
		}
	}
}

func TestADailyCapStopsModelUsingRuns(t *testing.T) {
	st := State{}
	day := time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if !st.Allow(day, 3) {
			t.Fatalf("run %d was refused under a cap of 3", i+1)
		}
	}
	if st.Allow(day, 3) {
		t.Fatal("a fourth run was allowed under a cap of 3")
	}
	if !st.Allow(day.Add(24*time.Hour), 3) {
		t.Fatal("the next day starts again")
	}
	var open State
	for i := 0; i < 50; i++ {
		if !open.Allow(day, 0) {
			t.Fatal("a cap of 0 means no cap was set, and stops nothing")
		}
	}
}

func TestACappedRunIsReportedNotSilent(t *testing.T) {
	env := &fakeEnv{evidence: map[string]Evidence{"normal": goodEvidence()}}
	var posts []string
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal"), caseByID(t, "reply-dropped")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude,
		Post: func(s string) { posts = append(posts, s) }, Allow: func(Case) bool { return len(env.startedCases) < 1 }})
	if env.started != 1 {
		t.Fatalf("started %d under a cap of 1", env.started)
	}
	if res.Failed != 1 || !slices.Contains(res.Results[1].Reasons, ReasonDailyCapReached) || len(posts) != 1 {
		t.Fatalf("%+v %v", res, posts)
	}
}

func TestEveryCaseStatesWhetherItUsesAModel(t *testing.T) {
	n := 0
	for _, c := range Cases() {
		if c.ModelUse {
			n++
		}
		if c.ModelUse && c.Group == "other-callers" {
			t.Errorf("%s spends model use on a refusal check", c.ID)
		}
	}
	if n == 0 {
		t.Fatal("no case says it uses a model, so the cost statement has nothing to count")
	}
	if got := ModelCases(Cases()); got != n {
		t.Fatalf("ModelCases = %d, want %d", got, n)
	}
}
