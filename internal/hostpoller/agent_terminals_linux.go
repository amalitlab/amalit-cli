//go:build linux

package hostpoller

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
)

// WorktreeAgentTerminals names the terminal of each agent process in worktree.
// A process whose stat or environment cannot be read has no terminal.
func WorktreeAgentTerminals(ctx context.Context, worktree string) ([]AgentTerminal, error) {
	o, err := ProbeWorktreeAgents(ctx, worktree)
	if err != nil {
		return nil, err
	}
	out := make([]AgentTerminal, 0, len(o.PIDs))
	for _, pid := range o.PIDs {
		proc := "/proc/" + strconv.Itoa(pid)
		stat, serr := os.ReadFile(proc + "/stat")       // #nosec G304
		environ, eerr := os.ReadFile(proc + "/environ") // #nosec G304
		a := AgentTerminal{PID: pid}
		if serr == nil && eerr == nil {
			a.Handle = terminalOwner(string(stat), environ)
		}
		out = append(out, a)
	}
	return out, nil
}

// terminalOwner is the Orca terminal a process runs in, from its
// /proc/<pid>/stat line and environment: the handle Orca put there, and only
// for the foreground process group of a controlling terminal, since a detached
// child inherits the variable too.
func terminalOwner(stat string, environ []byte) string {
	if !foregroundOfItsTerminal(stat) {
		return ""
	}
	for _, kv := range bytes.Split(environ, []byte{0}) {
		if v, ok := strings.CutPrefix(string(kv), "ORCA_TERMINAL_HANDLE="); ok {
			return v
		}
	}
	return ""
}

// TerminalAtShell reports whether the terminal's own shell, and nothing else,
// runs in its foreground. False when that cannot be shown.
func TerminalAtShell(handle string) (bool, error) {
	return terminalAtShell("/proc", handle)
}

func terminalAtShell(root, handle string) (bool, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false, err
	}
	found := false
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		proc := root + "/" + e.Name()
		environ, eerr := os.ReadFile(proc + "/environ") // #nosec G304
		stat, serr := os.ReadFile(proc + "/stat")       // #nosec G304
		if eerr != nil || serr != nil || handle == "" || terminalOwner(string(stat), environ) != handle {
			continue
		}
		if !isTerminalShell(string(stat)) {
			return false, nil
		}
		found = true
	}
	return found, nil
}

// isTerminalShell: a /proc/<pid>/stat line of a shell that leads its session,
// as the one Orca starts in a terminal does and a script run in it does not.
func isTerminalShell(stat string) bool {
	open, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 1 || end < open {
		return false
	}
	switch strings.TrimPrefix(stat[open+1:end], "-") {
	case "bash", "zsh", "fish", "sh", "dash", "ksh":
	default:
		return false
	}
	f := strings.Fields(stat[end+1:])
	return len(f) > 3 && f[3] == strings.TrimSpace(stat[:open])
}
