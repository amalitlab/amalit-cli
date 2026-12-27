package cmd

import (
	"strings"
	"testing"
)

// The one-off form of worker.start and worker.end cannot be issued with no --arg: the server's typed arguments are
// worker.start {worktree, family, taskId?} and worker.end {sessionId}, and the command adds the worker. The help must list
// them, so the operation can be issued as the help shows it.
func TestTeamHostIssueHelpListsTheWorkerOperationArguments3973(t *testing.T) {
	help := strings.Join(strings.Fields(cmdHelpOut(t, "team", "host", "issue")), " ")
	for _, want := range []string{
		"worker.start --arg worktree=… --arg family=…",
		"[--arg taskId=…]",
		"worker.end --arg sessionId=…",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("host issue help must list the arguments as %q:\n%s", want, help)
		}
	}
	for _, stale := range []string{"worker.start no --arg", "worker.end no --arg"} {
		if strings.Contains(help, stale) {
			t.Errorf("host issue help still says %q, but the command refuses either with no --arg", stale)
		}
	}
}

// The examples show each operation issued with its arguments, as the help lists them.
func TestTeamHostIssueExamplesShowTheWorkerOperations3973(t *testing.T) {
	help := strings.Join(strings.Fields(cmdHelpOut(t, "team", "host", "issue")), " ")
	for _, want := range []string{
		"team host issue worker.start --host orca1 --worker Jonas --arg worktree=",
		"--arg family=",
		"team host issue worker.end --host orca1 --worker Jonas --arg sessionId=",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("an example must show %q:\n%s", want, help)
		}
	}
}

// Issued as the help shows them, each operation goes out with exactly those arguments (the command adds the worker), and
// the optional taskId is accepted.
func TestTeamHostIssueSendsTheArgumentsTheHelpLists3973(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv []string
		want map[string]any
	}{
		{"worker.start", []string{"worker.start", "--arg", "worktree=amalitlab/hadron-cli/jonas-3", "--arg", "family=claude"},
			map[string]any{"worktree": "amalitlab/hadron-cli/jonas-3", "family": "claude"}},
		{"worker.start with taskId", []string{"worker.start", "--arg", "worktree=amalitlab/hadron-cli/jonas-3", "--arg", "family=claude", "--arg", "taskId=AT0.1.1"},
			map[string]any{"worktree": "amalitlab/hadron-cli/jonas-3", "family": "claude", "taskId": "AT0.1.1"}},
		{"worker.end", []string{"worker.end", "--arg", "sessionId=sess-1"}, map[string]any{"sessionId": "sess-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argv := append([]string{"team", "host", "issue"}, tc.argv...)
			argv = append(argv, "--host", "orca1", "--worker", "Jonas")
			calls, _, err := runTeamTask(t, hostResponses(), argv...)
			if err != nil {
				t.Fatal(err)
			}
			in := findCall(t, calls, "IssueHostOperation").Vars["input"].(map[string]any)
			got, _ := in["args"].(map[string]any)
			if len(got) != len(tc.want) {
				t.Fatalf("args = %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("args[%s] = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}
