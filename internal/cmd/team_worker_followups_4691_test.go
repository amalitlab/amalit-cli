package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4691: the follow-ups of #4683 (cli#4532): items 1, 4, 5, 6 and 7 (item 2 is a unit test in internal/cmd/team; item 3
// waits for the author's word on a mismatch). Each pin below has a mutant that turns it red.

// Item 7: amalit-server#8876's refusal to retire an installed Agent's last Worker. A state the caller changes first (it
// uninstalls the Agent), the same class as MAIN_AGENT_UNINSTALL_REFUSED: exit 5, the server's sentence as worded.
func TestWorkerRetireMapsTheLastOfInstallRefusalToExit5WithTheServersSentence4691(t *testing.T) {
	const msg = "This is the last Worker of an installed Agent in this App. Only uninstalling the Agent retires its last Worker."
	err := retireAdvisoryRunWith4691(t, `{"data":null,"errors":[{"message":`+jsonStr1525(msg)+
		`,"extensions":{"code":"WORKER_LAST_OF_INSTALL","workerId":"wkr1"}}]}`)
	if err == nil {
		t.Fatal("no error")
	}
	if got := exitCodeFor(err); got != exitcode.Conflict {
		t.Errorf("exit %d (%v), want %d", got, err, exitcode.Conflict)
	}
	if !strings.Contains(err.Error(), msg) {
		t.Errorf("the server's sentence is shown as worded: %v", err)
	}
	// A control: a retire refused for any other code keeps the exit it had (here the default, 1).
	err = retireAdvisoryRunWith4691(t, `{"data":null,"errors":[{"message":"boom","extensions":{"code":"SOMETHING_ELSE"}}]}`)
	if err == nil || exitCodeFor(err) == exitcode.Conflict {
		t.Errorf("an unrelated refusal must not read as a conflict: %v", err)
	}
}

// Item 6: the shed tells a server that predates Worker.stateNoteUrn from any other failure by the GraphQL validation
// error's type and field, not by the word in an error's text. An unrelated error that merely names the field is a
// lookup failure, and must not be reported as an old server.
func TestShedDoesNotReadAnUnrelatedErrorNamingTheFieldAsAnOldServer4691(t *testing.T) {
	for name, body := range map[string]string{
		"a resolver failure on the field": `{"data":{"worker":null},"errors":[{"message":"stateNoteUrn: the memory could not be read","path":["worker","stateNoteUrn"],"extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`,
		"the field on another type":       `{"errors":[{"message":"Cannot query field \"stateNoteUrn\" on type \"Agent\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"another field of the type":       `{"errors":[{"message":"Cannot query field \"stateNote\" on type \"Worker\". Did you mean \"stateNoteUrn\"?","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"a refusal that quotes the text":  `{"errors":[{"message":"forbidden: Cannot query field \"stateNoteUrn\" on type \"Worker\".","extensions":{"code":"FORBIDDEN"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			bindWorktree(t)
			over := shedWithNote4532("mw1", ownNoteURN4532)
			over["GetWorkerStateNote"] = body
			url, rig := shedServer(t, over)
			_, errOut, err := runShed(t, url)
			if err != nil {
				t.Fatalf("shed must exit 0, got %v", err)
			}
			if strings.Contains(errOut, "does not serve Worker.stateNoteUrn") {
				t.Errorf("an error that is not the old server's validation refusal was read as one: %q", errOut)
			}
			// It is still one refusal line of the shed's own (the generic lookup failure), not silence.
			if !strings.Contains(errOut, "team session shed:") {
				t.Errorf("the shed must still say it wrote nothing, on one stderr line: %q", errOut)
			}
			if rig.count("CreateNode") != 0 || rig.count("CreateResumeClaim") != 0 {
				t.Errorf("nothing may be written: %v", rig.calls)
			}
		})
	}
}

// Item 1 (cli#3114): the way out the refusal names is a template with placeholders. The refs the person typed are never
// echoed back into a command line, so a ref typed with a mistake or a secret-looking id is not repeated.
func TestMainAgentRefusalHintNeverEchoesTheTypedRefs4691(t *testing.T) {
	const msg = "The App's main Agent cannot be uninstalled: name another Agent with setAppMainAgent first."
	gql, _ := captureGraphQL(t, map[string]string{
		"UninstallAgentFromApp": `{"data":null,"errors":[{"message":` + jsonStr1525(msg) + `,"extensions":{"code":"MAIN_AGENT_UNINSTALL_REFUSED"}}]}`,
	})
	f, out, errOut := testFactoryTTY(t, "")
	root := NewRootCmd(f)
	const typedApp, typedAgent = "hrn:app:acme.com:typed-app-4691", "hrn:agent:acme.com:typed-agent-4691"
	root.SetArgs([]string{"app", "agent", "remove", typedApp, typedAgent, "--yes", "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("no error")
	}
	// Nothing printed beside the error carries a typed ref inside a command line either (the prompt is skipped by --yes).
	for _, stream := range []string{out.String(), errOut.String()} {
		if strings.Contains(stream, "set-main "+typedApp) || strings.Contains(stream, "set-main "+typedAgent) {
			t.Errorf("a stream echoes a typed ref into a set-main command: %q", stream)
		}
	}
	if !strings.Contains(err.Error(), "amalit app agent set-main <app> <another-agent>") {
		t.Errorf("the hint is the placeholder template: %v", err)
	}
	for _, typed := range []string{typedApp, typedAgent, "typed-app-4691", "typed-agent-4691"} {
		if strings.Contains(err.Error(), typed) {
			t.Errorf("the hint echoes a ref the person typed (%q): %v", typed, err)
		}
	}
}

// Item 4: the set-main help says when the main Agent is null: not only after a hard delete, also for an App cleared
// before the server made the main Agent permanent (amalit-server#9011; help carries no issue numbers, cli#2525).
func TestSetMainHelpSaysWhenTheMainAgentIsNull4691(t *testing.T) {
	setMain := helpText4532(t, "app", "agent", "set-main")
	if strings.Contains(setMain, "It is null only after the main Agent is hard-deleted") {
		t.Errorf("set-main help still says a null main Agent happens only after a hard delete:\n%s", setMain)
	}
	for _, s := range []string{"hard-deleted", "before the server made the main Agent permanent"} {
		if !strings.Contains(setMain, s) {
			t.Errorf("set-main help lacks %q:\n%s", s, setMain)
		}
	}
}

// Item 5: the roster's WORKER column is the party label: the name, else the URN of a nameless Worker, else the id. The
// old fallback (a dash for a Worker with no name) would have kept every other roster test green.
func TestTeamRosterWorkerCellFallsBackToTheURNThenTheID4691(t *testing.T) {
	row := func(id, name, urn string) string {
		r := rosterRow993("x", "AVAILABLE", true, `"m"`, `"high"`)
		return strings.Replace(r, `{"id":"w-x","kind":"WORKER","name":"x","urn":null}`,
			`{"id":"`+id+`","kind":"WORKER","name":`+name+`,"urn":`+urn+`}`, 1)
	}
	_, out, err := runTeamTask(t, rosterResponses993(
		row("w-named", `"Ann"`, `"ama:worker:acme.com:eng-team:ann"`),
		row("w-nameless", `null`, `"ama:worker:acme.com:eng-team:nameless-4691"`),
		row("w-bare-4691", `null`, `null`),
	), "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	// The WORKER cell is the first column of each row: compare it exactly, not anywhere in the output.
	cells := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			cells[f[0]] = true
		}
	}
	for _, want := range []string{"Ann", "ama:worker:acme.com:eng-team:nameless-4691", "w-bare-4691"} {
		if !cells[want] {
			t.Errorf("no row has %q as its WORKER cell:\n%s", want, out)
		}
	}
	if cells["ama:worker:acme.com:eng-team:ann"] {
		t.Errorf("a named Worker shows its name, not its URN:\n%s", out)
	}
}

// retireAdvisoryRunWith4691 retires Iris against a server that answers RetireWorker with the given body.
func retireAdvisoryRunWith4691(t *testing.T, retireBody string) error {
	t.Helper()
	worker := withLiveness(irisWorkerJSON, "null")
	staff := `{"data":{"workers":{"total":1,"items":[` + worker + `]}}}`
	responses := map[string]string{
		"Workers": staff, "WorkersRoster": staff, "GetWorkerInApp": `{"data":{"worker":` + worker + `}}`,
		"GetWorkerRetireAdvisory": advFirst,
		"RetireWorker":            retireBody,
	}
	gql, _ := captureGraphQLFunc(t, func(op string) string { return responses[op] })
	f, _, _ := testFactoryTTY(t, "y\n")
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "worker", "retire", "Iris", "--app", "acme.com:eng-team", "--server", gql.URL, "--yes"})
	return root.Execute()
}

