//go:build !linux

package hostpoller

import (
	"context"
	"errors"
)

// WorktreeAgentTerminals needs /proc.
func WorktreeAgentTerminals(context.Context, string) ([]AgentTerminal, error) {
	return nil, errors.New("an agent process can be tied to its terminal on Linux only")
}

// TerminalAtShell needs /proc.
func TerminalAtShell(string) (bool, error) {
	return false, errors.New("what runs in a terminal can be read on Linux only")
}
