package cmd

// cli#4743: `team alarms` read every task of the App, whatever its status, to keep the PENDING and STARTED ones — 87,221 tasks in
// 437 serial pages, 5 m 22 s, before its one alarm page (1 s) was read. These pins hold that it asks the server for the statuses it
// shows, and that a read that still cannot finish ends within its bound, says which stage did not, and exits nonzero.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

type alarmRun4743 struct {
	out, errOut string
	err         error
	statuses    [][]any // the `status` variable of every task-list request, nil when it carried none
	taskPages   int
	elapsed     time.Duration
}

// runAlarms4743 serves two task lists: `active` to a request that names statuses, `every` to one that does not (the whole App, as
// the old command asked). Each task page and each alarm page waits its delay first.
func runAlarms4743(t *testing.T, active, every *taskServer4013, alarmedTasks []string, taskDelay, alarmDelay time.Duration, args ...string) alarmRun4743 {
	t.Helper()
	if every == nil {
		every = active
	}
	writeTeamBinding(t)
	events := []string{}
	for _, id := range alarmedTasks {
		events = append(events, alarmEvent1829("e-"+id, id, "stall.no-progress", "2026-11-17T18:00:00Z", "", "", ""))
	}
	var mu sync.Mutex
	run := alarmRun4743{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		var resp string
		switch {
		case body.OperationName == "TeamAlarmRoster":
			resp = `{"data":{"teamRoster":{"appId":"capp100000000000000000000","workers":[` + strings.Join(alarmsRoster1829(), ",") + `]}}}`
		case body.OperationName == "AgentTeamEventsPage":
			time.Sleep(alarmDelay)
			resp = page1919(events, false, "")
		case strings.HasPrefix(body.OperationName, "AgentTaskList"):
			time.Sleep(taskDelay)
			st, named := body.Variables["status"].([]any)
			mu.Lock()
			run.taskPages++
			if named {
				run.statuses = append(run.statuses, st)
			} else {
				run.statuses = append(run.statuses, nil)
			}
			mu.Unlock()
			s := every
			if named && active != nil {
				s = active
			}
			resp = s.page(body.OperationName, body.Variables)
		default:
			resp = fmt.Sprintf(`{"errors":[{"message":"unstaged %s","extensions":{"code":"NOT_FOUND"}}]}`, body.OperationName)
		}
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "team", "alarms"}, args...))
	start := time.Now()
	run.err = root.Execute()
	run.elapsed = time.Since(start)
	run.out, run.errOut = out.String(), errOut.String()
	return run
}

func tasksNamed4743(prefix string, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return ids
}

func alarmTaskIDs4743(t *testing.T, out string) []string {
	t.Helper()
	ids := []string{}
	for _, a := range decodeAlarms1829(t, out).Alarms {
		ids = append(ids, a["task"].(map[string]any)["id"].(string))
	}
	slices.Sort(ids)
	return ids
}

// The default view shows PENDING and STARTED tasks: only those are asked for, so an App's finished tasks cost nothing, and a scoped
// call is no different.
func TestTeamAlarmsAsksTheServerForTheStatusesItShows4743(t *testing.T) {
	for name, args := range map[string][]string{
		"the whole App": {"--json"},
		"one team":      {"--json", "--team=worker:Marco"},
	} {
		t.Run(name, func(t *testing.T) {
			live := []string{"t1", "t2", "t3"}
			active := &taskServer4013{ids: live}
			every := &taskServer4013{ids: append(slices.Clone(live), tasksNamed4743("done", 600)...)}
			run := runAlarms4743(t, active, every, live, 0, 0, args...)
			if run.err != nil {
				t.Fatalf("a read that ends is not an error: %v", run.err)
			}
			if got := alarmTaskIDs4743(t, run.out); name == "the whole App" && strings.Join(got, ",") != "t1,t2,t3" {
				t.Fatalf("rows for %v, want t1,t2,t3", got)
			}
			for i, st := range run.statuses {
				got := []string{}
				for _, s := range st {
					got = append(got, fmt.Sprint(s))
				}
				slices.Sort(got)
				if strings.Join(got, ",") != "PENDING,STARTED" {
					t.Fatalf("task read %d asked for statuses %v; the view shows PENDING and STARTED only", i, st)
				}
			}
			if run.taskPages > 3 {
				t.Fatalf("%d task pages read for 3 live tasks: the App's finished tasks were read", run.taskPages)
			}
		})
	}
}

