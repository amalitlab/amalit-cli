//go:build !windows

package team

import (
	"os/signal"
	"syscall"
	"testing"
)

// The handling must not be an ignore: an ignored SIGPIPE is inherited by every adapter process the run starts
// (blind review F1 of #4500, measured as SigIgn 0x1000 in the child).
func TestBrokenPipeHandlingIsNotInherited4496(t *testing.T) {
	if signal.Ignored(syscall.SIGPIPE) {
		t.Skip("the test process itself ignores SIGPIPE")
	}
	ignoreBrokenPipe()
	if signal.Ignored(syscall.SIGPIPE) {
		t.Fatal("SIGPIPE is ignored during the run, so adapters would inherit the ignore")
	}
}
