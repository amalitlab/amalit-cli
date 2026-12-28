package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#3920 (server#1077): `team worker rename` reads the server's history
// counts, shows them, asks, and only then renames (cor:agt:020:02).

const (
	renameOp3920      = "RenameWorker"
	renameInstrOp3920 = "RenameWorkerInstructed"
	countsOp3920      = "WorkerHistoryCounts"
	countsReply3920   = `{"data":{"workerHistoryCounts":{"workerId":"wkr1","sessions":12,"chatMessages":43,"workRecords":7}}}`
)

func renamedWorker3920(name string) string {
	return `{"data":{"renameWorker":` + strings.Replace(irisWorkerJSON, `"name":"Iris","displayName":"Iris"`, `"name":"`+name+`","displayName":"`+name+`"`, 1) + `}}`
}

func responses3920() map[string]string {
	r := responses1592()
	r[countsOp3920] = countsReply3920
	r[renameOp3920] = renamedWorker3920("Dara")
	r[renameInstrOp3920] = renamedWorker3920("Dara")
	return r
}

func renameArgs3920(extra ...string) []string {
	return append([]string{"team", "worker", "rename", irisURN1592, "Dara"}, extra...)
}

// onTTY3920 runs a rename with a terminal on stdin that answers `answer`.
func onTTY3920(t *testing.T, r map[string]string, answer string, args []string) (*[]attnCall, string, string, error) {
	t.Helper()
	teamGitDir(t)
	srv, calls := attnServer(t, r)
	f, _ := testFactory(t)
	streams, out, errOut := output.TestTTY(answer)
	f.IOStreams = streams
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, args...))
	err := root.Execute()
	return calls, out.String(), errOut.String(), err
}

func wantNoRename3920(t *testing.T, calls *[]attnCall) {
	t.Helper()
	if got := writes1592(calls, renameOp3920, renameInstrOp3920); len(got) != 0 {
		t.Fatalf("a rename was sent: %+v", got)
	}
}

