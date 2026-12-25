//go:build !windows

package team

import (
	"os/signal"
	"syscall"
)

// ignoreBrokenPipe keeps a write to a closed stderr from killing the run: Go ends a process that writes to a
// broken pipe on fd 1 or 2 unless SIGPIPE is handled, and the progress lines (cli#4496) are now written
// between a claim's create and its mark. The write then fails with EPIPE, which the phase log ignores.
// The returned func restores the default.
func ignoreBrokenPipe() func() {
	signal.Ignore(syscall.SIGPIPE)
	return func() { signal.Reset(syscall.SIGPIPE) }
}
