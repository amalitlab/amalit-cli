//go:build !windows

package team

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A worktree's git dir is the same user's and git guards it, so this is NOT a security boundary (cli#4769): it is that a FIFO at
// the binding path is refused, not waited on, so a stray one cannot hang every command. Each read has its own timeout so a
// regression fails fast and never hangs CI.
func readWithin4769(t *testing.T, read func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- read() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited on a FIFO at the binding path")
		return nil
	}
}

func TestAFifoAtAWorktreesBindingPathIsRefusedNotWaitedOn4769(t *testing.T) {
	gitDir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(gitDir, BindingFileName), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() error{
		"readBindingIn": func() error { _, err := readBindingIn(bindingLoc{dir: gitDir}, true); return err },
		"readBindingFile": func() error {
			t.Setenv(GitDirEnv, gitDir)
			_, _, err := readBindingFile(context.Background())
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := readWithin4769(t, read)
			if err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Errorf("a FIFO must be refused as not a regular file, got %v", err)
			}
		})
	}
}

// Nothing else changes for a worktree's binding: a regular file reads as before, a missing one is no binding, and a link to a
// regular file (which git dirs may hold) is still followed.
func TestAWorktreesBindingReadsAsBefore4769(t *testing.T) {
	gitDir := t.TempDir()
	path := filepath.Join(gitDir, BindingFileName)
	if b, err := readBindingIn(bindingLoc{dir: gitDir}, true); err != nil || b != nil {
		t.Fatalf("no file is no binding: %+v %v", b, err)
	}
	if err := os.WriteFile(path, []byte(plantedBinding4763), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := readBindingIn(bindingLoc{dir: gitDir}, true)
	if err != nil || b == nil || b.SessionID != "sess-planted" {
		t.Fatalf("a regular file is read: %+v %v", b, err)
	}
	other := t.TempDir()
	if err := os.Symlink(path, filepath.Join(other, BindingFileName)); err != nil {
		t.Fatal(err)
	}
	if b, err := readBindingIn(bindingLoc{dir: other}, true); err != nil || b == nil {
		t.Errorf("a link to a regular file is still followed, as before: %+v %v", b, err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readBindingIn(bindingLoc{dir: gitDir}, true); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Errorf("a corrupt file is still reported corrupt: %v", err)
	}
}
