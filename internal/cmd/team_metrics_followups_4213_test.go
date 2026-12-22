package cmd

// hadron-cli#4213: the follow-ups of the #4207 blind review. A blockers list the
// server did not send, or one whose total contradicts its entries, is a
// malformed answer (exit 1, nothing printed), never "blockers: none". The Full
// path is pinned with a populated answer, so --json is the input field for field.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// populated4213 is metricsFull with every report populated and the three
// server#6313 fields set: two project rows (the second never active, with no
// blockers), three blocker entries, and a project not started.
func populated4213(t *testing.T, edit func(rows []any, top map[string]any)) string {
	t.Helper()
	var top map[string]any
	if err := json.Unmarshal([]byte(metricsFull), &top); err != nil {
		t.Fatal(err)
	}
	ref := func(id, handle string, name, assignee any) map[string]any {
		return map[string]any{"id": id, "handle": handle, "name": name, "assignee": assignee}
	}
	eden := map[string]any{"id": "w1", "kind": "WORKER", "name": "Eden", "urn": "hrn:worker:us.amalit.ai:hadron-dev-team:eden"}
	projects := top["projects"].(map[string]any)
	row0 := projects["items"].([]any)[0].(map[string]any)
	row0["lastActivityAt"] = "2026-11-21T10:00:00Z"
	row0["blockers"] = map[string]any{"total": 3, "truncated": false, "entries": []any{
		map[string]any{"blocked": ref("t1", "AT12.1", "Ship it", eden), "blocker": ref("t2", "AT12.2", nil, nil)},
		map[string]any{"blocked": ref("t1", "AT12.1", "Ship it", eden), "blocker": ref("t3", "AT12.3", "Polish", map[string]any{"id": "u1", "kind": "USER", "name": "holger", "urn": nil})},
		map[string]any{"blocked": ref("t3", "AT12.3", "Polish", nil), "blocker": ref("t4", "AT12.4", "Docs", nil)},
	}}
	row1 := map[string]any{
		"project":  map[string]any{"handle": "AT13", "noProject": false, "taskId": "p13", "title": "Epic B"},
		"children": []any{}, "lastActivityAt": nil,
		"blockers": map[string]any{"total": 0, "truncated": false, "entries": []any{}},
	}
	rows := []any{row0, row1}
	projects["items"] = rows
	top["projectsNotStarted"] = map[string]any{"total": 1, "truncated": false, "items": []any{
		map[string]any{"project": map[string]any{"handle": "AT14", "noProject": false, "taskId": "p14", "title": "Later"}, "createdAt": "2020-01-01T00:00:00Z", "ageSeconds": 93784},
	}}
	if edit != nil {
		edit(rows, top)
	}
	b, err := json.Marshal(top)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func malformed4213(t *testing.T, name, answer string) {
	t.Helper()
	_, out, err := run3953(t, answer)
	if err == nil || exitCodeFor(err) != exitcode.Error || !strings.Contains(err.Error(), "malformed answer") {
		t.Errorf("%s: want exit 1 with the malformed-answer message, got %v", name, err)
	}
	if out != "" {
		t.Errorf("%s: nothing may be printed, least of all an all-clear:\n%s", name, out)
	}
	_, js, err := run3953(t, answer, "--json")
	if err == nil || exitCodeFor(err) != exitcode.Error {
		t.Errorf("%s --json: want exit 1, got %v", name, err)
	}
	if js != "" {
		t.Errorf("%s --json: nothing may be printed:\n%s", name, js)
	}
}

// A null blockers is not "none" (a false all-clear).
func TestTeamMetricsNullBlockersIsMalformed4213(t *testing.T) {
	malformed4213(t, "null blockers", populated4213(t, func(rows []any, _ map[string]any) {
		rows[0].(map[string]any)["blockers"] = nil
	}))
}

// The P2: a total of zero beside entries contradicts itself.
func TestTeamMetricsZeroTotalWithEntriesIsMalformed4213(t *testing.T) {
	malformed4213(t, "total 0 with entries", populated4213(t, func(rows []any, _ map[string]any) {
		rows[0].(map[string]any)["blockers"].(map[string]any)["total"] = 0
	}))
	malformed4213(t, "total 1 with 3 entries", populated4213(t, func(rows []any, _ map[string]any) {
		rows[0].(map[string]any)["blockers"].(map[string]any)["total"] = 1
	}))
	malformed4213(t, "negative total", populated4213(t, func(rows []any, _ map[string]any) {
		rows[0].(map[string]any)["blockers"].(map[string]any)["total"] = -1
		rows[0].(map[string]any)["blockers"].(map[string]any)["entries"] = []any{}
	}))
}

// A blocker entry without both tasks, or a null entry, is malformed too.
func TestTeamMetricsMalformedBlockerEntryIsExit14213(t *testing.T) {
	for name, edit := range map[string]func(entries []any){
		"no blocked task": func(e []any) { e[0].(map[string]any)["blocked"] = nil },
		"no blocker task": func(e []any) { e[1].(map[string]any)["blocker"] = nil },
		"a null entry":    func(e []any) { e[2] = nil },
		"missing both":    func(e []any) { e[0] = map[string]any{} },
	} {
		malformed4213(t, name, populated4213(t, func(rows []any, _ map[string]any) {
			edit(rows[0].(map[string]any)["blockers"].(map[string]any)["entries"].([]any))
		}))
	}
}

// The Full-to-base bridge with a populated answer: startedOwned, projects with
// blockers and last activity, projects not started, workers and flow all
// present, and --json is the input field for field.
func TestTeamMetricsPopulatedFullAnswerJSONIsTheInput4213(t *testing.T) {
	answer := populated4213(t, nil)
	_, out, err := run3953(t, answer, "--json")
	if err != nil {
		t.Fatal(err)
	}
	sameJSON1826(t, out, answer)
}

// Several blocker entries print in the server's order, each task with its name
// and assignee, and the count and the cut are the server's.
func TestTeamMetricsSeveralBlockerEntriesKeepOrder4213(t *testing.T) {
	_, out, err := run3953(t, populated4213(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	var at []int
	for _, want := range []string{
		"blockers: 3",
		"AT12.1 Ship it (Eden) blocked by AT12.2 (unassigned)",
		"AT12.1 Ship it (Eden) blocked by AT12.3 Polish (holger)",
		"AT12.3 Polish (unassigned) blocked by AT12.4 Docs (unassigned)",
	} {
		i := strings.Index(out, want)
		if i < 0 {
			t.Fatalf("text lacks %q:\n%s", want, out)
		}
		at = append(at, i)
	}
	for i := 1; i < len(at); i++ {
		if at[i] < at[i-1] {
			t.Errorf("entries are out of the server's order:\n%s", out)
		}
	}
}

// --ids with the new reports: the ids and names still print and so do the
// project extras and the projects not started.
func TestTeamMetricsIDsWithTheProjectReports4213(t *testing.T) {
	_, out, err := run3953(t, populated4213(t, nil), "--ids")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"t1", "Ship the metrics command", "blockers: 3", "last activity: 2026-11-21T10:00:00Z", "Projects not started: 1", "AT14 Later"} {
		if !strings.Contains(out, want) {
			t.Errorf("--ids text lacks %q:\n%s", want, out)
		}
	}
}

// Started projects visible while projectsNotStarted is null: the rows keep their
// extras and only the not-started report reads "not visible to you".
func TestTeamMetricsProjectsVisibleNotStartedHidden4213(t *testing.T) {
	answer := populated4213(t, func(_ []any, top map[string]any) { top["projectsNotStarted"] = nil })
	_, out, err := run3953(t, answer)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"blockers: 3", "last activity: no activity", "Projects not started: not visible to you"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Started projects: not visible") {
		t.Errorf("the started projects are visible:\n%s", out)
	}
	_, js, err := run3953(t, answer, "--json")
	if err != nil {
		t.Fatal(err)
	}
	sameJSON1826(t, js, answer)
}

// A server that rejects `named` as well as the three fields (older than
// 2026-11-24): the command falls back once, the older read then names the
// missing counts' field itself, exit 2, and no raw validation text reaches the user.
func TestTeamMetricsNamedAndProjectFieldsRejectedTogether4213(t *testing.T) {
	both := strings.Replace(metricsBeforeProjectFields, `{"errors":[`,
		`{"errors":[{"message":"Cannot query field \"named\" on type \"TeamMetricsCount\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},`, 1)
	if both == metricsBeforeProjectFields {
		t.Fatal("the fixture edit changed nothing")
	}
	r := metricsResponses1826(metricsFull)
	r["TeamMetricsFull"] = both
	r["TeamMetrics"] = `{"errors":[{"message":"Cannot query field \"named\" on type \"TeamMetricsCount\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	calls, _, err := runTeamTask(t, r, "team", "metrics")
	if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "counts' named field") {
		t.Fatalf("want the exit-2 named-field floor, got %v", err)
	}
	if strings.Contains(err.Error(), "Cannot query field") {
		t.Errorf("the raw validation text leaked: %v", err)
	}
	if len(metricsCalls1826(calls)) != 1 {
		t.Errorf("the older document is read once: %v", *calls)
	}
}

// A server that rejects only SOME of the three fields is not read partly: the
// fallback needs projectsNotStarted among the rejections, so the other shapes
// are an error, and the older document is never read (all or nothing).
func TestTeamMetricsPartialRejectionIsAnErrorNotAPartialRead4213(t *testing.T) {
	reject := func(field, typ string) string {
		return `{"errors":[{"message":"Cannot query field \"` + field + `\" on type \"` + typ + `\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	}
	for name, resp := range map[string]string{
		"only blockers":       reject("blockers", "TeamMetricsProjectRow"),
		"only lastActivityAt": reject("lastActivityAt", "TeamMetricsProjectRow"),
		"blockers and last activity, not projects not started": strings.Replace(reject("blockers", "TeamMetricsProjectRow"), `{"errors":[`,
			`{"errors":[`+strings.TrimSuffix(strings.TrimPrefix(reject("lastActivityAt", "TeamMetricsProjectRow"), `{"errors":[`), `]}`)+`,`, 1),
	} {
		r := metricsResponses1826(metricsFull)
		r["TeamMetricsFull"] = resp
		calls, out, err := runTeamTask(t, r, "team", "metrics")
		if err == nil || exitCodeFor(err) != exitcode.Usage {
			t.Errorf("%s: want exit 2 (the CLI and the server are out of sync), got %v\n%s", name, err, out)
		}
		if len(metricsCalls1826(calls)) != 0 {
			t.Errorf("%s: the older document must not be read: %v", name, *calls)
		}
	}
	// Only projectsNotStarted rejected (the others exist): the fallback is made, once.
	r := metricsResponses1826(metricsFull)
	r["TeamMetricsFull"] = reject("projectsNotStarted", "TeamMetrics")
	calls, out, err := runTeamTask(t, r, "team", "metrics")
	if err != nil || len(metricsCalls1826(calls)) != 1 || !strings.Contains(out, "not available from this server") {
		t.Errorf("projectsNotStarted alone falls back once: err=%v calls=%v\n%s", err, *calls, out)
	}
}
