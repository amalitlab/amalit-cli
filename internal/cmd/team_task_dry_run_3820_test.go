package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
)

// cli#3820 (hadron-server#6431, cor:agt:060:10): `team task create --dry-run`
// asks previewAgentTaskMatch and never sends a create.

const preview3820 = `{"data":{"previewAgentTaskMatch":{"takenAt":"2026-12-21T12:00:00Z","refusal":{"position":2,"reason":"NOBODY_FREE"},"items":[
 {"position":1,"named":false,"failureReason":null,"pick":{"name":"Georgia","workerId":"w1","family":"claude","live":true,"needsHostStart":false},
  "candidates":[{"name":"Hana","workerId":"w2","eligible":true,"reasons":[],"takenByPosition":null},
                {"name":"Ivo","workerId":"w3","eligible":false,"reasons":["NAME_EXCLUDED"],"takenByPosition":null}]},
 {"position":2,"named":false,"failureReason":"NOBODY_FREE","pick":null,
  "candidates":[{"name":"Georgia","workerId":"w1","eligible":false,"reasons":["TAKEN_IN_BATCH"],"takenByPosition":1}]}]}}}`

func dryRunResponses3820() map[string]string {
	r := batchResponses1565(2, "")
	r["AgentTaskMatchPreview"] = preview3820
	return r
}

func noCreate3820(t *testing.T, calls *[]attnCall) {
	t.Helper()
	for _, op := range []string{"AgentTaskCreate", "AgentTaskCreateBatch", "AgentTaskCreateInstructed"} {
		if n := len(callsOf1565(calls, op)); n != 0 {
			t.Fatalf("a dry run must not send %s (sent %d)", op, n)
		}
	}
}

