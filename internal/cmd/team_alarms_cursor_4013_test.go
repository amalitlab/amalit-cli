package cmd

// cli#4013 (follow-up to #3986/#4008, cor:api:120:05): `team alarms` reads the
// App's tasks through readAllTasks. Two behaviours no test held: the command
// follows the server's cursor, and against a server without one it asks for a
// cursor once, not once per page.

import (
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
)

// taskServer4013 is a task list that can be read by cursor or by offset, two
// rows a page, and that changes after its first page is served. The cursors are
// arbitrary strings it looks up, so nothing can pass by reading inside one.
type taskServer4013 struct {
	noCursor bool     // a server from before hadron-server#2753
	ids      []string // the list, newest first
	// afterFirst, if set, is the list from the second served page on.
	afterFirst []string

	mu      sync.Mutex
	served  int
	cursors map[string]string // cursor -> the last id of the page that gave it
	order   []string          // the list as first read, for a row that has left it
	reads   []attnCall        // every task-list request, rejected ones included
}

func (s *taskServer4013) page(op string, vars map[string]any) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, attnCall{RawOp: op, Vars: vars})
	cursorRead := op == "AgentTaskListCursor"
	if cursorRead && s.noCursor {
		return cursorOld3986
	}
	if s.order == nil {
		s.order = s.ids
	}
	list := s.ids
	if s.served > 0 && s.afterFirst != nil {
		list = s.afterFirst
	}
	s.served++

	start := 0
	if after, ok := vars["after"].(string); ok {
		last, known := s.cursors[after]
		if !known {
			return `{"errors":[{"message":"that cursor is not valid for this list","extensions":{"code":"BAD_USER_INPUT"}}]}`
		}
		// Resume at the first row still listed that followed the cursor's row.
		start = len(list)
		for _, id := range s.order[slices.Index(s.order, last)+1:] {
			if i := slices.Index(list, id); i >= 0 {
				start = i
				break
			}
		}
	} else if offset, ok := vars["offset"].(float64); ok {
		start = min(int(offset), len(list))
	}
	end := min(start+2, len(list))

	rows := []string{}
	for _, id := range list[start:end] {
		rows = append(rows, task1044{id: id, owner: worker1044("Marco"), assignee: worker1044("Jonas")}.json())
	}
	hasMore := end < len(list)
	if !cursorRead {
		return taskPage2734(strings.Join(rows, ","), len(list), hasMore)
	}
	next := ""
	if hasMore {
		next = "zq~" + strconv.Itoa(s.served*7919) + "!opaque"
		if s.cursors == nil {
			s.cursors = map[string]string{}
		}
		s.cursors[next] = list[end-1]
	}
	return cursorPage3986(strings.Join(rows, ","), len(list), hasMore, next)
}

// alarmedTasks4013 runs `team alarms` against s, with one alarm in effect on
// each of alarmed, and returns the task ids of the rows shown, sorted.
func alarmedTasks4013(t *testing.T, s *taskServer4013, alarmed []string) []string {
	t.Helper()
	writeTeamBinding(t)
	events := []string{}
	for _, id := range alarmed {
		events = append(events, alarmEvent1829("e-"+id, id, "stall.no-progress", "2026-11-17T18:00:00Z", "", "", ""))
	}
	responses := map[string]string{
		"TeamAlarmRoster":     `{"data":{"teamRoster":{"appId":"capp100000000000000000000","workers":[` + strings.Join(alarmsRoster1829(), ",") + `]}}}`,
		"AgentTeamEventsPage": page1919(events, false, ""),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		resp, ok := responses[body.OperationName]
		switch {
		case strings.HasPrefix(body.OperationName, "AgentTaskList"):
			resp = s.page(body.OperationName, body.Variables)
		case !ok:
			resp = fmt.Sprintf(`{"errors":[{"message":"unstaged %s","extensions":{"code":"NOT_FOUND"}}]}`, body.OperationName)
		}
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "alarms", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, a := range decodeAlarms1829(t, out.String()).Alarms {
		ids = append(ids, a["task"].(map[string]any)["id"].(string))
	}
	slices.Sort(ids)
	return ids
}

// A task that changes between two pages is neither missed nor shown twice.
func TestTeamAlarmsWalksTheTaskCursor4013(t *testing.T) {
	for name, afterFirst := range map[string][]string{
		// A row already read leaves the list: an offset walk would skip t3.
		"a read task leaves": {"t2", "t3", "t4", "t5"},
		// A row arrives ahead of the walk's position: an offset walk would read t2 again.
		"a task arrives first": {"t0", "t1", "t2", "t3", "t4", "t5"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &taskServer4013{ids: []string{"t1", "t2", "t3", "t4", "t5"}, afterFirst: afterFirst}
			got := alarmedTasks4013(t, s, s.ids)
			if want := "t1,t2,t3,t4,t5"; strings.Join(got, ",") != want {
				t.Fatalf("alarm rows for %v, want %s", got, want)
			}
			if len(s.reads) < 2 {
				t.Fatalf("the walk must take more than one page: %+v", s.reads)
			}
			for i, c := range s.reads {
				_, after := c.Vars["after"]
				_, offset := c.Vars["offset"]
				if c.RawOp != "AgentTaskListCursor" || after != (i > 0) || (after && offset) {
					t.Fatalf("read %d: %s %v — every read is a cursor read, later ones carry after and no offset", i, c.RawOp, c.Vars)
				}
			}
		})
	}
}

// An older server rejects the cursor read once; the rest of the walk goes
// straight to the offset document.
func TestTeamAlarmsAsksAnOlderServerForACursorOnce4013(t *testing.T) {
	s := &taskServer4013{noCursor: true, ids: []string{"t1", "t2", "t3", "t4", "t5"}}
	got := alarmedTasks4013(t, s, s.ids)
	if want := "t1,t2,t3,t4,t5"; strings.Join(got, ",") != want {
		t.Fatalf("alarm rows for %v, want %s", got, want)
	}
	seen := []string{}
	for _, c := range s.reads {
		seen = append(seen, fmt.Sprintf("%s@%v", c.RawOp, c.Vars["offset"]))
	}
	want := []string{"AgentTaskListCursor@0", "AgentTaskList@0", "AgentTaskList@2", "AgentTaskList@4"}
	if !slices.Equal(seen, want) {
		t.Fatalf("requests %v, want %v", seen, want)
	}
}
