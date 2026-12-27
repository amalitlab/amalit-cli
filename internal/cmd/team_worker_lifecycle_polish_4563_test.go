package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4563 (the #4551 reviews): a direct worker reference needs no App and no binding, so it works from a directory
// that is not a git worktree; a NAME, or an instructed write, still needs one.

func runOutsideAWorktree4563(t *testing.T, responses map[string]string, argv ...string) (*[]attnCall, string, error) {
	t.Helper()
	noWorktreeCwd(t)
	srv, calls := attnServer(t, responses)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, argv...))
	err := root.Execute()
	return calls, out.String(), err
}

func TestDirectWorkerReferenceWorksOutsideAWorktree4563(t *testing.T) {
	lifecycleSet := fmtLifecycle4563("SHORT_LIVED")
	leave := `{"data":{"setWorkerLeaveAlone":{"workerId":"wkr1","leaveAlone":true,"reason":null,"by":null,"at":null}}}`
	readLeave := `{"data":{"worker":{"id":"wkr1","leaveAlone":false,"leaveAloneReason":null,"leaveAloneBy":null,"leaveAloneAt":null}}}`
	readLife := `{"data":{"worker":{"id":"wkr1","lifecycleOverride":null,"agent":{"lifecycle":"LONG_LIVED"}}}}`
	for _, tc := range []struct {
		name, op, reply string
		argv            []string
	}{
		{"lifecycle set", "SetWorkerLifecycle", lifecycleSet, []string{"team", "worker", "lifecycle", irisURN1592, "--set", "SHORT_LIVED", "--json"}},
		{"lifecycle show", "GetWorkerLifecycle", readLife, []string{"team", "worker", "lifecycle", irisURN1592, "--json"}},
		{"leave-alone on", "SetWorkerLeaveAlone", leave, []string{"team", "worker", "leave-alone", irisURN1592, "--on", "--json"}},
		{"leave-alone show", "GetWorkerLeaveAlone", readLeave, []string{"team", "worker", "leave-alone", irisURN1592, "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, out, err := runOutsideAWorktree4563(t, map[string]string{tc.op: tc.reply}, tc.argv...)
			if err != nil {
				t.Fatalf("a direct reference needs no worktree: %v", err)
			}
			got := callsFor(calls, tc.op)
			if len(got) != 1 || got[0].Session != "" {
				t.Fatalf("calls %+v", *calls)
			}
			if _, ok := got[0].Vars["appRef"]; ok {
				t.Errorf("a direct reference sent an App: %v", got[0].Vars)
			}
			if !strings.Contains(out, "wkr1") {
				t.Errorf("no answer printed: %q", out)
			}
		})
	}
}

// What the worktree still decides: a NAME needs an App, and an instructed write needs the binding it attaches.
func TestNameAndInstructedWriteStillNeedAWorktree4563(t *testing.T) {
	for _, argv := range [][]string{
		{"team", "worker", "lifecycle", "Iris", "--set", "SHORT_LIVED"},
		{"team", "worker", "leave-alone", "Iris", "--on"},
		{"team", "worker", "lifecycle", irisURN1592, "--set", "SHORT_LIVED", "--instruction", "task:one"},
		{"team", "worker", "leave-alone", irisURN1592, "--on", "--instruction", "task:one"},
	} {
		calls, out, err := runOutsideAWorktree4563(t, map[string]string{}, argv...)
		if err == nil || out != "" || len(*calls) != 0 || !strings.Contains(err.Error(), "worktree") {
			t.Errorf("%v: err %v out %q calls %v", argv, err, out, *calls)
		}
	}
}

func fmtLifecycle4563(v string) string {
	return `{"data":{"setWorkerLifecycle":{"workerId":"wkr1","lifecycleOverride":"` + v + `","lifecycle":"` + v + `","agentLifecycle":"LONG_LIVED"}}}`
}

// A server that answers with no result and no error is an unknown outcome, never a printed success.
func TestWorkerLifecycleNilResultIsAnError4563(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"SetWorkerLifecycle": `{"data":{"setWorkerLifecycle":null}}`}, "team", "worker", "lifecycle", "Iris", "--set", "SHORT_LIVED")
	if err == nil || out != "" || exitCodeFor(err) != exitcode.Error {
		t.Fatalf("%v %q", err, out)
	}
}

// A direct reference prints no "app:" line (no App was resolved); a name does.
func TestWorkerLifecycleTextNamesTheAppOnlyForAName4563(t *testing.T) {
	resp := map[string]string{"TeamAppIdentity": teamAppIdentityJSON, "GetWorkerLifecycle": `{"data":{"worker":{"id":"wkr1","lifecycleOverride":"SHORT_LIVED","agent":{"lifecycle":"LONG_LIVED"}}}}`}
	_, out, err := runTeamTask(t, resp, "team", "worker", "lifecycle", irisURN1592)
	if err != nil || strings.Contains(out, "app:") || !strings.Contains(out, "own lifecycle: SHORT_LIVED") {
		t.Fatalf("direct: %v\n%s", err, out)
	}
	_, out, err = runTeamTask(t, resp, "team", "worker", "lifecycle", "Iris")
	if err != nil || !strings.HasPrefix(out, "app: ") {
		t.Fatalf("name: %v\n%s", err, out)
	}
}

// A NAME with --app AND --instruction: the write carries the App and the claim.
func TestWorkerLifecycleNameWithAppAndInstruction4563(t *testing.T) {
	o := run1592{bound: true, response: map[string]string{"SetWorkerLifecycle": fmtLifecycle4563("SHORT_LIVED"), "TeamAppIdentity": teamAppIdentityJSON}}
	calls, r := o.exec(t, "team", "worker", "lifecycle", "Iris", "--set", "SHORT_LIVED", "--app", app1594, "--instruction", "task:one", "--json")
	if r.err != nil {
		t.Fatalf("%v %s", r.err, r.errOut)
	}
	ops := callsFor(calls, "SetWorkerLifecycle")
	if len(ops) != 1 || ops[0].Session != "s-new" || ops[0].Vars["instruction"] == nil {
		t.Fatalf("%+v", *calls)
	}
	if got := ops[0].Vars["input"].(map[string]any)["appRef"]; got != app1594 {
		t.Errorf("appRef %v", got)
	}
}

// The values come from the server; text output prints them through SafeCell like every other cell, so a control
// sequence in one cannot reach the terminal.
func TestWorkerLifecycleTextSanitisesServerValues4563(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"GetWorkerLifecycle": `{"data":{"worker":{"id":"wkr1","lifecycleOverride":"SHORT\u001b[31m_LIVED","agent":{"lifecycle":"LONG_LIVED"}}}}`}, "team", "worker", "lifecycle", irisURN1592)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(out, 0x1b) {
		t.Fatalf("a control sequence reached the output: %q", out)
	}
}
