package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// cli#3926 (hadron-server#1620, cor:agt:020:02): `worker cast --dry-run` prints the final name as typed and the
// server's `nameWarning`, and carries it in the --json shape. A server before the field refuses the selection; the
// preview still works, with no warning.

const nameWarningText3926 = "all lower case: the name is stored exactly as typed"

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
		_, _ = w.Write([]byte(respond(body.Query)))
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
	for _, name := range []string{"steve", "STEVE"} {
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
	for _, name := range []string{"Steve", "McKay", "de Vries", "42"} {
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
	resp["CastWorkerPreviewInstructed"] = `{"data":{"castWorkerPreview":{"name":"Uma","role":"qa-engineer","agentId":"agt9","agentName":"QA","prompt":null,"teamPlacement":"NO_TEAM","reportsToWorkerId":null,"nameWarning":"` + nameWarningText3926 + `"}}}`
	_, r := run1594(run1592{bound: true, response: resp}).exec(t, cmds1594[1].args(app1594, "--instruction", instrTask1592)...)
	if r.err != nil || !strings.Contains(r.out, nameWarningText3926) {
		t.Fatalf("instructed preview: err %v out %q", r.err, r.out)
	}
}
