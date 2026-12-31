package cmd

// cli#4743: `team alarms` read every task of the App, whatever its status, to keep the PENDING and STARTED ones — 87,221 tasks in
// 437 serial pages, 5 m 22 s, before its one alarm page (1 s) was read. These pins hold that it asks the server for the statuses it
// shows, and that a read that still cannot finish ends within its bound, says which stage did not, and exits nonzero.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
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
	alarmPages  int
	requests    int
	elapsed     time.Duration
}

// alarmCfg4743 is one `team alarms` run against a fake server.
type alarmCfg4743 struct {
	// tasks answers a task-list request: by default a server holding `active` to a request that names statuses and `every` to
	// one that does not; or, when set, the paged list of fixed rows.
	active, every *taskServer4013
	paged         *pagedTasks4743
	alarmed       []string // the task each alarm in effect is on
	taskDelay     time.Duration
	alarmDelay    time.Duration
	rosterDelay   time.Duration
	extraDelay    map[string]time.Duration // a wait before answering one of the other operations
	stallAfter    int                      // task-list requests after this many are held for 3 s (0: none)
	extra         map[string]string        // other operations
	ctx           context.Context
}

// pagedTasks4743 serves fixed rows one to a page by cursor, so a read can be cut after some of them.
type pagedTasks4743 struct{ rows []task1044 }

func (p *pagedTasks4743) page(vars map[string]any) string {
	start := 0
	if after, ok := vars["after"].(string); ok {
		start, _ = strconv.Atoi(strings.TrimPrefix(after, "c"))
	}
	end := min(start+1, len(p.rows))
	rows := []string{}
	for _, r := range p.rows[start:end] {
		rows = append(rows, r.json())
	}
	next := ""
	if end < len(p.rows) {
		next = "c" + strconv.Itoa(end)
	}
	return cursorPage3986(strings.Join(rows, ","), len(p.rows), end < len(p.rows), next)
}

func runAlarms4743(t *testing.T, cfg alarmCfg4743, args ...string) alarmRun4743 {
	t.Helper()
	if cfg.every == nil {
		cfg.every = cfg.active
	}
	writeTeamBinding(t)
	events := []string{}
	for _, id := range cfg.alarmed {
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
		mu.Lock()
		run.requests++
		mu.Unlock()
		var resp string
		switch {
		case body.OperationName == "TeamAlarmRoster":
			time.Sleep(cfg.rosterDelay)
			resp = `{"data":{"teamRoster":{"appId":"capp100000000000000000000","workers":[` + strings.Join(alarmsRoster1829(), ",") + `]}}}`
		case body.OperationName == "AgentTeamEventsPage":
			mu.Lock()
			run.alarmPages++
			mu.Unlock()
			time.Sleep(cfg.alarmDelay)
			resp = page1919(events, false, "")
		case strings.HasPrefix(body.OperationName, "AgentTaskList"):
			time.Sleep(cfg.taskDelay)
			mu.Lock()
			held := cfg.stallAfter > 0 && run.taskPages >= cfg.stallAfter
			mu.Unlock()
			if held {
				time.Sleep(3 * time.Second)
			}
			st, named := body.Variables["status"].([]any)
			mu.Lock()
			run.taskPages++
			if named {
				run.statuses = append(run.statuses, st)
			} else {
				run.statuses = append(run.statuses, nil)
			}
			mu.Unlock()
			switch {
			case cfg.paged != nil:
				resp = cfg.paged.page(body.Variables)
			case named && cfg.active != nil:
				resp = cfg.active.page(body.OperationName, body.Variables)
			default:
				resp = cfg.every.page(body.OperationName, body.Variables)
			}
		default:
			time.Sleep(cfg.extraDelay[body.OperationName])
			var ok bool
			if resp, ok = cfg.extra[body.OperationName]; !ok {
				resp = fmt.Sprintf(`{"errors":[{"message":"unstaged %s","extensions":{"code":"NOT_FOUND"}}]}`, body.OperationName)
			}
		}
		_, _ = io.WriteString(w, resp)
	}))
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "team", "alarms"}, args...))
	ctx := cfg.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	start := time.Now()
	err := root.ExecuteContext(ctx)
	elapsed := time.Since(start)
	// Handlers can still be answering a request the command gave up on: wait for them before reading what they recorded.
	srv.Close()
	mu.Lock()
	defer mu.Unlock()
	run.err, run.elapsed = err, elapsed
	run.out, run.errOut = out.String(), errOut.String()
	return run
}

