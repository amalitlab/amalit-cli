package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// cli#3926 (hadron-server#1620, cor:agt:020:02): `worker cast --dry-run` prints the final name as typed and the
// server's `nameWarning`, and carries it in the --json shape. A server before the field refuses the selection; the
// preview still works, with no warning.

const nameWarningText3926 = `This name is all lower case; it is stored exactly as typed ("steve") and is permanent.`

const nameWarningRefusal3926 = `{"errors":[{"message":"Cannot query field \"nameWarning\" on type \"CastWorkerPreview\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

func previewAnswer3926(name string, warning *string) string {
	w := `null`
	if warning != nil {
		b, _ := json.Marshal(*warning)
		w = string(b)
	}
	n, _ := json.Marshal(name)
	return `{"data":{"castWorkerPreview":{"name":` + string(n) + `,"role":null,"agentId":"agt1","agentName":"backend-engineer","prompt":null,"teamPlacement":"UNSET","reportsToWorkerId":null,"nameWarning":` + w + `}}}`
}

// previewServer3926 answers CastWorkerPreview through respond(query) and records every query it was sent.
func previewServer3926(t *testing.T, respond func(query string) string) (url string, queries func() []string) {
	t.Helper()
	return previewServerStatus3926(t, func(q string) (int, string) { return http.StatusOK, respond(q) })
}

// previewServerStatus3926 is previewServer3926 with the HTTP status of each answer under the test's control.
func previewServerStatus3926(t *testing.T, respond func(query string) (int, string)) (url string, queries func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var body struct {
			OperationName string `json:"operationName"`
			Query         string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if body.OperationName != "CastWorkerPreview" {
			_, _ = w.Write([]byte(`{"errors":[{"message":"unexpected operation"}]}`))
			return
		}
		mu.Lock()
		seen = append(seen, body.Query)
		mu.Unlock()
		status, answer := respond(body.Query)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), seen...) }
}

func dryRun3926(t *testing.T, url, name string, extra ...string) (string, error) {
	t.Helper()
	args := append([]string{"team", "worker", "cast", "--dry-run", "--app", "acme.com:eng-team", "--role", "backend-engineer", "--name", name}, extra...)
	_, out, err := runCmd(t, url, args...)
	return out, err
}

// Acceptance 1: the name as typed, and the warning, in the text output.
func TestCastDryRunPrintsTheNameWarning3926(t *testing.T) {
	for _, name := range []string{"STEVE"} {
		w := nameWarningText3926
		url, _ := previewServer3926(t, func(string) string { return previewAnswer3926(name, &w) })
		out, err := dryRun3926(t, url, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(out, "would cast "+name) || !strings.Contains(out, nameWarningText3926) {
			t.Errorf("%s: the dry run must print the name as typed and the warning: %s", name, out)
		}
	}
}

// Acceptance 2: no warning from the server, none printed.
func TestCastDryRunPrintsNoWarningWhenThereIsNone3926(t *testing.T) {
	for _, name := range []string{"de Vries"} {
		url, _ := previewServer3926(t, func(string) string { return previewAnswer3926(name, nil) })
		out, err := dryRun3926(t, url, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(strings.ToLower(out), "warning") || !strings.Contains(out, "would cast "+name) {
			t.Errorf("%s: no warning expected: %s", name, out)
		}
	}
}

// Acceptance 3: --json carries nameWarning; with none it is absent, as it is from a server without the field.
func TestCastDryRunJSONCarriesTheNameWarning3926(t *testing.T) {
	w := nameWarningText3926
	url, _ := previewServer3926(t, func(string) string { return previewAnswer3926("steve", &w) })
	out, err := dryRun3926(t, url, "steve", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("--json: %v (%s)", err, out)
	}
	if dto["nameWarning"] != nameWarningText3926 || dto["name"] != "steve" {
		t.Errorf("--json must carry name as typed and nameWarning: %s", out)
	}

	url, _ = previewServer3926(t, func(string) string { return previewAnswer3926("Steve", nil) })
	out, err = dryRun3926(t, url, "Steve", "--json")
	if err != nil {
		t.Fatal(err)
	}
	dto = map[string]any{}
	_ = json.Unmarshal([]byte(out), &dto)
	if _, present := dto["nameWarning"]; present {
		t.Errorf("no warning leaves nameWarning absent: %s", out)
	}
}

// Acceptance 3, older server: the selection is refused once, the preview is asked again without it, and the answer
// has no warning.
func TestCastDryRunAgainstAServerWithoutNameWarning3926(t *testing.T) {
	url, queries := previewServer3926(t, func(q string) string {
		if strings.Contains(q, "nameWarning") {
			return nameWarningRefusal3926
		}
		return `{"data":{"castWorkerPreview":{"name":"steve","role":null,"agentId":"agt1","agentName":"backend-engineer","prompt":null,"teamPlacement":"UNSET","reportsToWorkerId":null}}}`
	})
	out, err := dryRun3926(t, url, "steve", "--json")
	if err != nil {
		t.Fatalf("an older server must still preview: %v", err)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil || dto["name"] != "steve" {
		t.Fatalf("--json: %v (%s)", err, out)
	}
	if _, present := dto["nameWarning"]; present {
		t.Errorf("an older server leaves nameWarning absent: %s", out)
	}
	qs := queries()
	if len(qs) != 2 || !strings.Contains(qs[0], "nameWarning") || strings.Contains(qs[1], "nameWarning") {
		t.Errorf("want one refused request then one without the field, got %d: %q", len(qs), qs)
	}
}

// Any other validation refusal is the answer, not a reason to retry.
func TestCastDryRunDoesNotRetryAnotherRefusal3926(t *testing.T) {
	url, queries := previewServer3926(t, func(string) string {
		return `{"errors":[{"message":"Cannot query field \"agentName\" on type \"CastWorkerPreview\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	})
	if _, err := dryRun3926(t, url, "steve"); err == nil {
		t.Fatal("want the refusal back")
	}
	if n := len(queries()); n != 1 {
		t.Errorf("made %d requests, want 1", n)
	}
}

// A real server may answer a validation refusal with HTTP 400, not 200: the fallback must read the envelope of a
// non-200 answer the same way (blind P2, cli#3926).
func TestCastDryRunAgainstAServerThatRefusesWith400_3926(t *testing.T) {
	url, queries := previewServerStatus3926(t, func(q string) (int, string) {
		if strings.Contains(q, "nameWarning") {
			return http.StatusBadRequest, nameWarningRefusal3926
		}
		return http.StatusOK, `{"data":{"castWorkerPreview":{"name":"steve","role":null,"agentId":"agt1","agentName":"backend-engineer","prompt":null,"teamPlacement":"UNSET","reportsToWorkerId":null}}}`
	})
	out, err := dryRun3926(t, url, "steve")
	if err != nil {
		t.Fatalf("a 400 refusal of nameWarning must still fall back: %v", err)
	}
	if !strings.Contains(out, "would cast steve") || len(queries()) != 2 {
		t.Errorf("want the preview after one retry (2 requests), got %d: %s", len(queries()), out)
	}
}

// A blank warning is no warning: nothing printed and nothing in --json.
func TestCastDryRunBlankWarningIsNoWarning3926(t *testing.T) {
	blank := ""
	url, _ := previewServer3926(t, func(string) string { return previewAnswer3926("steve", &blank) })
	out, err := dryRun3926(t, url, "steve", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "nameWarning") {
		t.Errorf("a blank warning must be absent: %s", out)
	}
	text, err := dryRun3926(t, url, "steve")
	if err != nil || strings.Contains(text, "warning") {
		t.Errorf("a blank warning prints nothing: %v %s", err, text)
	}
}

// A refusal of nameWarning that comes with any other error is not the version refusal alone: no retry, the error is
// the answer (review:a-compatibility-fallback-accepts-only-the-version-refusal).
func TestCastDryRunDoesNotRetryAMixedRefusal3926(t *testing.T) {
	url, queries := previewServer3926(t, func(string) string {
		return `{"errors":[{"message":"Cannot query field \"nameWarning\" on type \"CastWorkerPreview\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Forbidden","extensions":{"code":"FORBIDDEN"}}]}`
	})
	if _, err := dryRun3926(t, url, "steve"); err == nil {
		t.Fatal("want the error back")
	}
	if n := len(queries()); n != 1 {
		t.Errorf("made %d requests, want 1", n)
	}
}

// The instructed preview (--instruction) carries the warning too.
func TestCastDryRunInstructedCarriesTheNameWarning3926(t *testing.T) {
	resp := responses1594()
	resp["CastWorkerPreviewInstructed"] = `{"data":{"castWorkerPreview":{"name":"Uma","role":"qa-engineer","agentId":"agt9","agentName":"QA","prompt":null,"teamPlacement":"NO_TEAM","reportsToWorkerId":null,"nameWarning":` + quoted3926(nameWarningText3926) + `}}}`
	_, r := run1594(run1592{bound: true, response: resp}).exec(t, cmds1594[1].args(app1594, "--instruction", instrTask1592)...)
	if r.err != nil || !strings.Contains(r.out, nameWarningText3926) {
		t.Fatalf("instructed preview: err %v out %q", r.err, r.out)
	}
}

// quoted3926 is s as a JSON string literal.
func quoted3926(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// cli#4161: the instructed twin of TestCastDryRunAgainstAServerWithoutNameWarning3926. A server before
// hadron-server#1620 refuses the selection on the instructed preview too: the fallback asks again with the same
// instruction and no `nameWarning`, and the name is the one the server returned, with no warning.
func TestCastDryRunInstructedAgainstAServerWithoutNameWarning4161(t *testing.T) {
	resp := responses1594()
	resp["CastWorkerPreviewInstructed"] = `{"data":{"castWorkerPreview":{"name":"uma","role":"qa-engineer","agentId":"agt9","agentName":"QA","prompt":null,"teamPlacement":"NO_TEAM","reportsToWorkerId":null}}}`
	resp[refuseFieldKey4161("CastWorkerPreviewInstructed", "nameWarning")] = nameWarningRefusal3926
	calls, r := run1594(run1592{bound: true, response: resp}).exec(t, append(cmds1594[1].args(app1594, "--instruction", instrTask1592), "--json")...)
	if r.err != nil {
		t.Fatalf("an older server must still preview an instructed cast: %v\n%s", r.err, r.errOut)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(r.out), &dto); err != nil || dto["name"] != "uma" {
		t.Fatalf("--json: %v (%s)", err, r.out)
	}
	if _, present := dto["nameWarning"]; present {
		t.Errorf("an older server leaves nameWarning absent: %s", r.out)
	}
	got := writes1592(calls, "CastWorkerPreviewInstructed")
	if len(got) != 2 || !strings.Contains(got[0].Query, "nameWarning") || strings.Contains(got[1].Query, "nameWarning") {
		t.Fatalf("want one refused request then one without the field, got %d: %+v", len(got), got)
	}
	// The retry is the same operation: the instruction and every other variable are the ones first sent.
	if !reflect.DeepEqual(got[0].Vars, got[1].Vars) || got[1].Vars["instruction"] == nil {
		t.Errorf("the retry changed the variables: %v then %v", got[0].Vars, got[1].Vars)
	}
}
