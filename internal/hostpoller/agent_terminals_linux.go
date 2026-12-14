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
