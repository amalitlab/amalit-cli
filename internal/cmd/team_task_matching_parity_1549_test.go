package cmd

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// cli#4311: the two human hashes were re-pinned for the scheme alone: the output
// is byte-identical to the old pin once ama: is read back as hrn:.
// Output hashes and create raw variables captured on fresh main2c468727.
// Initially captured on29c58a0b; the three JSON hashes were re-pinned against
// standalone main after1553 added finishBy:null. Human hashes/inputs unchanged.
// The GraphQL document adds selections; unchanged inputs/output are the contract.
// get json re-pinned for cli#1565: task get --json gains clonedFrom and clones (every
// other hash, and the create variables, are unchanged).
// list json re-pinned for cli#2734: list --json becomes the agentTasksPage object
// {tasks,total,hasMore} — a deliberate contract change, not drift.
// The three JSON hashes re-pinned for cli#3109: every task --json gains the
// additive isProject key (the project marker rides the shared task-record
// read). Human hashes and the create variables are unchanged — an ordinary
// create still omits the key.
// cli#3585 adds finishWithChild to get only; other hashes remain unchanged.
// get re-pinned for cli#3612: task get gains the "end conditions:" line and the
// endConditions key (get only; the fixture carries none, so "none" and []).
// get re-pinned for cli#4407: the "weight: unknown (older server)" line (the fixture is a server without the field; get json is unchanged, the key is absent).
// get re-pinned for cli#4030: the "waiting:" line ("none") and the waitingReason/waitingUntil keys (null).
func TestTaskMatching1549LegacyParity(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"create json", []string{"create", "example", "--json"}, "905a1c8268d19ba104c20fa87c13864d18653dad23147b771f59a112d29179e4"},
		{"create human", []string{"create", "example"}, "8bc2d86ee63c9e5d7030dcb22a3533c93529d4c86c0dacf107d46e793134ce0a"},
		{"get json", []string{"get", "task1", "--json"}, "29b6ad04a769e71530f7503bca04012a5e1678b913cfc59ec91a9f508baf23b5"},
		{"get human", []string{"get", "task1"}, "d76b0d376fb267b33c177688896f28050c737f63675b9a76dae2c2504f94efed"},
		{"list json", []string{"list", "--json"}, "e4e6c740a2ea7625fbf4455e4f4e06648104703b88c9fbcf7c76c5420a19ddea"},
		{"list human", []string{"list"}, "3c71a4bc659c06d265cf7ae92ea328587a6b9dbc11f14204a03db764f0df8090"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls, out, err := runTeamTask(t, taskResponses(), append([]string{"team", "task"}, tc.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			got := fmt.Sprintf("%x", sha256.Sum256([]byte(out)))
			if got != tc.want {
				t.Errorf("output sha256 %s", got)
			}
			for _, c := range *calls {
				if c.Op == "AgentTaskCreate" {
					if string(c.RawVars) != `{"input":{"appRef":"capp100000000000000000000","closeSessionWhenDone":null,"description":null,"parentTaskRef":null,"source":null,"startBy":null,"status":null,"tags":null,"title":"example"}}` {
						t.Fatalf("legacy variables changed: %s", c.RawVars)
					}
				}
			}
		})
	}
}
