//go:build linux

package hostpoller

import (
	"os"
	"path/filepath"
	"testing"
)

// hadron-cli#3903, LOCAL and BLIND F1 at 949550a0: the shell of a terminal does
// not prove that it is alone in front. A process in its foreground group counts
// whether or not its environment can be read or names the terminal.
func TestTerminalAtShell3903(t *testing.T) {
	const (
		handle = "PATH=/bin\x00ORCA_TERMINAL_HANDLE=term_1\x00"
		bare   = "PATH=/bin\x00"
		// A directory in place of the file: there, and not readable, also for root.
		unreadable = "<unreadable>"
		gone       = "<gone>"
	)
	type proc struct{ stat, env string }
	shell := proc{"7 (bash) S 1 7 7 34816 7 0", handle}
	for name, tc := range map[string]struct {
		procs map[string]proc
		want  bool
	}{
		"the shell alone": {map[string]proc{"7": shell}, true},
		"no such shell":   {map[string]proc{"7": {shell.stat, bare}}, false},
		"a peer with the handle": {map[string]proc{
			"7": shell, "9": {"9 (make) S 7 7 7 34816 7 0", handle}}, false},
		"a peer without the handle": {map[string]proc{
			"7": shell, "9": {"9 (make) S 7 7 7 34816 7 0", bare}}, false},
		"a peer whose environment is unreadable": {map[string]proc{
			"7": shell, "9": {"9 (sudo) S 7 7 7 34816 7 0", unreadable}}, false},
		"a peer read before the shell": {map[string]proc{
			"7": shell, "3": {"3 (make) S 7 7 7 34816 7 0", bare}}, false},
		"a process whose stat is unreadable": {map[string]proc{
			"7": shell, "9": {unreadable, bare}}, false},
		"a process whose stat is malformed": {map[string]proc{
			"7": shell, "9": {"9 (make", bare}}, false},
		"a process whose group is not a number": {map[string]proc{
			"7": shell, "9": {"9 (make) S 7 ? 7 34816 7 0", bare}}, false},
		"a process whose terminal is not a number": {map[string]proc{
			"7": shell, "9": {"9 (make) S 7 7 7 ? 7 0", bare}}, false},
		"a process whose foreground group is not a number": {map[string]proc{
			"7": shell, "9": {"9 (make) S 7 7 7 34816 ? 0", bare}}, false},
		"a job of its own without the handle": {map[string]proc{
			"7": {"7 (bash) S 1 7 7 34816 9 0", handle}, "9": {"9 (make) S 7 9 7 34816 9 0", bare}}, false},
		"a shell with the handle on a second terminal": {map[string]proc{
			"7": shell, "9": {"9 (bash) S 1 9 9 34817 9 0", handle}}, false},
		"a process that went while it was read": {map[string]proc{
			"7": shell, "9": {gone, gone}}, true},
		"another terminal's job": {map[string]proc{
			"7": shell, "9": {"9 (make) S 8 9 8 34817 9 0", unreadable}}, true},
		"a process without a terminal": {map[string]proc{
			"7": shell, "9": {"9 (sshd) S 1 9 9 0 -1 0", unreadable}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for pid, p := range tc.procs {
				for file, body := range map[string]string{"stat": p.stat, "environ": p.env} {
					path := filepath.Join(root, pid, file)
					dir := filepath.Dir(path)
					if body == unreadable {
						dir = path
					}
					if err := os.MkdirAll(dir, 0o750); err != nil {
						t.Fatal(err)
					}
					if body == unreadable || body == gone {
						continue
					}
					if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if got, err := terminalAtShell(root, "term_1"); got != tc.want {
				t.Errorf("at shell: %t (%v), want %t", got, err, tc.want)
			}
		})
	}
}
