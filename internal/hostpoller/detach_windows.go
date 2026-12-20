//go:build windows

package hostpoller

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func realPath(p string) (string, error) {
	r, err := filepath.EvalSymlinks(p)
	return strings.ToLower(r), err
}

// keyFileTooOpen: Windows ACLs are not mode bits; not checked there.
func keyFileTooOpen(os.FileInfo) bool { return false }

// processAlive: Windows has no signal-0 probe here; FindProcess opens a
// handle only for a live process.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	_ = p.Release()
	return true
}

// occupied cannot tell on Windows, and says so: worktree.remove reads the error as a refusal rather than "nobody works
// there" and removes nothing (hadron-cli#4166, approved by Holger for worktree.remove only). The reason goes to the
// server and carries no local path.
func occupied(string) (string, error) {
	return "", errors.New("cannot tell which processes work in the tree: this host has no process scan on Windows")
}

// occupiedForStart still reports none: worker.start is not covered by that approval, and it keeps working on
// Windows (hadron-cli#4166).
func occupiedForStart(string) (string, error) { return "", nil }
