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
