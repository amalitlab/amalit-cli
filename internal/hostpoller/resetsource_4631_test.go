package hostpoller

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// hadron-cli#4631: the switch is the host record's resetWorktreeOnStart
// (amalit-server#9345), never a file; and a start that resets says what it resets.

func resetsOn(c *Config) bool {
	for _, w := range c.Workers {
		if w.resetsOnStart() {
			return true
		}
	}
	return false
}

func platformWith(set *bool) *Config {
	c := BuildPlatformConfig("app", PlatformSettings{}, []Assignment{{WorkerID: "w1", Workdir: "repo/w1", Family: "claude"}}, PlatformFacts{})
	c.ApplyResetWorktreeOnStart(set)
	return c
}

// A platform config nobody applied the host record's setting to resets nothing.
func TestPlatformConfigResetsNothingUntilTheHostRecordSaysSo4631(t *testing.T) {
	if resetsOn(BuildPlatformConfig("app", PlatformSettings{}, []Assignment{{WorkerID: "w1", Workdir: "repo/w1", Family: "claude"}}, PlatformFacts{})) {
		t.Fatal("a freshly built platform config must be off")
	}
}

func TestHostRecordSettingDecidesTheResetAtStart4631(t *testing.T) {
	on, off := true, false
	for name, tc := range map[string]struct {
		set  *bool
		want bool
	}{"true": {&on, true}, "false": {&off, false}, "null or unreadable": {nil, false}} {
		if got := resetsOn(platformWith(tc.set)); got != tc.want {
			t.Errorf("%s: resets = %v, want %v", name, got, tc.want)
		}
	}
}

// A leftover reset_on_start in host.yaml is read (the decoder refuses unknown keys) and ignored.
func TestLeftoverHostYamlResetKeyNeverTurnsTheResetOn4631(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "host.yaml")
	body := "app: app1\nworktrees_root: " + dir + "\n" +
		"workers:\n  iris:\n    family: claude\n    worktrees: [wt-iris]\n    reset_on_start: true\n" +
		"    launcher_profile: {family: claude, mode: long, account: acct}\n    disk_tmp: /tmp/reset-4631/iris\n" +
		"account_profiles:\n  acct: {bin: claude}\norca_launch:\n  orca_bin: /usr/bin/orca\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("a legacy key must still load: %v", err)
	}
	if resetsOn(c) {
		t.Fatal("reset_on_start in host.yaml turned the reset on; only the host record may")
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "reset_on_start is retired") {
		t.Fatalf("a leftover key must say it is ignored: %v", c.Warnings)
	}
}

func TestResetOutcomeNamesPathBranchAndBothCommits4631(t *testing.T) {
	origin, clone := resetRepo(t)
	left := gitIn(t, clone, "rev-parse", "HEAD")
	tip := advanceOrigin(t, origin)
	out, err := ResetWorktree(context.Background(), clone, resetNow)
	if err != nil || !out.Reset {
		t.Fatalf("%+v %v", out, err)
	}
	if out.Path != clone || out.Branch != "main" || out.From != left || out.To != tip || !out.Changed() {
		t.Fatalf("outcome %+v: want path %s, branch main, from %s, to %s", out, clone, left, tip)
	}
	s := out.Summary()
	for _, want := range []string{clone, "main", left[:12], tip[:12]} {
		if !strings.Contains(s, want) {
			t.Errorf("summary %q lacks %q", s, want)
		}
	}
}

func TestResetThatChangesNothingSaysSo4631(t *testing.T) {
	_, clone := resetRepo(t)
	gitIn(t, clone, "checkout", "-q", "--detach") // already detached at the base
	out, err := ResetWorktree(context.Background(), clone, resetNow)
	if err != nil || !out.Reset || out.Changed() {
		t.Fatalf("%+v %v", out, err)
	}
	if s := out.Summary(); !strings.Contains(s, "nothing changed") || !strings.Contains(s, clone) {
		t.Fatalf("summary %q must say nothing changed and name the path", s)
	}
}

// On a branch at the tip of origin/main the commit is the same but the worktree leaves its branch:
// that is not "nothing changed" (Victor's FIT on #4656).
func TestResetOffABranchAtTheSameCommitSaysItLeftTheBranch4631(t *testing.T) {
	_, clone := resetRepo(t)
	out, err := ResetWorktree(context.Background(), clone, resetNow)
	if err != nil || !out.Reset || !out.Changed() {
		t.Fatalf("%+v %v", out, err)
	}
	s := out.Summary()
	if strings.Contains(s, "nothing changed") || !strings.Contains(s, "left branch main, now detached") {
		t.Fatalf("summary %q", s)
	}
}

func TestResetOfADetachedHeadNamesIt4631(t *testing.T) {
	origin, clone := resetRepo(t)
	gitIn(t, clone, "checkout", "-q", "--detach")
	advanceOrigin(t, origin)
	out, _ := ResetWorktree(context.Background(), clone, resetNow)
	if out.Branch != "(detached HEAD)" {
		t.Fatalf("branch %q", out.Branch)
	}
}

// Condition 4: a reset creates and removes no worktree, branch or remote.
func TestResetCreatesAndRemovesNoWorktreeOrBranch4631(t *testing.T) {
	origin, clone := resetRepo(t)
	gitIn(t, clone, "branch", "keep")
	advanceOrigin(t, origin)
	// Only the worktree paths and the branch names: HEAD and the checked-out branch move by design.
	shape := func() string {
		var paths []string
		for _, l := range strings.Split(gitIn(t, clone, "worktree", "list", "--porcelain"), "\n") {
			if strings.HasPrefix(l, "worktree ") {
				paths = append(paths, l)
			}
		}
		return strings.Join(paths, "|") + "#" + gitIn(t, clone, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes") + "#" + gitIn(t, clone, "remote")
	}
	before := shape()
	if out, err := ResetWorktree(context.Background(), clone, resetNow); err != nil || !out.Reset {
		t.Fatalf("%+v %v", out, err)
	}
	if after := shape(); after != before {
		t.Fatalf("a reset changed the worktrees, branches or remotes:\n%s\n--\n%s", before, after)
	}
}

func TestStartLogsWhatItResetsAndWhenNothingChanges4631(t *testing.T) {
	for name, tc := range map[string]struct {
		out  ResetOutcome
		want []string
	}{
		"moved": {ResetOutcome{Reset: true, Path: "/w/iris", Branch: "main", From: strings.Repeat("a", 40), To: strings.Repeat("b", 40), Base: "origin/main (bbbbbbbbbbbb)"},
			[]string{"/w/iris", "main", strings.Repeat("a", 12), strings.Repeat("b", 12)}},
		"same": {ResetOutcome{Reset: true, Path: "/w/iris", Branch: "(detached HEAD)", From: strings.Repeat("b", 40), To: strings.Repeat("b", 40), Base: "origin/main (bbbbbbbbbbbb)"},
			[]string{"/w/iris", "nothing changed"}},
	} {
		p, srv, host := testPoller(t)
		withReset(p)
		var mu sync.Mutex
		var logged []Event
		p.emit = func(e Event) { mu.Lock(); logged = append(logged, e); mu.Unlock() }
		host.resetOut = tc.out
		srv.notDone["s1"] = 1
		srv.batches = [][]Operation{{startOp()}}
		step(t, p)
		mu.Lock()
		var detail string
		for _, e := range logged {
			if e.Kind == "reset" {
				detail = e.Detail
			}
		}
		mu.Unlock()
		for _, w := range tc.want {
			if !strings.Contains(detail, w) {
				t.Errorf("%s: host log %q lacks %q", name, detail, w)
			}
		}
	}
}