func TestTaskCreateDryRunSingleSendsOnlyThePreview3820(t *testing.T) {
	calls, out, err := runTeamTask(t, dryRunResponses3820(), "team", "task", "create", "x", "--require-role", "qa-engineer", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	noCreate3820(t, calls)
	call := c2Mutation(t, calls, "AgentTaskMatchPreview")
	if !strings.Contains(string(call.RawVars), `"qa-engineer"`) {
		t.Fatalf("the requirements must reach the preview: %s", call.RawVars)
	}
	if strings.Contains(string(call.RawVars), `"title"`) {
		t.Fatalf("the preview takes only the fields that decide the match: %s", call.RawVars)
	}
	for _, want := range []string{"dry run: nothing was created", "A snapshot", "without --match (match: true) this stays unassigned; the pick is the automatic match's", "would pick Georgia (claude), live", "eligible, ranked after the pick: Hana", "out: Ivo: NAME_EXCLUDED (the task excludes it by name)"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
}

func TestTaskCreateDryRunBatchDistinctShowsTakenAndRefusal3820(t *testing.T) {
	p := writeBatch1565(t, `[{"task":{"title":"a","match":true}},{"task":{"title":"b","match":true},"blockedByPositions":[1]}]`)
	calls, out, err := runTeamTask(t, dryRunResponses3820(), "team", "task", "create", "--batch-file", p, "--distinct-assignees", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	noCreate3820(t, calls)
	var v struct {
		DistinctAssignees bool              `json:"distinctAssignees"`
		Tasks             []json.RawMessage `json:"tasks"`
	}
	if err := json.Unmarshal(c2Mutation(t, calls, "AgentTaskMatchPreview").RawVars, &v); err != nil {
		t.Fatal(err)
	}
	if !v.DistinctAssignees || len(v.Tasks) != 2 || !strings.Contains(string(v.Tasks[1]), `"blockedByPositions":[1]`) {
		t.Fatalf("distinct flag and positions must reach the preview: %+v", v)
	}
	for _, want := range []string{"out: Georgia: TAKEN_IN_BATCH (taken by task 1)\n", "REFUSED at task 2 (NOBODY_FREE (no eligible worker is free for work))", "all or none"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
}

func TestTaskCreateDryRunJSONShape3820(t *testing.T) {
	_, out, err := runTeamTask(t, dryRunResponses3820(), "--json", "team", "task", "create", "x", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct {
		DryRun  bool   `json:"dryRun"`
		TakenAt string `json:"takenAt"`
		Note    string `json:"note"`
		Refusal struct {
			Position int `json:"position"`
		} `json:"refusal"`
		Items []struct {
			Position   int `json:"position"`
			Candidates []struct {
				Reasons []string `json:"reasons"`
			} `json:"candidates"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !dto.DryRun || dto.TakenAt == "" || !strings.Contains(dto.Note, "snapshot") || dto.Refusal.Position != 2 || len(dto.Items) != 2 || dto.Items[0].Candidates[0].Reasons == nil {
		t.Fatalf("unexpected shape: %s", out)
	}
}

func TestTaskCreateDryRunReadBusyExits7AndWritesNothing3820(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = errorResponse1565("TEAM_READ_BUSY", "busy", nil)
	calls, _, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
	if exitCodeFor(err) != 7 {
		t.Fatalf("exit = %d, err = %v", exitCodeFor(err), err)
	}
	noCreate3820(t, calls)
}

func TestTaskCreateDryRunOnAServerWithoutThePreviewRefusesClearly3820(t *testing.T) {
	r := dryRunResponses3820()
	// A server without the query lacks the input type too: graphql validation answers with both (local F2).
	r["AgentTaskMatchPreview"] = `{"errors":[{"message":"Unknown type \"PreviewAgentTaskMatchItemInput\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"previewAgentTaskMatch\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	calls, _, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
	if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "newer server") || !strings.Contains(errText(err), "nothing was created") {
		t.Fatalf("err=%v exit=%d", err, exitCodeFor(err))
	}
	noCreate3820(t, calls)
}

func TestTaskCreateDryRunRefusesWriteOnlyFlags3820(t *testing.T) {
	calls, _, err := runTeamTask(t, dryRunResponses3820(), "team", "task", "create", "x", "--schedule", "local", "--dry-run")
	if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "--schedule") {
		t.Fatalf("err=%v exit=%d", err, exitCodeFor(err))
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused flag must reach the server with nothing at all: %v", *calls)
	}
	calls, _, err = runTeamTask(t, dryRunResponses3820(), "team", "task", "create", "x", "--instruction", "issue:1", "--dry-run")
	if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "--instruction") || len(*calls) != 0 {
		t.Fatalf("instruction: err=%v exit=%d calls=%v", err, exitCodeFor(err), *calls)
	}
}

// A null answer, or a null item or candidate inside it, must not panic: it is a usage
// error saying nothing was created (blind F1).
func TestTaskCreateDryRunNullPreviewIsRefusedNotAPanic3820(t *testing.T) {
	for name, body := range map[string]string{
		"null preview":   `{"data":{"previewAgentTaskMatch":null}}`,
		"null item":      `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[null]}}}`,
		"null candidate": `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[{"position":1,"named":false,"failureReason":null,"pick":null,"candidates":[null]}]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := dryRunResponses3820()
			r["AgentTaskMatchPreview"] = body
			_, out, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
			if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "nothing was created") || out != "" {
				t.Fatalf("err=%v exit=%d out=%q", err, exitCodeFor(err), out)
			}
		})
	}
}

// A task that asks for the match (match: true) gets no unassigned-until-matched note;
// a named assignee is not matched at all (blind F3, vera delta 2).
func TestTaskCreateDryRunMatchRequestedAndNamed3820(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[
 {"position":1,"named":true,"failureReason":null,"pick":null,"candidates":[]},
 {"position":2,"named":false,"failureReason":null,"pick":{"name":"Kim","workerId":"w","family":"codex","live":false,"needsHostStart":true},"candidates":[]}]}}}`
	p := writeBatch1565(t, `[{"task":{"title":"a","assignee":{"worker":"Iris"}}},{"task":{"title":"b","match":true}}]`)
	_, out, err := runTeamTask(t, r, "team", "task", "create", "--batch-file", p, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1. names its assignee: nothing is matched", "2. would pick Kim (codex), has no open session: a host would start it"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "unassigned for the automatic match") {
		t.Errorf("a match: true task and a named one need no note:\n%s", out)
	}
}

// Every top-level key the preview takes is a create key (plus the batch item's
// blockedByPositions), so the preview never asks for a field a create cannot send (blind F6). A match-deciding field added to the preview but not to the create fails here.
func TestPreviewItemKeysAreCreateKeys3820(t *testing.T) {
	keys := func(v any) map[string]bool {
		out := map[string]bool{}
		rt := reflect.TypeOf(v)
		for i := 0; i < rt.NumField(); i++ {
			if name := strings.Split(rt.Field(i).Tag.Get("json"), ",")[0]; name != "" && name != "-" {
				out[name] = true
			}
		}
		return out
	}
	create, preview := keys(gen.CreateAgentTaskInput{}), keys(gen.PreviewAgentTaskMatchItemInput{})
	for k := range preview {
		if k != "blockedByPositions" && !create[k] {
			t.Errorf("the preview takes %q, which a create does not: the dry run would never send it", k)
		}
	}
}

// An unset field is absent from the preview, never null: the server asks for assigner authority
// when priority or blockedBy is merely present, so a null refuses a plain member's --owner
// where the real create succeeds (local F1).
func TestTaskCreateDryRunSendsNoNullForUnsetFields3820(t *testing.T) {
	for name, argv := range map[string][]string{
		"single": {"team", "task", "create", "x", "--owner", "worker:Iris", "--dry-run"},
		"batch":  {"team", "task", "create", "--batch-file", writeBatch1565(t, `[{"task":{"title":"a","owner":{"worker":"Iris"}}}]`), "--dry-run"},
	} {
		t.Run(name, func(t *testing.T) {
			calls, _, err := runTeamTask(t, dryRunResponses3820(), argv...)
			if err != nil {
				t.Fatal(err)
			}
			raw := string(c2Mutation(t, calls, "AgentTaskMatchPreview").RawVars)
			for _, key := range []string{"priority", "blockedBy", "blockedByPositions", "parentTaskRef", "closeSessionWhenDone"} {
				if strings.Contains(raw, `"`+key+`"`) {
					t.Errorf("an unset %s must send no key: %s", key, raw)
				}
			}
		})
	}
}

// A refused batch dry run says which task, as the real batch create does, text and --json (local F3).
func TestTaskCreateDryRunBatchRefusalKeepsThePosition3820(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = errorResponse1565("BAD_USER_INPUT", "a blocked task cannot be matched", map[string]any{"position": 2})
	p := writeBatch1565(t, `[{"task":{"title":"a"}},{"task":{"title":"b"}}]`)
	_, _, err := runTeamTask(t, r, "team", "task", "create", "--batch-file", p, "--dry-run")
	if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "task 2 of 2") {
		t.Fatalf("text: err=%v exit=%d", err, exitCodeFor(err))
	}
}

// Who gets no match, one task: no numbering, the header on two lines with the claim
// first, the reason glossed (an unknown code as is), what usually fixes it, and a
// candidate taken with no reason named (cli#4268 items 1-4, F4).
func TestTaskCreateDryRunNoMatchText4268(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = `{"data":{"previewAgentTaskMatch":{"takenAt":"2026-12-21T12:00:00Z","refusal":null,"items":[
 {"position":1,"named":false,"failureReason":"SOME_NEW_REASON","pick":null,"candidates":[
  {"name":"Georgia","workerId":"w1","eligible":false,"reasons":[],"takenByPosition":1},
  {"name":"Ivo","workerId":"w2","eligible":false,"reasons":["HOLDS_TASK"],"takenByPosition":null}]}]}}}`
	_, out, err := runTeamTask(t, r, "team", "task", "create", "x", "--match", "--dry-run")
	if err != nil {
		t.Fatalf("a no-match answer exits 0: %v", err)
	}
	lines := strings.Split(out, "\n")
	want := []string{"dry run: nothing was created, no worker was claimed", "A snapshot, not a reservation: a real create a moment later can pick another worker; taken 2026-12-21T12:00:00Z", "no match: SOME_NEW_REASON"}
	if len(lines) < 3 || !reflect.DeepEqual(lines[:3], want) {
		t.Fatalf("head lines = %q, want %q", lines, want)
	}
	for _, w := range []string{"to get a match, see the out: lines for why", "out: Georgia: taken by task 1", "out: Ivo: HOLDS_TASK (it already holds a task)"} {
		if !strings.Contains(out, w) {
			t.Errorf("text lacks %q:\n%s", w, out)
		}
	}
}

// Nobody would match and no match was asked for: the text says the create leaves the
// task unassigned, and never names a pick there is none of.
func TestTaskCreateDryRunNoMatchWithoutMatchFlag4268(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[{"position":1,"named":false,"failureReason":"NO_ROLE","pick":null,"candidates":[]}]}}}`
	_, out, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"no match: NO_ROLE (no worker has a role the task asks for)", "to get a match, loosen the task's requirements", "without --match (match: true) a real create leaves this unassigned for the automatic match\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("text lacks %q:\n%s", w, out)
		}
	}
	for _, no := range []string{"pick is", "would pick", "out: lines"} {
		if strings.Contains(out, no) {
			t.Errorf("there is no pick and no candidate, but the text says %q:\n%s", no, out)
		}
	}
}

// Every skip reason the schema has, and every failure reason it documents, has a gloss.
func TestTaskCreateDryRunEveryReasonIsGlossed4268(t *testing.T) {
	codes := []string{"NO_ROLE", "REQUIREMENTS_EXCLUDED", "NOBODY_FREE", "STOP_SIGNAL", "TEAM_POOL_EMPTY"}
	for _, r := range gen.AllAgentTaskMatchSkipReason {
		codes = append(codes, string(r))
	}
	for _, code := range codes {
		r := dryRunResponses3820()
		r["AgentTaskMatchPreview"] = `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[{"position":1,"named":false,"failureReason":"` + code + `","pick":null,"candidates":[]}]}}}`
		_, out, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "no match: "+code+" (") {
			t.Errorf("%s has no gloss:\n%s", code, out)
		}
	}
}

// Every flag of `task create` is classified for a dry run, so a new one cannot be
// ignored silently: it decides the match, is named as ignored, is refused, or steers the run.
func TestTaskCreateDryRunClassifiesEveryFlag4268(t *testing.T) {
	decides := strings.Fields("assignee blocked-by exclude-worker family-in family-not-in match min-tier model-group-in model-group-not-in owner parent priority require-role team family model-group model-group-not effort model tier")
	ignored := strings.Fields("close-session description end-condition external-id finish-by finish-with-child is-project no-close-session project properties ref source start-by tag")
	other := strings.Fields("batch-file distinct-assignees dry-run instruction schedule status help")
	known := map[string]bool{}
	for _, n := range append(append(decides, ignored...), other...) {
		known[n] = true
	}
	f, _ := testFactory(t)
	cmd, _, err := NewRootCmd(f).Find([]string{"team", "task", "create"})
	if err != nil {
		t.Fatal(err)
	}
	cmd.LocalFlags().VisitAll(func(fl *pflag.Flag) {
		if !known[fl.Name] {
			t.Errorf("--%s is not classified for --dry-run", fl.Name)
		}
	})
	args := []string{"team", "task", "create", "x", "--dry-run", "--close-session"}
	writeTeamBinding(t)
	srv, _ := attnServer(t, dryRunResponses3820())
	setTeamBindingServer(t, srv.URL)
	f, _ = testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, args...))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "note: --close-session has no effect on a dry run") {
		t.Errorf("stderr %q", errOut.String())
	}
}

// Fewer answers than tasks is refused, not read as "no match asked".
func TestTaskCreateDryRunShortAnswerIsRefused4268(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[]}}}`
	_, out, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
	if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "nothing was created") || out != "" {
		t.Fatalf("err=%v exit=%d out=%q", err, exitCodeFor(err), out)
	}
}

