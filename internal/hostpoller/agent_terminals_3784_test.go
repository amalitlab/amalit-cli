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

// hadron-cli#3903: a tab is closed only when its own shell is in front.
func TestIsTerminalShell3903(t *testing.T) {
	for stat, want := range map[string]bool{
		"7 (bash) S 1 7 7 34816 7 0":   true,
		"7 (-zsh) S 1 7 7 34816 7 0":   true,
		"9 (bash) S 7 9 7 34816 9 0":   false, // a script run in the terminal
		"7 (claude) S 1 7 7 34816 7 0": false,
		"9 (a) (bash) S 7 9 7 1 9 0":   false,
		"7 (bash":                      false,
		"":                             false,
	} {
		if got := isTerminalShell(stat); got != want {
			t.Errorf("%q: %t", stat, got)
		}
	}
}
