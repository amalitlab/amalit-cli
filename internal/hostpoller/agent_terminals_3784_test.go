//go:build linux

package hostpoller

import "testing"

// hadron-cli#3784: a screen proves only the terminal it was read from. The
// process is tied to it by the handle Orca puts in the terminal's environment,
// and only while it is that terminal's foreground process group.
func TestTerminalOwner3784(t *testing.T) {
	// pid (comm) state ppid pgrp session tty_nr tpgid
	const fg = "7 (claude) S 1 7 3 34816 7 0"
	env := []byte("PATH=/bin\x00ORCA_TERMINAL_HANDLE=term_1\x00")
	for name, tc := range map[string]struct {
		stat string
		env  []byte
		want string
	}{
		"foreground with a handle": {fg, env, "term_1"},
		"no controlling terminal":  {"7 (claude) S 1 7 7 0 -1 0", env, ""},
		"not the foreground group": {"7 (claude) S 1 7 3 34816 9 0", env, ""},
		"no handle":                {fg, []byte("PATH=/bin\x00"), ""},
		"unreadable stat":          {"7 (claude", env, ""},
	} {
		if got := terminalOwner(tc.stat, tc.env); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
