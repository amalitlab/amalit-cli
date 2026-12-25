package cmd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// amalit-cli#4387 over amalit-server#7987/#8139: `team usage show --by-worker` shows
// accountUseByWorker: account, worker, task, events, taskAmbiguousEvents and tokens, with a
// `since` filter. Through the real command with a stub server.

const (
	rowAttributed = `{"account":"claude-main","worker":{"id":"w1","name":"Jessie"},"task":{"id":"t1","handle":"AT0.1.1","title":"Build x"},"events":12,"taskAmbiguousEvents":0,"tokensIn":"3000000000","tokensOut":"4500"}`
	rowAmbiguous  = `{"account":"claude-main","worker":{"id":"w1","name":"Jessie"},"task":null,"events":5,"taskAmbiguousEvents":5,"tokensIn":"10","tokensOut":"20"}`
	rowNoAccount  = `{"account":null,"worker":null,"task":null,"events":2,"taskAmbiguousEvents":0,"tokensIn":"0","tokensOut":"0"}`
)

func byWorkerPage(since, next string, rows ...string) string {
	q := func(s string) string {
		if s == "" {
			return "null"
		}
		return `"` + s + `"`
	}
	return `{"data":{"accountUseByWorker":{"since":` + q(since) + `,"nextCursor":` + q(next) + `,"rows":[` + strings.Join(rows, ",") + `]}}}`
}

func runByWorker(t *testing.T, resp map[string]string, argv ...string) (*[]attnCall, string, string, error) {
	t.Helper()
	writeTeamBinding(t)
	srv, calls := attnServer(t, resp)
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "team", "usage", "show", "--by-worker"}, argv...))
	err := root.Execute()
	return calls, out.String(), f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

func byWorkerCalls(calls *[]attnCall) []attnCall {
	var got []attnCall
	for _, c := range *calls {
		if c.Op == "AccountUseByWorker" {
			got = append(got, c)
		}
	}
	return got
}

