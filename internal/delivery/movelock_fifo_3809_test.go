//go:build unix

package delivery

import (
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A FIFO at the lock path is refused promptly, never waited on (PR #3824
// LOCAL F1, BLIND F2): a blocking open would hang the start before it could
// fail closed.
func TestMoveLockHeldRefusesAFIFOPromptly3809(t *testing.T) {
	tree, lockPath := moveTree(t)
	if err := unix.Mkfifo(lockPath, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := MoveLockHeld(tree); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a FIFO lock path must be an error, so the start fails closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("MoveLockHeld hung opening the FIFO %s", filepath.Base(lockPath))
	}
}