// cli#4707 item 2: under --json the refusal keeps the server's code as serverCode (the same mapping as
// MAIN_AGENT_UNINSTALL_REFUSED), so an agent parsing the envelope can branch on it, and exit 5 holds.
func TestWorkerRetireLastOfInstallKeepsServerCodeUnderJSON4707(t *testing.T) {
	const msg = "This is the last Worker of an installed Agent in this App. Only uninstalling the Agent retires its last Worker."
	err := retireAdvisoryRunWith4691(t, `{"data":null,"errors":[{"message":`+jsonStr1525(msg)+
		`,"extensions":{"code":"WORKER_LAST_OF_INSTALL","workerId":"wkr1"}}]}`)
	if err == nil {
		t.Fatal("no error")
	}
	f, out := testFactory(t)
	f.JSON = true
	renderError(f, err)
	var env struct {
		Error map[string]any `json:"error"`
	}
	if jerr := json.Unmarshal([]byte(out.String()), &env); jerr != nil {
		t.Fatal(jerr, out.String())
	}
	if env.Error["serverCode"] != "WORKER_LAST_OF_INSTALL" {
		t.Errorf("serverCode = %v, want WORKER_LAST_OF_INSTALL: %v", env.Error["serverCode"], env.Error)
	}
	// The envelope's "code" is the exit code (cli#4718): read it unconditionally, so a missing key or another exit fails.
	if got := env.Error["code"]; got != float64(exitcode.Conflict) {
		t.Errorf("code = %v, want %d: %v", got, exitcode.Conflict, env.Error)
	}
	if m, _ := env.Error["message"].(string); !strings.Contains(m, msg) {
		t.Errorf("the server's sentence is shown as worded: %v", env.Error)
	}
}

// BLIND F1: the way out the retire help names must work for the main Agent too: `app agent remove` refuses it, so the
// help says to name another main Agent first.
func TestWorkerRetireHelpNamesTheWayOutForTheMainAgentToo4691(t *testing.T) {
	retire := helpText4532(t, "team", "worker", "retire")
	for _, s := range []string{"last Worker of an installed Agent", "(exit 5)", "app agent remove", "app agent set-main", "remove refuses the main Agent too"} {
		if !strings.Contains(retire, s) {
			t.Errorf("retire help lacks %q:\n%s", s, retire)
		}
	}
}