// A backlog task is never matched, so the text says so instead of offering a pick as
// the automatic match's (single create and batch item).
func TestTaskCreateDryRunBacklogSaysNeverMatched4268(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[{"position":1,"named":false,"failureReason":null,"pick":{"name":"Kim","workerId":"w","family":"codex","live":true,"needsHostStart":false},"candidates":[]}]}}}`
	p := writeBatch1565(t, `[{"task":{"title":"a","status":"BACKLOG"}}]`)
	for _, args := range [][]string{{"x", "--status", "backlog"}, {"--batch-file", p}} {
		_, out, err := runTeamTask(t, r, append([]string{"team", "task", "create", "--dry-run"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "a backlog task is not matched until it is made ready") || strings.Contains(out, "automatic match's") {
			t.Errorf("%v:\n%s", args, out)
		}
	}
}

// --json keeps the bare code, a null pick and a null refusal, and says per task
// whether a real create would match now (cli#4268 items 1, 2, F3, F9).
func TestTaskCreateDryRunNoMatchJSON4268(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[{"position":1,"named":false,"failureReason":"NOBODY_FREE","pick":null,"candidates":[]}]}}}`
	for flag, want := range map[string]bool{"--match": true, "--match=false": false} {
		_, out, err := runTeamTask(t, r, "--json", "team", "task", "create", "x", flag, "--dry-run")
		if err != nil {
			t.Fatal(err)
		}
		var dto map[string]json.RawMessage
		var items []map[string]any
		if err := json.Unmarshal([]byte(out), &dto); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(dto["items"], &items); err != nil || len(items) != 1 {
			t.Fatalf("items: %s", out)
		}
		if string(dto["refusal"]) != "null" || items[0]["failureReason"] != "NOBODY_FREE" || items[0]["matchRequested"] != want {
			t.Errorf("%s: %s", flag, out)
		}
		if pick, present := items[0]["pick"]; !present || pick != nil {
			t.Errorf("%s: pick must be present and null: %s", flag, out)
		}
	}
}