func doneTasks4743() []string {
	ids := make([]string, 600)
	for i := range ids {
		ids[i] = fmt.Sprintf("done%d", i)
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

func statusNames4743(st []any) string {
	got := []string{}
	for _, s := range st {
		got = append(got, fmt.Sprint(s))
	}
	slices.Sort(got)
	return strings.Join(got, ",")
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
			cfg := alarmCfg4743{active: &taskServer4013{ids: live}, every: &taskServer4013{ids: append(slices.Clone(live), doneTasks4743()...)}, alarmed: live}
			run := runAlarms4743(t, cfg, args...)
			if run.err != nil {
				t.Fatalf("a read that ends is not an error: %v", run.err)
			}
			if got := alarmTaskIDs4743(t, run.out); strings.Join(got, ",") != "t1,t2,t3" {
				t.Fatalf("rows for %v, want t1,t2,t3", got)
			}
			if len(run.statuses) == 0 {
				t.Fatal("no task read was recorded")
			}
			for i, st := range run.statuses {
				if statusNames4743(st) != "PENDING,STARTED" {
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
	run := runAlarms4743(t, alarmCfg4743{active: &taskServer4013{ids: live}, alarmed: live}, "--json", "--status", "FINISHED,backlog")
	if run.err != nil {
		t.Fatal(run.err)
	}
	if len(run.statuses) == 0 || statusNames4743(run.statuses[0]) != "BACKLOG,FINISHED" {
		t.Fatalf("asked for %v, want BACKLOG and FINISHED", run.statuses)
	}
}

// A team's tasks include every descendant of a selected task. With only PENDING and STARTED read, a live child of a finished team
// parent has no parent to descend from: the ancestors are read, as `team task list --team` reads them, and the child's alarm shows.
func TestTeamAlarmsTeamViewReadsAncestorsOfWhatItShows4743(t *testing.T) {
	// c1 is owned and assigned to someone outside Marco's team, under p1 (finished) which Marco owns.
	child := task1044{id: "c1", status: "STARTED", owner: worker1044("Eden"), assignee: worker1044("Eden"), parent: "p1"}
	parent := task1044{id: "p1", status: "FINISHED", owner: worker1044("Marco"), assignee: worker1044("Marco")}
	cfg := alarmCfg4743{
		paged:   &pagedTasks4743{rows: []task1044{child}},
		alarmed: []string{"c1"},
		extra:   map[string]string{"AgentTaskByRefBatch": `{"data":{"t0":` + parent.json() + `}}`},
	}
	run := runAlarms4743(t, cfg, "--json", "--team=worker:Marco")
	if run.err != nil {
		t.Fatal(run.err)
	}
	if got := alarmTaskIDs4743(t, run.out); strings.Join(got, ",") != "c1" {
		t.Fatalf("rows for %v, want c1 (a descendant of Marco's finished p1): %s", got, run.out)
	}
}

// A task read that cannot finish inside the bound ends at it: the alarms that were read are listed (an alarm whose task was not
// read by its id, which is what an owner needs to run `team alarm ack`), the output says which stage did not finish, and the exit is
// nonzero.
func TestTeamAlarmsEndsAtItsBoundWhenTheTaskReadDoesNot4743(t *testing.T) {
	// 600 tasks, two a page, 40 ms a page: 300 pages, about 12 s unbounded, so the bound is what ends it.
	every := &taskServer4013{ids: doneTasks4743()}
	for name, args := range map[string][]string{"text": {"--status", "FINISHED", "--timeout", "400ms"}, "json": {"--status", "FINISHED", "--timeout", "400ms", "--json"}} {
		t.Run(name, func(t *testing.T) {
			run := runAlarms4743(t, alarmCfg4743{every: &taskServer4013{ids: every.ids}, alarmed: []string{"done599"}, taskDelay: 40 * time.Millisecond}, args...)
			if run.elapsed > 4*time.Second {
				t.Fatalf("took %v with a 400ms bound", run.elapsed)
			}
			if exitCodeFor(run.err) != exitcode.Unavailable {
				t.Fatalf("exit = %d (%v), want %d: an incomplete read is not a success", exitCodeFor(run.err), run.err, exitcode.Unavailable)
			}
			if name == "text" {
				if !strings.Contains(run.out, "incomplete: the task read did not finish within 300ms") {
					t.Fatalf("the output must name the task read and the bound it had:\n%s", run.out)
				}
				row := ""
				for _, l := range strings.Split(run.out, "\n") {
					if strings.HasPrefix(l, "e-done599") {
						row = l
					}
				}
				if !slices.Contains(strings.Fields(row), "done599") {
					t.Fatalf("the alarm must be listed with its task id in the TASK column: %q\n%s", row, run.out)
				}
				return
			}
			d := decodeAlarms1829(t, run.out)
			if d.Incomplete == nil || d.Incomplete["stage"] != "tasks" || d.Incomplete["reason"] != "deadline" || fmt.Sprint(d.Incomplete["stages"]) != "[tasks]" {
				t.Fatalf("--json says nothing of the stop: %s", run.out)
			}
			if n, ok := d.Incomplete["tasksRead"].(float64); !ok || n < 2 || n >= 600 {
				t.Fatalf("tasksRead = %v, want some of the 600", d.Incomplete["tasksRead"])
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
	run := runAlarms4743(t, alarmCfg4743{active: &taskServer4013{ids: live}, alarmed: live, alarmDelay: 2 * time.Second}, "--timeout", "300ms")
	if run.elapsed > 1500*time.Millisecond {
		t.Fatalf("took %v with a 300ms bound", run.elapsed)
	}
	if exitCodeFor(run.err) != exitcode.Unavailable || !strings.Contains(run.out, "incomplete: the alarm read did not finish within 300ms") {
		t.Fatalf("exit %d (%v); want %d and a line naming the alarm read:\n%s", exitCodeFor(run.err), run.err, exitcode.Unavailable, run.out)
	}
	if !strings.Contains(run.err.Error(), "--type or --since") {
		t.Fatalf("the advice for an alarm read names what narrows it: %v", run.err)
	}
}

// Both stages cut: both are named, in order, and the walk's own fields are not lost to the task stage's.
func TestTeamAlarmsNamesBothStagesWhenBothAreCut4743(t *testing.T) {
	every := &taskServer4013{ids: doneTasks4743()}
	run := runAlarms4743(t, alarmCfg4743{every: every, alarmed: []string{"done599"}, taskDelay: 40 * time.Millisecond, alarmDelay: 2 * time.Second},
		"--status", "FINISHED", "--timeout", "400ms", "--json")
	if exitCodeFor(run.err) != exitcode.Unavailable {
		t.Fatalf("exit = %d (%v)", exitCodeFor(run.err), run.err)
	}
	d := decodeAlarms1829(t, run.out)
	if d.Incomplete == nil || fmt.Sprint(d.Incomplete["stages"]) != "[tasks alarms]" || d.Incomplete["stage"] != "tasks" {
		t.Fatalf("both stages are named, the task read first: %s", run.out)
	}
	if _, ok := d.Incomplete["lastEventId"]; !ok || d.Incomplete["reason"] != "deadline" {
		t.Fatalf("the walk's own fields stay in the marker: %s", run.out)
	}
	if !strings.Contains(run.err.Error(), "the task read did not finish") || !strings.Contains(run.err.Error(), "the alarm read did not finish") ||
		!strings.Contains(run.err.Error(), "with --status,") || !strings.Contains(run.err.Error(), "raise --timeout") {
		t.Fatalf("the error names both stages and what narrows each: %v", run.err)
	}
}

// With the task read cut, a task that WAS read but is outside the view by scope keeps its alarm (by its ids: the team could not be
// worked out from the part that was read); one whose status was not asked for is left out, which is known.
func TestTeamAlarmsKeepsAReadTaskTheCutReadCouldNotJudge4743(t *testing.T) {
	rows := []task1044{
		{id: "eden1", status: "STARTED", owner: worker1044("Eden"), assignee: worker1044("Eden")},
		{id: "fin1", status: "FINISHED", owner: worker1044("Marco"), assignee: worker1044("Marco")},
	}
	for i := 0; i < 40; i++ {
		rows = append(rows, task1044{id: fmt.Sprintf("later%d", i), status: "STARTED", owner: worker1044("Marco"), assignee: worker1044("Marco")})
	}
	run := runAlarms4743(t, alarmCfg4743{paged: &pagedTasks4743{rows: rows}, alarmed: []string{"eden1", "fin1"}, stallAfter: 2},
		"--json", "--team=worker:Marco", "--timeout", "600ms")
	if exitCodeFor(run.err) != exitcode.Unavailable {
		t.Fatalf("exit = %d (%v): the read was cut", exitCodeFor(run.err), run.err)
	}
	if got := alarmTaskIDs4743(t, run.out); strings.Join(got, ",") != "eden1" {
		t.Fatalf("rows for %v, want eden1 only (read, wanted status, scope not judged) and not fin1 (read, status not asked for): %s", got, run.out)
	}
}

// A read that ends inside the bound is exactly what it was: rows, exit 0, no incomplete line. A bound of 0 is none.
func TestTeamAlarmsCompleteRunIsUnchanged4743(t *testing.T) {
	live := []string{"t1", "t2"}
	for name, args := range map[string][]string{"default": {"--json"}, "no bound": {"--json", "--timeout", "0"}} {
		t.Run(name, func(t *testing.T) {
			run := runAlarms4743(t, alarmCfg4743{active: &taskServer4013{ids: live}, alarmed: live, taskDelay: 5 * time.Millisecond}, args...)
			if run.err != nil || strings.Contains(run.out, "incomplete") {
				t.Fatalf("err=%v out=%s", run.err, run.out)
			}
			if d := decodeAlarms1829(t, run.out); d.Incomplete != nil || len(d.Alarms) != 2 {
				t.Fatalf("%s", run.out)
			}
		})
	}
}

// A negative bound is a mistake, not "none": a usage error, before any request.
func TestTeamAlarmsRefusesANegativeTimeout4743(t *testing.T) {
	run := runAlarms4743(t, alarmCfg4743{active: &taskServer4013{ids: []string{"t1"}}}, "--timeout", "-5s")
	if exitCodeFor(run.err) != exitcode.Usage || run.requests != 0 {
		t.Fatalf("exit %d (%v) after %d requests; want %d and none", exitCodeFor(run.err), run.err, run.requests, exitcode.Usage)
	}
}

// The caller's own cancel is not the bound: it is not turned into an "incomplete" result.
func TestTeamAlarmsCallerCancelIsNotAnIncompleteResult4743(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	every := &taskServer4013{ids: doneTasks4743()}
	run := runAlarms4743(t, alarmCfg4743{every: every, alarmed: []string{"done599"}, taskDelay: 40 * time.Millisecond, ctx: ctx}, "--status", "FINISHED")
	if run.err == nil || strings.Contains(run.out, "incomplete:") || strings.Contains(run.err.Error(), "did not finish within") {
		t.Fatalf("a cancel must end as the error it is, not as a bound: err=%v out=%s", run.err, run.out)
	}
}

// The clock starts before the roster read, which is inside the bound: a slow roster does not run past --timeout.
func TestTeamAlarmsRosterReadIsInsideTheBound4743(t *testing.T) {
	run := runAlarms4743(t, alarmCfg4743{active: &taskServer4013{ids: []string{"t1"}}, alarmed: []string{"t1"}, rosterDelay: 2 * time.Second}, "--timeout", "300ms")
	if exitCodeFor(run.err) != exitcode.Unavailable || run.elapsed > 1500*time.Millisecond || !strings.Contains(run.err.Error(), "the roster read did not finish within 300ms") {
		t.Fatalf("err=%v (exit %d) after %v with a 300ms bound and a 2s roster", run.err, exitCodeFor(run.err), run.elapsed)
	}
}

// The ancestor read of a team view hits the bound after the main read finished: the tasks already read are not lost with it, and
// the alarms stay listed (by their ids, the team could not be worked out).
func TestTeamAlarmsKeepsTheTasksReadWhenTheAncestorReadIsCut4743(t *testing.T) {
	child := task1044{id: "c1", status: "STARTED", owner: worker1044("Marco"), assignee: worker1044("Marco"), parent: "p1"}
	cfg := alarmCfg4743{paged: &pagedTasks4743{rows: []task1044{child}}, alarmed: []string{"c1"}, extraDelay: map[string]time.Duration{"AgentTaskByRefBatch": 3 * time.Second},
		extra: map[string]string{"AgentTaskByRefBatch": `{"data":{"t0":null}}`}}
	run := runAlarms4743(t, cfg, "--json", "--team=worker:Marco", "--timeout", "800ms")
	if exitCodeFor(run.err) != exitcode.Unavailable {
		t.Fatalf("exit = %d (%v)", exitCodeFor(run.err), run.err)
	}
	d := decodeAlarms1829(t, run.out)
	if d.Incomplete == nil || d.Incomplete["stage"] != "tasks" {
		t.Fatalf("the cut ancestor read is the task stage: %s", run.out)
	}
	if n, ok := d.Incomplete["tasksRead"].(float64); !ok || n != 1 {
		t.Fatalf("tasksRead = %v, want the 1 task already read: %s", d.Incomplete["tasksRead"], run.out)
	}
	if got := alarmTaskIDs4743(t, run.out); strings.Join(got, ",") != "c1" {
		t.Fatalf("rows for %v, want c1", got)
	}
}
