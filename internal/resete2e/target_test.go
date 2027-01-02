package resete2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestASymlinkedWorktreeCannotLeaveTheScratchRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	link := filepath.Join(root, "w")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("no symlinks here")
	}
	tg := Target{Worker: "e2e-disposable-x", App: "a", TestApp: "a", Worktree: link, ScratchRoot: root}
	if err := tg.Check(); err == nil || !strings.Contains(err.Error(), string(ReasonNotDisposable)) {
		t.Fatalf("a worktree that resolves outside the scratch root passed: %v", err)
	}
}
