package hostpoller

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// lastRegistered is the worktrees of the worker in the last registration.
func lastRegistered(t *testing.T, srv *fakeServer) []string {
	t.Helper()
	got := srv.regs[len(srv.regs)-1].Workers[0].Worktrees
	if got == nil {
		t.Fatal("worktrees must be an empty list, never null")
	}
	return got
}

// hadron-cli#3946: a host.yaml can list a worktree that is not on disk. The
// registration says which worktrees exist (cor:agt:070:01), so it leaves that
// one out, says so once, and lists it from the check-in after it appears.
func TestRegistrationLeavesOutAWorktreeThatIsNotOnDisk3946(t *testing.T) {
	p, srv, host := testPoller(t)
	iris := p.startCfg.Workers["iris"]
	iris.Worktrees = []string{"repo/iris", "repo/second"}
	p.startCfg.Workers["iris"] = iris
	second := p.startCfg.WorktreePath("repo/second")
	var omitted, back []string
	p.emit = func(e Event) {
		switch e.Kind {
		case "worktree-absent":
			omitted = append(omitted, e.Detail)
		case "worktree-present":
			back = append(back, e.Detail)
		}
	}
	for range 2 {
		step(t, p)
		if got := lastRegistered(t, srv); !slices.Equal(got, []string{"repo/iris"}) {
			t.Fatalf("registered %v, want only the worktree on disk", got)
		}
	}
	if len(omitted) != 1 || !strings.Contains(omitted[0], "repo/second") || !strings.Contains(omitted[0], "iris") || !strings.Contains(omitted[0], second) {
		t.Fatalf("the omission must be said once, naming the worker, the worktree and the path: %q", omitted)
	}

	host.mu.Lock()
	host.trees[second] = WorktreeState{Exists: true} // a plain directory, no .git
	host.mu.Unlock()
	step(t, p)
	if got := lastRegistered(t, srv); !slices.Equal(got, []string{"repo/iris", "repo/second"}) {
		t.Fatalf("registered %v, want the worktree that appeared", got)
	}
	if len(back) != 1 || !strings.Contains(back[0], "repo/second") {
		t.Fatalf("its return must be said once: %q", back)
	}

	// Gone again: said again.
	host.mu.Lock()
	delete(host.trees, second)
	host.mu.Unlock()
	step(t, p)
	if got := lastRegistered(t, srv); !slices.Equal(got, []string{"repo/iris"}) || len(omitted) != 2 {
		t.Fatalf("registered %v, omissions %q", got, omitted)
	}
}

// A worker none of whose worktrees exist still registers, with none.
func TestRegistrationKeepsAWorkerWithNoWorktreeOnDisk3946(t *testing.T) {
	p, srv, host := testPoller(t)
	host.mu.Lock()
	host.trees = map[string]WorktreeState{}
	host.mu.Unlock()
	step(t, p)
	if got := lastRegistered(t, srv); len(got) != 0 {
		t.Fatalf("registered %v", got)
	}
	if w := srv.regs[0].Workers[0].Worker; w != "iris" {
		t.Fatalf("worker = %q", w)
	}
}

// A worktree.create for a configured worktree that is not there makes it, and
// the next registration lists it once.
func TestCreatingAConfiguredAbsentWorktreeRegistersIt3946(t *testing.T) {
	p, srv, host := testPoller(t)
	dir := p.startCfg.WorktreePath("repo/iris")
	host.mu.Lock()
	delete(host.trees, dir)
	host.mu.Unlock()
	srv.batches = [][]Operation{{{ID: "o1", Type: OpWorktreeCreate, WorkerID: "id-iris",
		Args: map[string]any{"repo": "acme/repo", "baseBranch": "main", "branchName": "iris/x", "label": "iris"}}}}
	step(t, p)
	if got := lastRegistered(t, srv); len(got) != 0 {
		t.Fatalf("registered %v before it existed", got)
	}
	if r := only(t, srv); r.outcome != Succeeded || len(host.created) != 1 || filepath.Clean(host.created[0]) != filepath.Clean(dir) {
		t.Fatalf("create: %+v, %v", r, host.created)
	}
	step(t, p)
	if got := lastRegistered(t, srv); !slices.Equal(got, []string{"repo/iris"}) {
		t.Fatalf("registered %v", got)
	}
}
