package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// hadron-cli#4407 (hadron-server#8214), PR A: `team worker get` shows the worker's own open-task limit.
// The field is a working-state field, masked like lifecycleOverride, so null is "no limit of its own" OR
// "not visible to you": the human view prints a line only for a number, --json carries the number or
// null, and a server without the field keeps `worker get` working with null.

func workerGetLimit4407(t *testing.T, limitResp string, args ...string) (string, error) {
	t.Helper()
	teamGitDir(t)
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		switch op {
		case "GetWorker":
			return `{"data":{"worker":` + profileWorkerJSON + `}}`
		case "GetWorkerProfile":
			return profileNames
		case "GetWorkerOpenTaskLimit":
			return limitResp
		}
		return ""
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"team", "worker", "get", profileHexID}, args...), "--server", gql.URL))
	err := root.Execute()
	return out.String(), err
}

func limitLine4407(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "  open task limit") || strings.HasPrefix(l, "  own open task limit") {
			return l
		}
	}
	return ""
}

func TestWorkerGetShowsItsOwnOpenTaskLimit4407(t *testing.T) {
	out, err := workerGetLimit4407(t, `{"data":{"worker":{"openTaskLimit":2}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := limitLine4407(out); got != "  own open task limit: 2" {
		t.Errorf("line = %q:\n%s", got, out)
	}
	jout, err := workerGetLimit4407(t, `{"data":{"worker":{"openTaskLimit":2}}}`, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(jout), &got); err != nil {
		t.Fatal(err)
	}
	if got["openTaskLimit"] != 2.0 {
		t.Errorf("openTaskLimit = %v:\n%s", got["openTaskLimit"], jout)
	}
}

// Null prints no line (it could be a mask) and --json carries an explicit null, present, not omitted.
func TestWorkerGetNullOpenTaskLimitPrintsNothingAndIsNullInJSON4407(t *testing.T) {
	out, err := workerGetLimit4407(t, `{"data":{"worker":{"openTaskLimit":null}}}`)
	if err != nil || limitLine4407(out) != "" {
		t.Fatalf("a null limit prints no line: %v\n%s", err, out)
	}
	jout, err := workerGetLimit4407(t, `{"data":{"worker":{"openTaskLimit":null}}}`, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jout), &got); err != nil {
		t.Fatal(err)
	}
	if v, ok := got["openTaskLimit"]; !ok || string(v) != "null" {
		t.Errorf("openTaskLimit must be present and null: %q (present=%v)", v, ok)
	}
}

func TestWorkerGetOpenTaskLimitOnAnOlderServerReadsAsNull4407(t *testing.T) {
	old := `{"errors":[{"message":"Cannot query field \"openTaskLimit\" on type \"Worker\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	out, err := workerGetLimit4407(t, old)
	if err != nil || limitLine4407(out) != "" {
		t.Fatalf("an older server's worker get still answers, with no line: %v\n%s", err, out)
	}
	jout, err := workerGetLimit4407(t, old, "--json")
	if err != nil || !strings.Contains(jout, `"openTaskLimit": null`) {
		t.Fatalf("an older server reads as null: %v\n%s", err, jout)
	}
	// Any other refusal is not read as an old server.
	if _, err := workerGetLimit4407(t, `{"errors":[{"message":"no.","extensions":{"code":"FORBIDDEN"}}]}`); err == nil {
		t.Fatal("a refusal other than the unknown field must surface")
	}
}

// Split selection: no shared worker document selects the field.
func TestNoSharedWorkerDocumentSelectsTheOpenTaskLimit4407(t *testing.T) {
	for name, q := range map[string]string{
		"GetWorker": gen.GetWorker_Operation, "GetWorkerProfile": gen.GetWorkerProfile_Operation, "GetWorkerAvailability": gen.GetWorkerAvailability_Operation,
		"GetWorkerModelGroups": gen.GetWorkerModelGroups_Operation,
	} {
		if strings.Contains(q, "openTaskLimit") {
			t.Errorf("%s selects openTaskLimit: a server without it would reject the whole document", name)
		}
	}
	if !strings.Contains(gen.GetWorkerOpenTaskLimit_Operation, "openTaskLimit") {
		t.Error("GetWorkerOpenTaskLimit must select it")
	}
}
