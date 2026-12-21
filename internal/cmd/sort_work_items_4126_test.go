package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4126 slice 3: --sort on `team session work-items`.

const workItems4126Empty = `{"data":{"teamWorkItems":{"total":0,"items":[]}}}`

func workItem4126(node, at string) string {
	return `{"nodeId":"` + node + `","sessionId":"s1","workerId":"wkr1","workerName":"Iris","tool":"claude","kind":"pr","ref":"acme/w#1","action":"opened","at":"` + at + `","model":null,"detail":null}`
}

var workItems4126Args = []string{"team", "session", "work-items", "--app", "hrn:app:acme.com:eng-team", "--worker", "Iris"}

func TestWorkItemsSortWire4126(t *testing.T) {
	args := append(append([]string{}, workItems4126Args...), "--sort", "at:desc,kind", "--sort", "model:asc", "--limit", "5", "--offset", "2", "--json")
	_, stderr, code, calls, _ := sort4126Run(t, func(string) string { return workItems4126Empty }, args...)
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	v := sort4126Vars(t, calls, "TeamWorkItemsByWorkerSorted")
	want := []any{
		map[string]any{"field": "at", "direction": "desc"},
		map[string]any{"field": "kind"}, // no direction: omitted, never null
		map[string]any{"field": "model", "direction": "asc"},
	}
	if got, _ := json.Marshal(v["sort"]); string(got) != mustJSON4126(want) {
		t.Errorf("sort = %s, want %s", got, mustJSON4126(want))
	}
	if v["workerRef"] != "Iris" || v["limit"] != float64(5) || v["offset"] != float64(2) {
		t.Errorf("worker filter and paging must ride with the sort: %#v", v)
	}
}

// No flag, no sort: the unsorted document is sent unchanged.
func TestWorkItemsNoSortSendsPlainDocument4126(t *testing.T) {
	args := append(append([]string{}, workItems4126Args...), "--json")
	_, stderr, code, calls, ops := sort4126Run(t, func(string) string { return workItems4126Empty }, args...)
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	for _, op := range ops {
		if strings.Contains(op, "Sorted") {
			t.Errorf("no --sort must not send %s", op)
		}
	}
	if _, has := sort4126Vars(t, calls, "TeamWorkItemsByWorker")["sort"]; has {
		t.Error("sort present without the flag")
	}
}

// A key outside the generated enum (including the two the server leaves out),
// a bad direction and an empty key are usage errors with nothing sent.
func TestWorkItemsSortRefusedBeforeAnyCall4126(t *testing.T) {
	for _, arg := range []string{"workerName", "sessionId", "At", "at:up", "at:", ",kind", "kind,", ":asc"} {
		args := append(append([]string{}, workItems4126Args...), "--sort", arg)
		_, stderr, code, _, ops := sort4126Run(t, func(string) string { return workItems4126Empty }, args...)
		if code != exitcode.Usage || len(ops) != 0 {
			t.Errorf("--sort %q: code %d, calls %v, stderr %s", arg, code, ops, stderr)
		}
		if arg == "workerName" && !strings.Contains(stderr, "action, at, kind, model, tool") {
			t.Errorf("the refusal must list the enum: %s", stderr)
		}
	}
}

// The server's refusal (a repeated field, or a server without the argument) is shown.
func TestWorkItemsSortServerRefusalShown4126(t *testing.T) {
	args := append(append([]string{}, workItems4126Args...), "--sort", "kind,kind:desc")
	_, stderr, code, _, _ := sort4126Run(t, func(string) string {
		return `{"errors":[{"message":"sort names kind twice","extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`
	}, args...)
	if code == 0 || !strings.Contains(stderr, "sort names kind twice") {
		t.Errorf("code %d, stderr %s", code, stderr)
	}
}

// The rows come back in the server's order: the CLI never re-sorts them.
func TestWorkItemsSortKeepsServerOrder4126(t *testing.T) {
	body := `{"data":{"teamWorkItems":{"total":3,"items":[` + workItem4126("n-b", "2026-01-02T00:00:00Z") + `,` + workItem4126("n-a", "2026-01-03T00:00:00Z") + `,` + workItem4126("n-c", "2026-01-01T00:00:00Z") + `]}}}`
	args := append(append([]string{}, workItems4126Args...), "--sort", "kind", "--json")
	out, stderr, code, _, _ := sort4126Run(t, func(string) string { return body }, args...)
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	var page struct {
		Total int `json:"total"`
		Items []struct {
			NodeID string `json:"nodeId"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range page.Items {
		got = append(got, it.NodeID)
	}
	if strings.Join(got, ",") != "n-b,n-a,n-c" || page.Total != 3 {
		t.Errorf("order %v total %d", got, page.Total)
	}
}

// An empty --sort value is not an absent flag (cli#4191): exit 2, nothing sent,
// alone or beside a real key.
func TestWorkItemsEmptySortRefused4126(t *testing.T) {
	for _, extra := range [][]string{{"--sort", ""}, {"--sort="}, {"--sort", "", "--sort", "kind"}} {
		args := append(append([]string{}, workItems4126Args...), extra...)
		_, stderr, code, _, ops := sort4126Run(t, func(string) string { return workItems4126Empty }, args...)
		if code != exitcode.Usage || len(ops) != 0 {
			t.Errorf("%q: code %d, calls %v, stderr %s", extra, code, ops, stderr)
		}
	}
}
