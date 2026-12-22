package team

import "testing"

// cli#4284: a direct table test of sessionWorkerCell, the WORKER cell of both session tables, over each branch it
// has: a name, an empty name, an agent-only row with and without a label function, a row with an empty agent id, a
// row with only a worker id, and both idFallback values.
func TestSessionWorkerCell4284(t *testing.T) {
	str := func(s string) *string { return &s }
	label := func(id string) string { return "agent:LABEL(" + id + ")" }
	cases := []struct {
		name     string
		s        sessionDTO
		label    func(string) string
		fallback idFallback
		want     string
	}{
		{"a named worker", sessionDTO{WorkerName: str("Iris"), WorkerID: str("w1")}, label, withIDFallback, "Iris"},
		{"a named worker, no fallback", sessionDTO{WorkerName: str("Iris"), WorkerID: str("w1")}, label, noIDFallback, "Iris"},
		{"an empty name is a dash, whatever ids it has", sessionDTO{WorkerName: str(""), WorkerID: str("w1"), AgentID: str("a1")}, label, withIDFallback, "—"},
		{"an empty name with an agent id and no worker id is a dash", sessionDTO{WorkerName: str(""), AgentID: str("a1")}, label, withIDFallback, "—"},
		{"an agent-only row is labelled", sessionDTO{AgentID: str("a1")}, label, withIDFallback, "agent:LABEL(a1)"},
		{"an agent-only row is labelled with no fallback too", sessionDTO{AgentID: str("a1")}, label, noIDFallback, "agent:LABEL(a1)"},
		{"an agent-only row, no label function, falls back to the agent id", sessionDTO{AgentID: str("a1")}, nil, withIDFallback, "a1"},
		{"an agent-only row, no label function, no fallback", sessionDTO{AgentID: str("a1")}, nil, noIDFallback, "—"},
		{"an empty agent id is not an agent-only row", sessionDTO{AgentID: str("")}, label, withIDFallback, "—"},
		{"an empty agent id with a worker id shows the worker id", sessionDTO{AgentID: str(""), WorkerID: str("w1")}, label, withIDFallback, "w1"},
		{"a worker the caller cannot read shows its id", sessionDTO{WorkerID: str("w1"), AgentID: str("a1")}, label, withIDFallback, "w1"},
		{"a worker the caller cannot read, no fallback", sessionDTO{WorkerID: str("w1"), AgentID: str("a1")}, label, noIDFallback, "—"},
		{"nothing at all", sessionDTO{}, label, withIDFallback, "—"},
		{"nothing at all, no fallback", sessionDTO{}, nil, noIDFallback, "—"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sessionWorkerCell(c.s, c.label, c.fallback); got != c.want {
				t.Errorf("sessionWorkerCell = %q, want %q", got, c.want)
			}
		})
	}
}