// A flag that does not decide the match is named on stderr as ignored; one that does
// decide it is not (cli#4268 F7).
func TestTaskCreateDryRunNamesIgnoredFlags4268(t *testing.T) {
	writeTeamBinding(t)
	srv, _ := attnServer(t, dryRunResponses3820())
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "--json", "team", "task", "create", "x", "--tag", "a", "--start-by", "2027-01-01T00:00:00Z", "--priority", "2", "--dry-run"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"note: --tag has no effect on a dry run", "note: --start-by has no effect on a dry run"} {
		if !strings.Contains(errOut.String(), w) {
			t.Errorf("stderr lacks %q: %q", w, errOut.String())
		}
	}
	if strings.Contains(errOut.String(), "--priority") || !json.Valid([]byte(out.String())) {
		t.Errorf("stderr %q stdout %q", errOut.String(), out.String())
	}
}

func TestTaskCreateDryRunWithoutAnApp4268(t *testing.T) {
	t.Setenv(team.GitDirEnv, t.TempDir())
	srv, calls := attnServer(t, dryRunResponses3820())
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "task", "create", "x", "--dry-run"})
	err := root.Execute()
	if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "no team App") || len(callsOf1565(calls, "AgentTaskMatchPreview")) != 0 {
		t.Fatalf("err=%v exit=%d calls=%v", err, exitCodeFor(err), *calls)
	}
}

