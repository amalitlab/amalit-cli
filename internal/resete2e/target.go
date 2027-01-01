package resete2e

import (
	"fmt"
	"path/filepath"
	"strings"
)

// DisposablePrefix is what a disposable worker's name starts with. The run never resets, rebinds or touches a real worker.
const DisposablePrefix = "e2e-disposable-"

// Target is what a run is about to reset: a disposable worker, in a test App, in a scratch worktree.
type Target struct {
	Worker      string
	App         string // the App the worker is bound in
	TestApp     string // the one test App the run may use; App must be it
	Worktree    string
	ScratchRoot string
}

// Check refuses anything that is not disposable, with ReasonNotDisposable in the message. It is run before anything starts.
func (t Target) Check() error {
	refuse := func(why string) error { return fmt.Errorf("%s: %s", ReasonNotDisposable, why) }
	if !strings.HasPrefix(t.Worker, DisposablePrefix) || len(t.Worker) == len(DisposablePrefix) {
		return refuse("the worker's name does not start with " + DisposablePrefix)
	}
	if t.TestApp == "" {
		return refuse("no test App is named")
	}
	if t.App != t.TestApp {
		return refuse("the worker is not bound in the test App")
	}
	root := filepath.Clean(t.ScratchRoot)
	if t.ScratchRoot == "" || !filepath.IsAbs(root) || root == string(filepath.Separator) {
		return refuse("no scratch root")
	}
	if t.Worktree != filepath.Clean(t.Worktree) {
		return refuse("the worktree path is not clean")
	}
	if !strings.HasPrefix(t.Worktree, root+string(filepath.Separator)) {
		return refuse("the worktree is not inside the scratch root")
	}
	// A symlink must not carry the worktree out of the scratch root: when both exist, compare the real paths.
	if rw, err := filepath.EvalSymlinks(t.Worktree); err == nil {
		if rr, err := filepath.EvalSymlinks(root); err == nil && !strings.HasPrefix(rw, rr+string(filepath.Separator)) {
			return refuse("the worktree resolves outside the scratch root")
		}
	}
	return nil
}
