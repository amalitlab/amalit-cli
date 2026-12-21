package cmd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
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
	for _, want := range []string{"dry run: nothing was created", "A snapshot", "without match: true leaves the task unassigned", "would pick Georgia (claude), live", "eligible, ranked after the pick: Hana", "out: Ivo: NAME_EXCLUDED (the task excludes it by name)"} {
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
	for _, want := range []string{"out: Georgia: TAKEN_IN_BATCH (another task of this call has it) by task 1", "REFUSED at task 2 (NOBODY_FREE", "all or none"} {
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
	r["AgentTaskMatchPreview"] = `{"errors":[{"message":"Cannot query field \"previewAgentTaskMatch\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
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
			_, _, err := runTeamTask(t, r, "team", "task", "create", "x", "--dry-run")
			if name == "null candidate" {
				return // a null candidate is skipped; the rest still prints
			}
			if exitCodeFor(err) != 2 || !strings.Contains(errText(err), "nothing was created") {
				t.Fatalf("err=%v exit=%d", err, exitCodeFor(err))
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

// Every field the preview takes is a field of a create (plus the batch item's blockedByPositions),
// so the decode in previewItemFromTask drops nothing a create would send that decides the match
// (blind F6). A match-deciding field added to the preview but not to the create fails here.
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