// A given --priority or --blocked-by is still sent: omitempty drops only the unset.
func TestTaskCreateDryRunSendsSetFields4268(t *testing.T) {
	calls, _, err := runTeamTask(t, dryRunResponses3820(), "team", "task", "create", "x", "--priority", "2", "--blocked-by", "blocker-id", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	raw := string(c2Mutation(t, calls, "AgentTaskMatchPreview").RawVars)
	for _, w := range []string{`"priority":2`, `"blockedBy":["blocker-id"]`} {
		if !strings.Contains(raw, w) {
			t.Errorf("lacks %s: %s", w, raw)
		}
	}
}

// A batch dry run's refusal carries the integer position in the --json envelope.
func TestTaskCreateDryRunBatchRefusalPositionInJSON4268(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = errorResponse1565("BAD_USER_INPUT", "a blocked task cannot be matched", map[string]any{"position": 2})
	p := writeBatch1565(t, `[{"task":{"title":"a"}},{"task":{"title":"b"}}]`)
	writeTeamBinding(t)
	srv, _ := attnServer(t, r)
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "--json", "team", "task", "create", "--batch-file", p, "--dry-run"})
	renderError(f, root.Execute())
	var env struct {
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal([]byte(out.String()), &env); err != nil {
		t.Fatalf("envelope %q: %v", out.String(), err)
	}
	if env.Error["position"] != float64(2) || env.Error["code"] != float64(2) {
		t.Fatalf("envelope = %v", env.Error)
	}
}

