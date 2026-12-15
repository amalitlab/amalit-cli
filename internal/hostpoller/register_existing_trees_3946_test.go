package hostpoller

import (
	"context"
	"errors"
	"io/fs"
	"os"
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

// treeEvents records the worktree events of p, one "<kind> <worktree>" each.
func treeEvents(p *Poller) *[]string {
	got := &[]string{}
	p.emit = func(e Event) {
		if strings.HasPrefix(e.Kind, "worktree-") {
			_, rest, _ := strings.Cut(e.Detail, ": worktree ")
			token, _, _ := strings.Cut(rest, " ")
			*got = append(*got, e.Kind+" "+token)
		}
	}
	return got
}

// An event speaks of a registration, so it is said once that has succeeded: a
// failed one says nothing, and the retry still does (blind review F1).
func TestWorktreeEventsWaitForTheRegistration3946(t *testing.T) {
	p, srv, host := testPoller(t)
	got := treeEvents(p)
	dir := p.startCfg.WorktreePath("repo/iris")
	fail := func(want ...string) {
		t.Helper()
		srv.registerErr = errors.New("unavailable")
		if err := p.Step(context.Background()); err == nil {
			t.Fatal("want the registration error")
		}
		srv.registerErr = nil
		if !slices.Equal(*got, want) {
			t.Fatalf("a failed registration said %q, want %q", *got, want)
		}
	}
	host.mu.Lock()
	was := host.trees[dir]
	delete(host.trees, dir)
	host.mu.Unlock()
	fail()
	step(t, p)
	host.mu.Lock()
	host.trees[dir] = was
	host.mu.Unlock()
	fail("worktree-absent repo/iris")
	step(t, p)
	step(t, p)
	if want := []string{"worktree-absent repo/iris", "worktree-present repo/iris"}; !slices.Equal(*got, want) {
		t.Fatalf("said %q, want %q", *got, want)
	}
}

// A registration that succeeds can still leave a worker out. The return of its
// worktree is then said as what this host found and lists, never as registered
// (blind delta N1); the refusal has its own event.
func TestAWorktreeBackWhileItsWorkerIsRefusedIsNotCalledRegistered3946(t *testing.T) {
	p, srv, host := testPoller(t)
	refused := []RefusedWorker{{Worker: "iris", Code: "NOT_ASSIGNED_TO_HOST"}}
	p.server = &refusingServer{fakeServer: srv, sets: [][]RefusedWorker{refused, refused, nil}}
	var said []string
	p.emit = func(e Event) {
		if e.Kind == "worktree-present" || strings.HasPrefix(e.Kind, "worker-refus") {
			said = append(said, e.Kind)
		}
		if e.Kind == "worktree-present" && (!strings.Contains(e.Detail, "is on disk now, so this host lists it") || strings.Contains(e.Detail, "registered") || strings.Contains(e.Detail, "in the registration")) {
			t.Errorf("claims more than this host knows: %s", e.Detail)
		}
	}
	dir := p.startCfg.WorktreePath("repo/iris")
	host.mu.Lock()
	was := host.trees[dir]
	delete(host.trees, dir)
	host.mu.Unlock()
	step(t, p) // absent, refused
	host.mu.Lock()
	host.trees[dir] = was
	host.mu.Unlock()
	step(t, p) // back, still refused
	step(t, p) // accepted
	if want := []string{"worker-refused", "worktree-present", "worker-refusals-cleared"}; !slices.Equal(said, want) {
		t.Fatalf("said %q, want %q", said, want)
	}
}

// A worktree, or its worker, that leaves the configuration is forgotten: back
// in it and still absent it is said again, and back on disk it is no return
// (blind review F3).
func TestAWorktreeOutOfTheConfigurationIsForgotten3946(t *testing.T) {
	for _, what := range []string{"worktree", "worker"} {
		t.Run(what, func(t *testing.T) {
			p, _, host := testPoller(t)
			got := treeEvents(p)
			iris := p.startCfg.Workers["iris"]
			with, without := iris, iris
			with.Worktrees, without.Worktrees = []string{"repo/iris", "repo/second"}, []string{"repo/iris"}
			in := func() { p.startCfg.Workers["iris"] = with }
			out := func() {
				p.startCfg.Workers["iris"] = without
				if what == "worker" {
					delete(p.startCfg.Workers, "iris")
				}
			}
			in()
			step(t, p)
			out()
			step(t, p)
			in()
			step(t, p)
			if want := []string{"worktree-absent repo/second", "worktree-absent repo/second"}; !slices.Equal(*got, want) {
				t.Fatalf("said %q, want %q", *got, want)
			}
			out()
			step(t, p)
			host.mu.Lock()
			host.trees[p.startCfg.WorktreePath("repo/second")] = WorktreeState{Exists: true}
			host.mu.Unlock()
			in()
			step(t, p)
			if len(*got) != 2 {
				t.Fatalf("a worktree new to the configuration is no return: %q", *got)
			}
		})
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

// A worktree that cannot be checked is left out, and said as that and not as
// absent: it may be there. Found absent afterwards, it is said again (blind
// review F2).
func TestAWorktreeThatCannotBeCheckedIsNotCalledAbsent3946(t *testing.T) {
	for name, cause := range map[string]error{"permission": fs.ErrPermission, "I/O": errors.New("input/output error")} {
		t.Run(name, func(t *testing.T) {
			p, srv, host := testPoller(t)
			got := treeEvents(p)
			set := func(err error) { host.mu.Lock(); host.dirErr = err; host.mu.Unlock() }
			set(&fs.PathError{Op: "stat", Path: "/x", Err: cause})
			step(t, p)
			step(t, p)
			if trees := lastRegistered(t, srv); len(trees) != 0 {
				t.Fatalf("registered %v", trees)
			}
			set(fs.ErrNotExist)
			step(t, p)
			set(nil)
			step(t, p)
			if want := []string{"worktree-unchecked repo/iris", "worktree-absent repo/iris", "worktree-present repo/iris"}; !slices.Equal(*got, want) {
				t.Fatalf("said %q, want %q", *got, want)
			}
		})
	}
}

// What counts as there, on a real disk: any directory, a plain one or one
// reached by a symlink included; not a file, and not a dangling link. A path
// that cannot be followed is neither there nor absent.
func TestCheckDirectoryOnDisk3946(t *testing.T) {
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, name) }
	if err := os.Mkdir(at("plain"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at("file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	there := func(err error) bool { return err == nil }
	unchecked := func(err error) bool { return err != nil && !DirectoryAbsent(err) }
	for _, c := range []struct {
		name, linkTo string
		want         func(error) bool
	}{
		{"plain", "", there},
		{"missing", "", func(err error) bool { return errors.Is(err, fs.ErrNotExist) && DirectoryAbsent(err) }},
		{"file", "", func(err error) bool { return errors.Is(err, ErrNotDirectory) && DirectoryAbsent(err) }},
		{"file/below", "", DirectoryAbsent}, // nothing can be below a file
		{"link", "plain", there},
		{"dangling", "nowhere", DirectoryAbsent},
		{"loop", "loop", unchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.linkTo != "" {
				if err := os.Symlink(at(c.linkTo), at(c.name)); err != nil {
					t.Skipf("symlinks: %v", err)
				}
			}
			if err := (ExecHost{}).CheckDirectory(at(c.name)); !c.want(err) {
				t.Errorf("CheckDirectory: %v", err)
			}
		})
	}
}

// A host that runs from the platform registers what Orca lists; this check is
// the host.yaml host's, whose list nobody else has verified.
func TestAPlatformHostRegistersWhatOrcaLists3946(t *testing.T) {
	fx := newPlatform3237(t, iris3237())
	fx.tree("r1", "/orca/hadron-cli/iris")
	fx.host.mu.Lock()
	delete(fx.host.trees, "/orca/hadron-cli/iris")
	fx.host.mu.Unlock()
	step(t, fx.p)
	if got := fx.lastReg().Workers[0].Worktrees; !slices.Equal(got, []string{"hadron-cli/iris"}) {
		t.Fatalf("registered %v", got)
	}
}
