//go:build !windows

package team

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func osGetpid() int { return os.Getpid() }

func mkStat(t *testing.T, root string, pid int, line string) {
	t.Helper()
	d := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "stat"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}
