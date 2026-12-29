//go:build unix

package cmd

// cli#4650 ask 1: every `coding pr` verb that takes a build task qualifies a bare handle from the worktree binding,
// as `readiness` already did, and where qualification is still needed the refusal prints the command to rerun.

import (
	"fmt"
	"strings"
	"testing"
)

func bareIdentity4650() map[string]string {
	return map[string]string{"TeamAppIdentity": identity3037(bound3037AppID, bound3037URN)}
}

// The handle each request carries: the value of the one variable that names the build task.
func sentTask4650(calls *[]call1831, op string) (string, int) {
	vars, n := opVars3037(calls, op)
	for _, k := range []string{"taskRef", "id"} {
		if v, ok := vars[k].(string); ok {
			return v, n
		}
	}
	return "", n
}

func TestEveryPRVerbQualifiesABareHandleFromTheBinding4650(t *testing.T) {
	for _, tc := range []struct {
		verb, op string
		argv     []string
		gh       bool
	}{
		{"freeze --head", "PRFreeze", []string{"coding", "pr", "freeze", "AT0.7", "--head", sha3037}, false},
		{"freeze --when-green", "PRTaskReferences", []string{"coding", "pr", "freeze", "AT0.7", "--when-green", "--timeout", "1s", "--poll-interval", "5ms"}, true},
		{"schedule", "PRSchedule", []string{"coding", "pr", "schedule", "AT0.7", "--slot", "local"}, false},
		{"seat", "PRSeat", []string{"coding", "pr", "seat", "AT0.7.1", "--slot", "local", "--head", sha3037}, false},
		{"verdict", "PRVerdict", []string{"coding", "pr", "verdict", "AT0.7.1", "--head", sha3037, "--verdict", "APPROVE"}, false},
		{"withdraw", "PRWithdraw", []string{"coding", "pr", "withdraw", "AT0.7.1", "--head", sha3037}, false},
		{"ready", "PRReady", []string{"coding", "pr", "ready", "AT0.7", "--head", sha3037}, false},
	} {
		t.Run(tc.verb, func(t *testing.T) {
			if tc.gh {
				installGH4448(t, ghSnapshot4448(headA4448, "OPEN", pending4448("build")))
			}
			calls, out, err := runBound3037(t, true, bareIdentity4650(), tc.argv...)
			got, n := sentTask4650(calls, tc.op)
			want := strings.Replace(bound3037Hnd, "AT0.7", tc.argv[3], 1)
			if n == 0 || got != want {
				t.Fatalf("%s: want the request to carry %q, got %q (%d calls, err %v)\n%s", tc.verb, want, got, n, err, out)
			}
		})
	}
}

// Where the binding cannot qualify (no worktree binding) the server's refusal still comes through, now with the
// command to rerun; a handle the server accepted is never touched.
func TestAPRRefusalToQualifyNamesTheRerunCommand4650(t *testing.T) {
	refusal := `{"errors":[{"message":"You belong to more than one App.","extensions":{"code":"TASK_HANDLE_QUALIFY"}}]}`
	for _, tc := range []struct {
		argv []string
		op   string
		want string
	}{
		{[]string{"coding", "pr", "freeze", "AT0.7", "--head", sha3037}, "PRFreeze", "amalit coding pr freeze --app <app> <task>"},
		{[]string{"coding", "pr", "ready", "AT0.7", "--head", sha3037}, "PRReady", "amalit coding pr ready --app <app> <task>"},
		{[]string{"coding", "pr", "readiness", "AT0.7", "--head", sha3037}, "PRReadiness", "amalit coding pr readiness --app <app> <task>"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			_, out, err := runBound3037(t, false, map[string]string{tc.op: refusal}, tc.argv...)
			text := out
			if err != nil {
				text += err.Error()
			}
			for _, w := range []string{"TASK_HANDLE_QUALIFY", tc.want} {
				if !strings.Contains(text, w) {
					t.Errorf("the refusal does not say %q:\n%s", w, text)
				}
			}
		})
	}
	// a qualified handle that is refused gets no rerun command: there is nothing to qualify
	_, out, err := runBound3037(t, false, map[string]string{"PRFreeze": refusal}, "coding", "pr", "freeze", "ama:agenttask:acme.com:dev-team:AT0.7", "--head", sha3037)
	if text := fmt.Sprint(out, err); strings.Contains(text, "rerun") {
		t.Errorf("a qualified handle is given no rerun command:\n%s", text)
	}
}
