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