// A status the caller names is asked for as named.
func TestTeamAlarmsAsksForTheStatusesNamed4743(t *testing.T) {
	live := []string{"t1"}
	run := runAlarms4743(t, &taskServer4013{ids: live}, nil, live, 0, 0, "--json", "--status", "FINISHED,backlog")
	if run.err != nil {
		t.Fatal(run.err)
	}
	got := []string{}
	for _, s := range run.statuses[0] {
		got = append(got, fmt.Sprint(s))
	}
	slices.Sort(got)
	if strings.Join(got, ",") != "BACKLOG,FINISHED" {
		t.Fatalf("asked for %v, want BACKLOG and FINISHED", got)
	}
}

// A task read that cannot finish inside the bound ends at it: the alarms that were read are listed (an alarm whose task was not
// read by its id, which is what an owner needs to run `team alarm ack`), the output says which stage did not finish, and the exit is
// nonzero. The page count is the server's, not a clock the test depends on: 600 tasks at 40 ms a page would take 12 s.
func TestTeamAlarmsEndsAtItsBoundWhenTheTaskReadDoesNot4743(t *testing.T) {
	every := &taskServer4013{ids: tasksNamed4743("done", 600)}
	for name, args := range map[string][]string{"text": {"--status", "FINISHED", "--timeout", "400ms"}, "json": {"--status", "FINISHED", "--timeout", "400ms", "--json"}} {
		t.Run(name, func(t *testing.T) {
			*every = taskServer4013{ids: every.ids}
			run := runAlarms4743(t, nil, every, []string{"done599"}, 40*time.Millisecond, 0, args...)
			if run.elapsed > 6*time.Second {
				t.Fatalf("took %v with a 400ms bound", run.elapsed)
			}
			if exitCodeFor(run.err) != exitcode.Unavailable {
				t.Fatalf("exit = %d (%v), want %d: an incomplete read is not a success", exitCodeFor(run.err), run.err, exitcode.Unavailable)
			}
			if name == "text" {
				if !strings.Contains(run.out, "incomplete: the task read did not finish") || !strings.Contains(run.out, "done599") || !strings.Contains(run.out, "e-done599") {
					t.Fatalf("the output must say which stage did not finish and still list the alarm by its ids:\n%s", run.out)
				}
				return
			}
			d := decodeAlarms1829(t, run.out)
			if d.Incomplete == nil || d.Incomplete["stage"] != "tasks" || d.Incomplete["reason"] != "deadline" {
				t.Fatalf("--json says nothing of the stop: %s", run.out)
			}
			if got := alarmTaskIDs4743(t, run.out); strings.Join(got, ",") != "done599" {
				t.Fatalf("rows for %v, want the one alarm read", got)
			}
		})
	}
}

// The alarm read has the same bound.
func TestTeamAlarmsEndsAtItsBoundWhenTheAlarmReadDoesNot4743(t *testing.T) {
	live := []string{"t1"}
	run := runAlarms4743(t, &taskServer4013{ids: live}, nil, live, 0, 2*time.Second, "--timeout", "300ms")
	if run.elapsed > 1500*time.Millisecond {
		t.Fatalf("took %v with a 300ms bound", run.elapsed)
	}
	if exitCodeFor(run.err) != exitcode.Unavailable || !strings.Contains(run.out, "incomplete: the alarm read did not finish") {
		t.Fatalf("exit %d (%v); want %d and a line naming the alarm read:\n%s", exitCodeFor(run.err), run.err, exitcode.Unavailable, run.out)
	}
}

// A read that ends inside the bound is exactly what it was: rows, exit 0, no incomplete line.
func TestTeamAlarmsCompleteRunIsUnchanged4743(t *testing.T) {
	live := []string{"t1", "t2"}
	run := runAlarms4743(t, &taskServer4013{ids: live}, nil, live, 0, 0, "--json")
	if run.err != nil || strings.Contains(run.out, "incomplete") {
		t.Fatalf("err=%v out=%s", run.err, run.out)
	}
	if d := decodeAlarms1829(t, run.out); d.Incomplete != nil || len(d.Alarms) != 2 {
		t.Fatalf("%s", run.out)
	}
}