func wantCounts3920(t *testing.T, text string) {
	t.Helper()
	for _, want := range []string{"sessions: 12", "chat messages: 43", "work records: 7"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
}

func TestWorkerRenameDeclinedSendsNothing3920(t *testing.T) {
	calls, out, errOut, err := onTTY3920(t, responses3920(), "n\n", renameArgs3920())
	if exitOf(err) != exitcode.Cancelled {
		t.Fatalf("exit = %d, err = %v", exitOf(err), err)
	}
	wantCounts3920(t, errOut)
	wantNoRename3920(t, calls)
	if strings.Contains(out, "renamed") {
		t.Fatalf("reported a rename: %q", out)
	}
}

func TestWorkerRenameAcceptedShowsCountsFirst3920(t *testing.T) {
	calls, out, errOut, err := onTTY3920(t, responses3920(), "y\n", renameArgs3920())
	if err != nil {
		t.Fatal(err)
	}
	if i, j := strings.Index(errOut, "work records: 7"), strings.Index(errOut, "(y/N)"); i < 0 || j < 0 || i > j {
		t.Fatalf("counts must print before the question: %q", errOut)
	}
	got := writes1592(calls, renameOp3920)
	if len(got) != 1 || got[0].Vars["workerRef"] != "wkr1" || got[0].Vars["name"] != "Dara" {
		t.Fatalf("rename calls = %+v", got)
	}
	for _, want := range []string{"Iris", "Dara", "iris (unchanged)", "ama:worker:acme.com:eng-team:iris (unchanged)", "keep the old name"} {
		if !strings.Contains(out, want) {
			t.Fatalf("receipt missing %q: %q", want, out)
		}
	}
}

func TestWorkerRenameYesStillPrintsCountsAndJSON3920(t *testing.T) {
	calls, run := run1592{response: responses3920()}.exec(t, renameArgs3920("--yes", "--json")...)
	if run.err != nil {
		t.Fatal(run.all())
	}
	wantCounts3920(t, run.errOut)
	if strings.Contains(run.errOut, "(y/N)") || len(writes1592(calls, renameOp3920)) != 1 {
		t.Fatalf("errOut=%q calls=%+v", run.errOut, *calls)
	}
	var got struct {
		ID, Name, PreviousName, Slug, URN, Status string
		HistoryCounts                             map[string]int
	}
	if err := json.Unmarshal([]byte(run.out), &got); err != nil {
		t.Fatalf("%v: %q", err, run.out)
	}
	if got.ID != "wkr1" || got.Name != "Dara" || got.PreviousName != "Iris" || got.Slug != "iris" ||
		got.URN != "ama:worker:acme.com:eng-team:iris" || got.Status != "renamed" ||
		got.HistoryCounts["sessions"] != 12 || got.HistoryCounts["chatMessages"] != 43 || got.HistoryCounts["workRecords"] != 7 {
		t.Fatalf("json = %s", run.out)
	}
}

func TestWorkerRenameSameNameIsUnchanged3920(t *testing.T) {
	r := responses3920()
	r[renameOp3920] = renamedWorker3920("Iris")
	_, run := run1592{response: r}.exec(t, "team", "worker", "rename", irisURN1592, "Iris", "--yes", "--json")
	if run.err != nil || !strings.Contains(run.out, `"status": "unchanged"`) {
		t.Fatalf("%s", run.all())
	}
}

func TestWorkerRenameNoTTYWithoutYesRefuses3920(t *testing.T) {
	calls, run := run1592{response: responses3920()}.exec(t, renameArgs3920()...)
	if exitOf(run.err) != exitcode.Usage || !strings.Contains(run.all(), "--yes") {
		t.Fatalf("%s", run.all())
	}
	wantCounts3920(t, run.errOut)
	wantNoRename3920(t, calls)
}

func TestWorkerRenameCountsReadFailureSendsNothing3920(t *testing.T) {
	for name, reply := range map[string]string{
		"error":        gqlErrorJSON("INTERNAL_SERVER_ERROR"),
		"older server": `{"errors":[{"message":"Cannot query field \"workerHistoryCounts\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"null":         `{"data":{"workerHistoryCounts":null}}`,
		"other worker": strings.Replace(countsReply3920, "wkr1", "wkr9", 1),
	} {
		t.Run(name, func(t *testing.T) {
			r := responses3920()
			r[countsOp3920] = reply
			calls, run := run1592{response: r}.exec(t, renameArgs3920("--yes")...)
			if run.err == nil || !strings.Contains(run.all(), "nothing was renamed") {
				t.Fatalf("%s", run.all())
			}
			wantNoRename3920(t, calls)
		})
	}
}

func TestWorkerRenameServerRefusals3920(t *testing.T) {
	for code, exit := range map[string]int{
		"WORKER_NAME_TAKEN":                exitcode.Conflict,
		"WORKER_NAME_CONFUSABLE":           exitcode.Conflict,
		"WORKER_NAME_RESERVED":             exitcode.Usage,
		"WORKER_NAME_RESERVED_TEAM_PREFIX": exitcode.Usage,
		"WORKER_NAME_REQUIRED":             exitcode.Usage,
		"WORKER_RETIRED":                   exitcode.Conflict,
	} {
		t.Run(code, func(t *testing.T) {
			r := responses3920()
			r[renameOp3920] = gqlErrorJSON(code)
			_, run := run1592{response: r}.exec(t, renameArgs3920("--yes")...)
			if exitOf(run.err) != exit || !strings.Contains(run.all(), "("+code+")") || !strings.Contains(run.all(), "refused: ") {
				t.Fatalf("exit=%d %s", exitOf(run.err), run.all())
			}
			if strings.Contains(run.out, "renamed") {
				t.Fatalf("reported a rename: %q", run.out)
			}
			_, run = run1592{response: r}.exec(t, renameArgs3920("--yes", "--json")...)
			if !strings.Contains(run.all(), `"serverCode": "`+code+`"`) && !strings.Contains(run.all(), `"serverCode":"`+code+`"`) {
				t.Fatalf("no serverCode: %s", run.all())
			}
		})
	}
}

// A reply that names another worker is not a success.
func TestWorkerRenameWrongWorkerReply3920(t *testing.T) {
	r := responses3920()
	r[renameOp3920] = strings.Replace(renamedWorker3920("Dara"), `"id":"wkr1"`, `"id":"wkr9"`, 1)
	_, run := run1592{response: r}.exec(t, renameArgs3920("--yes")...)
	if run.err == nil || !strings.Contains(run.all(), "outcome unknown") || strings.Contains(run.out, "✓") {
		t.Fatalf("%s", run.all())
	}
}

func TestWorkerRenameBoundWorktree3920(t *testing.T) {
	// Without --instruction the edit goes out through the worker's session, so
	// the server refuses it; it is never sent as the person.
	r := responses3920()
	r[renameOp3920] = gqlErrorJSON("FORBIDDEN")
	calls, run := run1592{bound: true, response: r}.exec(t, renameArgs3920("--yes")...)
	if exitOf(run.err) != exitcode.Forbidden {
		t.Fatalf("exit=%d %s", exitOf(run.err), run.all())
	}
	wantOnlyWriteSession(t, calls, renameOp3920, "s-new")

	calls, run = run1592{bound: true, response: responses3920()}.exec(t, renameArgs3920("--yes", "--instruction", instrTask1592)...)
	if run.err != nil {
		t.Fatal(run.all())
	}
	wantOnlyWriteSession(t, calls, renameInstrOp3920, "s-new")
}

// A binding that can't carry the edit refuses before anything is read about
// the history, and writes nothing.
func TestWorkerRenameForeignBindingRefuses3920(t *testing.T) {
	for _, extra := range [][]string{nil, {"--instruction", instrTask1592}} {
		calls, run := run1592{bound: true, response: responses3920(), mutate: func(b map[string]any) { b["server"] = "https://other.example" }}.
			exec(t, renameArgs3920(append([]string{"--yes"}, extra...)...)...)
		if exitOf(run.err) != exitcode.Usage {
			t.Fatalf("%s", run.all())
		}
		wantNoRename3920(t, calls)
		if got := writes1592(calls, countsOp3920); len(got) != 0 {
			t.Fatalf("counts read before the refusal: %+v", got)
		}
	}
}

func TestWorkerHelpNoLongerDeniesRename3920(t *testing.T) {
	for _, c := range []struct {
		args        []string
		wantPointer bool
	}{
		{[]string{"team", "--help"}, false},
		{[]string{"team", "worker", "--help"}, true},
		{[]string{"team", "worker", "cast", "--help"}, true},
		{[]string{"team", "role", "--help"}, false},
		{[]string{"team", "role", "rm", "--help"}, false},
	} {
		args := c.args
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetOut(f.IOStreams.Out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		help := strings.Join(strings.Fields(out.String()), " ")
		for _, stale := range []string{"no rename", "A name is PERMANENT", "name is permanent", "permanent for this App"} {
			if strings.Contains(strings.ToLower(help), strings.ToLower(stale)) {
				t.Errorf("%v still says %q", args, stale)
			}
		}
		if c.wantPointer && !strings.Contains(help, "worker rename") {
			t.Errorf("%v does not point at `worker rename`", args)
		}
	}
}

// A binding for another App can't carry the rename, with or without a claim.
func TestWorkerRenameOtherAppBindingRefuses3920(t *testing.T) {
	calls, run := run1592{bound: true, response: responses3920(), mutate: func(b map[string]any) { b["appId"] = otherApp1592 }}.
		exec(t, renameArgs3920("--yes")...)
	if exitOf(run.err) != exitcode.Usage || !strings.Contains(run.all(), "nothing was written") {
		t.Fatalf("%s", run.all())
	}
	wantNoRename3920(t, calls)
}

// A rebind while the counts are read is refused after them: nothing is written.
func TestWorkerRenameRebindBeforeTheWriteRefuses3920(t *testing.T) {
	calls, run := run1592{bound: true, response: responses3920(), onOp: func(op string) {
		if op == countsOp3920 {
			rewriteBinding1592(t, func(b map[string]any) { b["sessionId"] = "successor" })
		}
	}}.exec(t, renameArgs3920("--yes")...)
	if exitOf(run.err) != exitcode.Usage || !strings.Contains(run.all(), "changed") {
		t.Fatalf("%s", run.all())
	}
	wantNoRename3920(t, calls)
}

// A mutation with no trustworthy answer may or may not have renamed.
func TestWorkerRenameLostAnswerSaysOutcomeUnknown3920(t *testing.T) {
	for name, reply := range map[string]string{
		"uncoded":    `{"errors":[{"message":"boom"}]}`,
		"internal":   gqlErrorJSON("INTERNAL_SERVER_ERROR"),
		"unreadable": `not json`,
	} {
		t.Run(name, func(t *testing.T) {
			r := responses3920()
			r[renameOp3920] = reply
			_, run := run1592{response: r}.exec(t, renameArgs3920("--yes")...)
			if run.err == nil || !strings.Contains(run.all(), "outcome is unknown") {
				t.Fatalf("%s", run.all())
			}
		})
	}
	r := responses3920()
	r[renameOp3920] = gqlErrorJSON("WORKER_NAME_TAKEN")
	_, run := run1592{response: r}.exec(t, renameArgs3920("--yes")...)
	if strings.Contains(run.all(), "outcome is unknown") {
		t.Fatalf("a refusal is not unknown: %s", run.all())
	}
}

// The name-rule codes map the same on `cast`.
func TestWorkerCastNameRuleExitCodes3920(t *testing.T) {
	for code, exit := range map[string]int{
		"WORKER_NAME_RESERVED":             exitcode.Usage,
		"WORKER_NAME_RESERVED_TEAM_PREFIX": exitcode.Usage,
		"WORKER_NAME_CONFUSABLE":           exitcode.Conflict,
	} {
		t.Run(code, func(t *testing.T) {
			r := responses3920()
			r["CastWorker"] = gqlErrorJSON(code)
			_, run := run1592{response: r}.exec(t, "team", "worker", "cast", "--app", "acme.com:eng-team", "--role", "backend-engineer", "--name", "Dara", "--no-team")
			if exitOf(run.err) != exit {
				t.Fatalf("exit=%d %s", exitOf(run.err), run.all())
			}
		})
	}
}
