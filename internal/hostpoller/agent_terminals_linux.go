//go:build linux

package hostpoller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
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

// terminalAtShell finds the shell by the handle in its environment, and what
// runs beside it by the terminal device in each stat line: a process can drop
// the handle or hide its environment, not its terminal (hadron-cli#3903). A
// process that ended while it was read is nothing; a stat that cannot be read
// proves nothing.
func terminalAtShell(root, handle string) (bool, error) {
	if handle == "" {
		return false, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false, err
	}
	front := map[string]int{} // processes in front, by terminal device
	shellTTY := ""
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		proc := root + "/" + e.Name()
		raw, err := os.ReadFile(proc + "/stat") // #nosec G304
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("process %s cannot be read, so what runs in the terminal is not known: %w", e.Name(), err)
		}
		stat := string(raw)
		tty, ok := ttyOf(stat)
		if !ok {
			return false, fmt.Errorf("process %s cannot be read, so what runs in the terminal is not known", e.Name())
		}
		if !foregroundOfItsTerminal(stat) {
			continue
		}
		front[tty]++
		environ, err := os.ReadFile(proc + "/environ") // #nosec G304
		if err != nil || terminalOwner(stat, environ) != handle {
			continue // counted above, whosever it is
		}
		if !isTerminalShell(stat) || shellTTY != "" {
			return false, nil // not a shell, or the handle is on two terminals
		}
		shellTTY = tty
	}
	return shellTTY != "" && front[shellTTY] == 1, nil
}

// ttyOf is the controlling terminal's device number in a /proc/<pid>/stat line,
// "0" for none. Not ok unless every field foregroundOfItsTerminal judges by is a
// number, since that answers false for a line it cannot read.
func ttyOf(stat string) (string, bool) {
	end := strings.LastIndexByte(stat, ')')
	f := strings.Fields(stat[end+1:])
	if end < 0 || len(f) < 6 {
		return "", false
	}
	for _, v := range []string{f[2], f[4], f[5]} { // pgrp, tty_nr, tpgid
		if _, err := strconv.Atoi(v); err != nil {
			return "", false
		}
	}
	return f[4], true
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