// A failure that is not about one task reads as the single dry run's, and never as
// an unknown outcome: a dry run writes nothing.
func TestTaskCreateDryRunBatchNonPositionErrors4268(t *testing.T) {
	batch := writeBatch1565(t, `[{"task":{"title":"a"}},{"task":{"title":"b"}}]`)
	run := func(t *testing.T, handler http.HandlerFunc, args ...string) error {
		writeTeamBinding(t)
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		setTeamBindingServer(t, srv.URL)
		f, _ := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(append([]string{"--server", srv.URL, "team", "task", "create"}, args...))
		return root.Execute()
	}
	for name, handler := range map[string]http.HandlerFunc{
		"busy": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(errorResponse1565("TEAM_READ_BUSY", "busy", nil)))
		},
		"dropped connection": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	} {
		t.Run(name, func(t *testing.T) {
			single := run(t, handler, "x", "--dry-run")
			got := run(t, handler, "--batch-file", batch, "--dry-run")
			if single == nil || got == nil {
				t.Fatalf("single=%v batch=%v", single, got)
			}
			// The two name different URLs, so compare with the address cut out.
			host := regexp.MustCompile(`127\.0\.0\.1:\d+`)
			if exitCodeFor(got) != 7 || exitCodeFor(single) != 7 || host.ReplaceAllString(errText(got), "H") != host.ReplaceAllString(errText(single), "H") || strings.Contains(errText(got), "outcome unknown") {
				t.Errorf("batch (%d) %q, single (%d) %q", exitCodeFor(got), errText(got), exitCodeFor(single), errText(single))
			}
		})
	}
}

func TestTaskCreateDryRunOldServerWithASuggestion4268(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = `{"errors":[{"message":"Unknown type \"PreviewAgentTaskMatchItemInput\". Did you mean \"CreateAgentTaskInput\"?","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"previewAgentTaskMatch\" on type \"Query\". Did you mean \"agentTask\"?","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, _, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
	if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "newer server") || !strings.Contains(errText(err), "nothing was created") {
		t.Fatalf("err=%v exit=%d", err, exitCodeFor(err))
	}
}

const dryRunNoPick4315 = `{"position":%d,"named":false,"failureReason":"NO_ROLE","pick":null,"candidates":[]}`

func noPickPreview4315(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(dryRunNoPick4315, i+1)
	}
	return `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":null,"items":[` + strings.Join(items, ",") + `]}}}`
}

// A backlog task with no pick is not "unassigned for the automatic match": the
// backlog note wins over the no-pick note (cli#4315 item 1; cor:agt:060:10).
func TestTaskCreateDryRunBacklogNoPickSaysBacklog4315(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = noPickPreview4315(1)
	_, out, err := runTeamTask(t, r, "team", "task", "create", "x", "--status", "backlog", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a backlog task is not matched until it is made ready") || strings.Contains(out, "unassigned for the automatic match") {
		t.Errorf("backlog with no pick:\n%s", out)
	}
}

