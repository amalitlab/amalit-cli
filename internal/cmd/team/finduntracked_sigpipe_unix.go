//go:build !windows

package team

import (
	"os"
	"os/signal"
	"syscall"
)

// brokenPipe is the channel SIGPIPE is delivered to; nothing reads it.
var brokenPipe = make(chan os.Signal, 1) // a full channel drops the signal

// ignoreBrokenPipe keeps a write to a closed stderr from killing the run: Go ends a process that writes to a
// broken pipe on fd 1 or 2 unless SIGPIPE is handled, and the progress lines (cli#4496) are now written
// between a claim's create and its mark. It is handled with Notify, not Ignore: an ignored signal is
// inherited by the adapter processes this run starts, a notified one is not. The write then fails with EPIPE,
// which the phase log ignores. The handling is kept until the process exits, not stopped when the run
// returns: the error the command returns is printed to stderr after that, and must not kill the process either.
func ignoreBrokenPipe() {
	signal.Notify(brokenPipe, syscall.SIGPIPE)
}
