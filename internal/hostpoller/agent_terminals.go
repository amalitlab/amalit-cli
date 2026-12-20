package hostpoller

// AgentTerminal ties one agent process in a worktree to the Orca terminal it
// runs in. Handle is "" when that cannot be shown.
type AgentTerminal struct {
	PID    int
	Handle string
}