// Every task unmatched and none asked to match: the without --match note prints once
// for the batch; when the tasks differ each keeps its own (cli#4315 item 2).
func TestTaskCreateDryRunBatchNoteOncePerBatch4315(t *testing.T) {
	const note = "without --match (match: true) a real create leaves this unassigned for the automatic match"
	const batchNote = "without --match (match: true) a real create leaves these tasks unassigned for the automatic match"
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = noPickPreview4315(3)
	p := writeBatch1565(t, `[{"task":{"title":"a"}},{"task":{"title":"b"}},{"task":{"title":"c"}}]`)
	_, out, err := runTeamTask(t, r, "team", "task", "create", "--batch-file", p, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, batchNote); n != 1 || strings.Contains(out, note) {
		t.Errorf("batch note printed %d times, want once and no per-task note:\n%s", n, out)
	}

	// Differing tasks: one is backlog; the two unmatched ones keep their own note.
	p = writeBatch1565(t, `[{"task":{"title":"a"}},{"task":{"title":"b","status":"BACKLOG"}},{"task":{"title":"c"}}]`)
	_, out, err = runTeamTask(t, r, "team", "task", "create", "--batch-file", p, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, batchNote) {
		t.Errorf("differing batch must not print the batch note:\n%s", out)
	}
	if n := strings.Count(out, note); n != 2 {
		t.Errorf("differing batch: note printed %d times, want 2 (one per unmatched task):\n%s", n, out)
	}
	if !strings.Contains(out, "a backlog task is not matched until it is made ready") {
		t.Errorf("backlog note lost:\n%s", out)
	}
}

// Each condition that keeps a task out of the batch note, and the refused batch
// (cli#4315 review: the note must not contradict "nothing would be created").
func TestTaskCreateDryRunBatchNoteSuppressions4315(t *testing.T) {
	const note = "without --match (match: true) a real create leaves this unassigned for the automatic match"
	const batchNote = "leaves these tasks unassigned"
	pickItem := `{"position":2,"named":false,"failureReason":null,"pick":{"name":"Kim","workerId":"w","family":"codex","live":true,"needsHostStart":false},"candidates":[]}`
	noPick := func(pos int) string { return fmt.Sprintf(dryRunNoPick4315, pos) }
	wrap := func(refusal string, items ...string) string {
		return `{"data":{"previewAgentTaskMatch":{"takenAt":"t","refusal":` + refusal + `,"items":[` + strings.Join(items, ",") + `]}}}`
	}
	two := `[{"task":{"title":"a"}},{"task":{"title":"b"}}]`
	cases := []struct {
		name, preview, batch string
		extra                []string
		batchNote            bool
	}{
		{"one has a pick", wrap("null", noPick(1), pickItem), two, nil, false},
		{"match requested on every task", wrap("null", noPick(1), noPick(2)), `[{"task":{"title":"a","match":true}},{"task":{"title":"b","match":true}}]`, nil, false},
		{"one names its assignee", wrap("null", noPick(1), `{"position":2,"named":true,"failureReason":null,"pick":null,"candidates":[]}`), `[{"task":{"title":"a"}},{"task":{"title":"b","assignee":{"worker":"Kim"}}}]`, nil, false},
		{"refused batch", wrap(`{"position":2,"reason":"NO_ROLE"}`, noPick(1), noPick(2)), two, nil, false},
		{"all unmatched", wrap("null", noPick(1), noPick(2)), two, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := dryRunResponses3820()
			r["AgentTaskMatchPreview"] = c.preview
			p := writeBatch1565(t, c.batch)
			_, out, err := runTeamTask(t, r, "team", "task", "create", "--batch-file", p, "--dry-run")
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(out, batchNote); got != c.batchNote {
				t.Errorf("batch note present = %v, want %v:\n%s", got, c.batchNote, out)
			}
			if !c.batchNote && c.name == "refused batch" && !strings.Contains(out, note) {
				t.Errorf("a refused batch keeps the per-task notes:\n%s", out)
			}
		})
	}
}

// One task keeps its own note, never the batch wording.
func TestTaskCreateDryRunSingleTaskKeepsItsNote4315(t *testing.T) {
	r := dryRunResponses3820()
	r["AgentTaskMatchPreview"] = noPickPreview4315(1)
	_, out, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a real create leaves this unassigned for the automatic match") || strings.Contains(out, "these tasks") {
		t.Errorf("single task:\n%s", out)
	}
}
