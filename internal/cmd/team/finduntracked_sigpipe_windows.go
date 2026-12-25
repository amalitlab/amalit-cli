//go:build windows

package team

// ignoreBrokenPipe: Windows has no SIGPIPE; a write to a closed pipe is an ordinary error.
func ignoreBrokenPipe() func() { return func() {} }