// Every part of a row, a null part as null (never a made-up value), tokens as the server's decimal strings.
func TestUsageByWorkerJSONCarriesEveryPart4387(t *testing.T) {
	calls, out, _, err := runByWorker(t, map[string]string{"AccountUseByWorker": byWorkerPage("2026-12-01T00:00:00Z", "", rowAttributed, rowAmbiguous, rowNoAccount)},
		"--since", "2026-12-10T00:00:00Z", "--json")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	var got struct {
		Since *string `json:"since"`
		Rows  []struct {
			Account *string `json:"account"`
			Worker  *struct {
				ID, Name string
			} `json:"worker"`
			Task *struct {
				ID, Handle, Title string
			} `json:"task"`
			Events              int    `json:"events"`
			TaskAmbiguousEvents int    `json:"taskAmbiguousEvents"`
			TokensIn            string `json:"tokensIn"`
			TokensOut           string `json:"tokensOut"`
		} `json:"rows"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not json: %v\n%s", err, out)
	}
	if len(got.Rows) != 3 || got.Since == nil || *got.Since != "2026-12-01T00:00:00Z" {
		t.Fatalf("rows/since wrong: %s", out)
	}
	r0, r1, r2 := got.Rows[0], got.Rows[1], got.Rows[2]
	if r0.Account == nil || *r0.Account != "claude-main" || r0.Worker == nil || r0.Worker.Name != "Jessie" {
		t.Errorf("account and worker must be carried: %+v", r0)
	}
	if r0.Task == nil || r0.Task.Handle != "AT0.1.1" || r0.TokensIn != "3000000000" || r0.Events != 12 {
		t.Errorf("attributed row wrong: %+v", r0)
	}
	if r1.Task != nil || r1.TaskAmbiguousEvents != 5 {
		t.Errorf("an ambiguous row must have no task and its count, not an invented task: %+v", r1)
	}
	if r2.Account != nil || r2.Worker != nil {
		t.Errorf("unattributed parts must stay null: %+v", r2)
	}
	if n := len(byWorkerCalls(calls)); n != 1 {
		t.Errorf("want 1 AccountUseByWorker call, got %d", n)
	}
}

// An empty window is rows [] (never null).
func TestUsageByWorkerEmptyIsAnEmptyList4387(t *testing.T) {
	_, out, _, err := runByWorker(t, map[string]string{"AccountUseByWorker": byWorkerPage("", "")}, "--json")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !strings.Contains(out, `"rows": []`) && !strings.Contains(out, `"rows":[]`) {
		t.Errorf("empty rows must render []: %s", out)
	}
}

// --since is the window's start, `to` is now, and the filters ride as arguments only when given.
func TestUsageByWorkerSendsTheWindowAndOnlyGivenFilters4387(t *testing.T) {
	calls, _, _, err := runByWorker(t, map[string]string{"AccountUseByWorker": byWorkerPage("", "")}, "--since", "2026-12-10T00:00:00Z")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	c := byWorkerCalls(calls)[0]
	if c.Vars["from"] != "2026-12-10T00:00:00Z" {
		t.Errorf("from = %v", c.Vars["from"])
	}
	to, perr := time.Parse(time.RFC3339, c.Vars["to"].(string))
	if perr != nil || time.Since(to) > time.Minute || time.Until(to) > time.Minute {
		t.Errorf("to must be about now: %v (%v)", c.Vars["to"], perr)
	}
	for _, k := range []string{"account", "workerRef", "after"} {
		if _, has := c.Vars[k]; has {
			t.Errorf("%s sent without being asked (omitted means no filter, null is not the same): %v", k, c.Vars)
		}
	}
	calls, _, _, _ = runByWorker(t, map[string]string{"AccountUseByWorker": byWorkerPage("", "")}, "--account", "claude-main", "--worker", "Jessie")
	c = byWorkerCalls(calls)[0]
	if c.Vars["account"] != "claude-main" || c.Vars["workerRef"] != "Jessie" {
		t.Errorf("filters not sent: %v", c.Vars)
	}
}

// A duration is accepted: --since 48h starts the window 48 hours before now.
func TestUsageByWorkerSinceTakesADuration4387(t *testing.T) {
	calls, _, _, err := runByWorker(t, map[string]string{"AccountUseByWorker": byWorkerPage("", "")}, "--since", "3d")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	c := byWorkerCalls(calls)[0]
	from, _ := time.Parse(time.RFC3339, c.Vars["from"].(string))
	to, _ := time.Parse(time.RFC3339, c.Vars["to"].(string))
	if d := to.Sub(from); d < 71*time.Hour || d > 73*time.Hour {
		t.Errorf("3d window is %v", d)
	}
}

// Every page is read: the whole window is the contract, not the first page.
func TestUsageByWorkerPagesToExhaustion4387(t *testing.T) {
	responses := map[string]string{"AccountUseByWorker": byWorkerPage("", "CUR1", rowAttributed)}
	n := 0
	writeTeamBinding(t)
	srv, calls := attnServerHook(t, responses, func(op string) {
		if op == "AccountUseByWorker" {
			n++
			if n == 2 { // the hook runs as a call arrives, before its answer is picked
				setAttnResponse(responses, op, byWorkerPage("", "", rowAmbiguous))
			}
		}
	})
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "usage", "show", "--by-worker", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("err: %v", err)
	}
	cs := byWorkerCalls(calls)
	if len(cs) != 2 || cs[1].Vars["after"] != "CUR1" {
		t.Fatalf("want 2 calls, the second after CUR1: %+v", cs)
	}
	if strings.Count(out.String(), `"events"`) != 2 {
		t.Errorf("both pages' rows must be shown: %s", out.String())
	}
}

// The table shows an unattributed part as a dash and says what a row with no task means.
func TestUsageByWorkerTableShowsDashesAndTheSinceNote4387(t *testing.T) {
	_, out, errOut, err := runByWorker(t, map[string]string{"AccountUseByWorker": byWorkerPage("2026-12-12T00:00:00Z", "", rowAttributed, rowAmbiguous, rowNoAccount)},
		"--since", "2026-12-10T00:00:00Z")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	for _, want := range []string{"ACCOUNT", "WORKER", "TASK", "EVENTS", "AMBIGUOUS", "Jessie", "AT0.1.1", "3000000000"} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errOut, "2026-12-12T00:00:00Z") {
		t.Errorf("a window that starts before the first recorded account must say use before it carries none: %q", errOut)
	}
}

// A window of more than 31 days is the server's refusal, shown as a usage error; a bad --since is refused before any request.
func TestUsageByWorkerRefusals4387(t *testing.T) {
	calls, _, _, err := runByWorker(t, map[string]string{"AccountUseByWorker": byWorkerPage("", "")}, "--since", "yesterday")
	if code := exitCodeFor(err); err == nil || code != 2 {
		t.Fatalf("a bad --since must be a usage error, got %v (%d)", err, code)
	}
	if len(byWorkerCalls(calls)) != 0 {
		t.Errorf("a bad --since must send nothing")
	}
	_, _, _, err = runByWorker(t, map[string]string{"AccountUseByWorker": `{"errors":[{"message":"x","extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`}, "--since", "60d")
	if code := exitCodeFor(err); err == nil || code != 2 {
		t.Errorf("the server's BAD_USER_INPUT must map to a usage error, got %v (%d)", err, code)
	}
}

// A server without the field is "too old", not a raw validation error.
func TestUsageByWorkerOldServer4387(t *testing.T) {
	_, _, _, err := runByWorker(t, map[string]string{"AccountUseByWorker": `{"errors":[{"message":"Cannot query field \"accountUseByWorker\" on type \"Query\"."}]}`})
	if err == nil || !strings.Contains(err.Error(), "too old") {
		t.Errorf("want a too-old message, got %v", err)
	}
}

// A null answer with no errors is a refusal to answer, not a panic.
func TestUsageByWorkerNullAnswerIsAnError4387(t *testing.T) {
	_, _, _, err := runByWorker(t, map[string]string{"AccountUseByWorker": `{"data":{"accountUseByWorker":null}}`})
	if err == nil || exitCodeFor(err) == 0 {
		t.Fatalf("a null answer must be an error, got %v", err)
	}
}

// An empty filter is refused (it would silently mean "no filter"), and an absurd day count is refused, not wrapped.
func TestUsageByWorkerRefusesEmptyFiltersAndOverflow4387(t *testing.T) {
	for _, argv := range [][]string{{"--account", ""}, {"--worker", " "}, {"--since", "999999999999d"}, {"--since", "0d"}, {"--since", "-1h"}} {
		calls, _, _, err := runByWorker(t, map[string]string{"AccountUseByWorker": byWorkerPage("", "")}, argv...)
		if exitCodeFor(err) != 2 {
			t.Errorf("%v: want a usage error, got %v", argv, err)
		}
		if len(byWorkerCalls(calls)) != 0 {
			t.Errorf("%v: nothing may be sent", argv)
		}
	}
}
