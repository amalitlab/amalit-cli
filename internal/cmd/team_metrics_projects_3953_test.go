package cmd

// hadron-cli#3953: `team metrics` shows blockers, last activity and projects not
// started, as server#6313 returns them; a server without the fields still gets
// the other reports.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

const metrics3953 = `{
 "appId":"capp100000000000000000000","asOf":"2026-11-22T08:00:00Z",
 "window":{"since":"2026-11-15T08:00:00Z","until":"2026-11-22T08:00:00Z"},
 "startedOwned":null,
 "projects":{"truncated":false,"items":[
  {"project":{"handle":"AT12","noProject":false,"taskId":"p12","title":"Epic A"},"children":[],
   "lastActivityAt":"2026-11-21T10:00:00Z",
   "blockers":{"total":7,"truncated":true,"entries":[
    {"blocked":{"id":"t1","handle":"AT12.1","name":"Ship it","assignee":{"id":"w1","kind":"WORKER","name":"Eden","urn":null}},
     "blocker":{"id":"t2","handle":"AT12.2","name":null,"assignee":null}}]}},
  {"project":{"handle":"AT13","noProject":false,"taskId":"p13","title":"Epic B"},"children":[],
   "lastActivityAt":null,"blockers":{"total":0,"truncated":false,"entries":[]}}]},
 "projectsNotStarted":{"total":3,"truncated":true,"items":[
  {"project":{"handle":"AT14","noProject":false,"taskId":"p14","title":"Later"},"createdAt":"2020-01-01T00:00:00Z","ageSeconds":93784}]},
 "workers":{"active":{"total":0,"ids":[],"named":[],"truncated":false},"idle":{"total":0,"ids":[],"named":[],"truncated":false},
  "overdue":{"total":0,"ids":[],"named":[],"truncated":false},"inop":{"total":0,"ids":[],"named":[],"truncated":false}},
 "flow":null}`

func run3953(t *testing.T, full string, argv ...string) (*[]attnCall, string, error) {
	t.Helper()
	r := metricsResponses1826(metricsRosterOnly)
	r["TeamMetricsFull"] = `{"data":{"teamMetrics":` + full + `}}`
	return runTeamTask(t, r, append([]string{"team", "metrics"}, argv...)...)
}

func TestTeamMetricsShowsBlockersActivityAndNotStarted3953(t *testing.T) {
	calls, out, err := run3953(t, metrics3953)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range *calls {
		if c.Op == "TeamMetrics" {
			t.Errorf("a server with the fields is read once, with them: %v", *calls)
		}
	}
	for _, want := range []string{
		"last activity: 2026-11-21T10:00:00Z",
		"blockers: 7 (first 1 of 7 shown)",
		"AT12.1 Ship it (Eden) blocked by AT12.2 (unassigned)",
		"last activity: no activity",
		"blockers: none",
		"Projects not started: 3 (first 1 of 3 shown)",
		// The server's ageSeconds, never recomputed from createdAt (2020).
		"AT14 Later: created 2020-01-01T00:00:00Z, age 1d 2h",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not available") {
		t.Errorf("available fields reported as missing:\n%s", out)
	}
}

func TestTeamMetricsJSONCarriesTheThreeFieldsAsReturned3953(t *testing.T) {
	_, out, err := run3953(t, metrics3953, "--json")
	if err != nil {
		t.Fatal(err)
	}
	sameJSON1826(t, out, metrics3953)
}

// null on projects and projectsNotStarted is "not visible"; empty is none. A
// null lastActivityAt is never "not visible".
func TestTeamMetricsNullAndEmptyProjectReports3953(t *testing.T) {
	hidden := strings.Replace(metricsRosterOnly, `"flow":null}`, `"flow":null,"projectsNotStarted":null}`, 1)
	_, out, err := run3953(t, hidden)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Started projects: not visible to you", "Projects not started: not visible to you"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	_, js, err := run3953(t, hidden, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		t.Fatal(err)
	}
	if got, has := v["projectsNotStarted"]; !has || got != nil {
		t.Errorf("a hidden report is null in --json, not left out: %v %v", got, has)
	}

	empty := strings.Replace(metricsEmpty, `"flow":`, `"projectsNotStarted":{"total":0,"truncated":false,"items":[]},"flow":`, 1)
	_, out, err = run3953(t, empty)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Projects not started: none") || strings.Contains(out, "not visible") {
		t.Errorf("empty must read as none:\n%s", out)
	}
}

// A server without the fields: the other reports print, the text says so, and
// --json leaves the keys out (a null would read as "not visible").
func TestTeamMetricsOlderServerWithoutProjectFields3953(t *testing.T) {
	r := metricsResponses1826(metricsFull)
	calls, out, err := runTeamTask(t, r, "team", "metrics")
	if err != nil {
		t.Fatal(err)
	}
	if len(metricsCalls1826(calls)) != 1 {
		t.Errorf("must fall back once: %v", *calls)
	}
	for _, want := range []string{"Started projects:", "Workers:", "Blockers, last activity and projects not started: not available from this server"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"blockers:", "last activity:", "Projects not started:"} {
		if strings.Contains(out, banned) {
			t.Errorf("an older server has no %q to show:\n%s", banned, out)
		}
	}
	_, js, err := runTeamTask(t, r, "team", "metrics", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"blockers", "lastActivityAt", "projectsNotStarted"} {
		if strings.Contains(js, `"`+key+`"`) {
			t.Errorf("--json must leave %s out:\n%s", key, js)
		}
	}
}

// Only a validation rejection of the new fields falls back.
func TestTeamMetricsOtherErrorsDoNotFallBack3953(t *testing.T) {
	for name, resp := range map[string]string{
		"server fault":        gqlErrorJSON("INTERNAL_SERVER_ERROR"),
		"not found":           gqlErrorJSON("APP_NOT_FOUND"),
		"another field":       missingFieldJSON("somethingElse"),
		"another type":        `{"errors":[{"message":"Cannot query field \"projectsNotStarted\" on type \"TeamMetrics\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Unknown type \"SomethingElse\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"new and other field": `{"errors":[{"message":"Cannot query field \"blockers\" on type \"TeamMetricsProjectRow\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"somethingElse\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
	} {
		r := metricsResponses1826(metricsFull)
		r["TeamMetricsFull"] = resp
		calls, _, err := runTeamTask(t, r, "team", "metrics")
		if err == nil {
			t.Errorf("%s: want an error", name)
		}
		if len(metricsCalls1826(calls)) != 0 {
			t.Errorf("%s: must not read the older document: %v", name, *calls)
		}
	}
	// A server from before teamMetrics is told so from the first request.
	r := metricsResponses1826(metricsFull)
	r["TeamMetricsFull"] = missingFieldJSON("teamMetrics")
	_, _, err := runTeamTask(t, r, "team", "metrics")
	if err == nil || !strings.Contains(err.Error(), "does not serve teamMetrics") || exitCodeFor(err) != exitcode.Usage {
		t.Errorf("want the plain older-server sentence: %v", err)
	}
}

func TestTeamMetricsHelpNamesWhatLastActivityLeavesOut3953(t *testing.T) {
	help := strings.Join(strings.Fields(cmdHelpOut(t, "team", "metrics")), " ")
	for _, want := range []string{"blockers", "last activity", "edits, warnings, alarms and the project task's own events", "Projects not started", "not available"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
