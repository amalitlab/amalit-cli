package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3986 (hadron-server#2753, cor:api:120:05): `team task list` follows the server's
// cursor. --after continues a list, the page prints nextCursor, a cursor is never sent with
// an offset, a refused cursor is an error, and a server without the field keeps the offset
// documents.

const (
	cursorOld3986 = `{"errors":[{"message":"Unknown argument \"after\" on field \"Query.agentTasksPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"nextCursor\" on type \"AgentTaskPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	// cursorOldFieldOnly3986 is a server that took the argument but not the field.
	cursorOldFieldOnly3986 = `{"errors":[{"message":"Cannot query field \"nextCursor\" on type \"AgentTaskPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
)

// oldServerCursorAnswer3986 is the shared fakes' answer to a cursor read no test
// staged: what a server without the cursor says, so the CLI takes its offset
// fallback and every test that stages only the offset document keeps meaning
// "the server's answer to the list read". A test of the cursor path stages the
// Cursor operation itself.
func oldServerCursorAnswer3986(op string, staged func(string) bool) (string, bool) {
	if !strings.HasPrefix(op, "AgentTaskList") || !strings.HasSuffix(op, "Cursor") || (staged != nil && staged(op)) {
		return "", false
	}
	return cursorOld3986, true
}

// cursorPage3986 is one cursor-document answer; next "" is a null cursor.
func cursorPage3986(items string, total int, hasMore bool, next string) string {
	n := "null"
	if next != "" {
		n = `"` + next + `"`
	}
	return fmt.Sprintf(`{"data":{"agentTasksPage":{"items":[%s],"total":%d,"hasMore":%t,"nextCursor":%s}}}`, items, total, hasMore, n)
}

func listCalls3986(t *testing.T, calls *[]attnCall, rawOp string) attnCall {
	t.Helper()
	var found []attnCall
	for _, c := range *calls {
		if c.RawOp == rawOp {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one %s call, got %d: %+v", rawOp, len(found), *calls)
	}
	return found[0]
}

func noCall3986(t *testing.T, calls *[]attnCall, rawOps ...string) {
	t.Helper()
	for _, c := range *calls {
		for _, op := range rawOps {
			if c.RawOp == op {
				t.Fatalf("%s must not be sent: %+v", op, *calls)
			}
		}
	}
}

// Acceptance: --after sends the cursor, and sends no offset at all (offset 0 included).
func TestTaskListAfterSendsTheCursorAndNoOffset3986(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListCursor"] = cursorPage3986(taskFieldsJSON, 5, false, "")
	calls, _, err := runTeamTask(t, r, "team", "task", "list", "--after", "CUR1")
	if err != nil {
		t.Fatal(err)
	}
	c := listCalls3986(t, calls, "AgentTaskListCursor")
	if c.Vars["after"] != "CUR1" {
		t.Fatalf("the cursor is sent as given: %v", c.Vars)
	}
	if _, has := c.Vars["offset"]; has {
		t.Fatalf("a cursor is never sent with an offset: %v", c.Vars)
	}
	if !strings.Contains(c.Query, "nextCursor") || !strings.Contains(c.Query, "after: $after") {
		t.Fatalf("the cursor document selects nextCursor and passes after: %s", c.Query)
	}
}

// Acceptance 3: a list with no --after sends no cursor, and keeps its offset.
func TestTaskListWithoutAfterSendsNoCursor3986(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListCursor"] = cursorPage3986(taskFieldsJSON, 5, true, "CUR2")
	calls, _, err := runTeamTask(t, r, "team", "task", "list", "--offset", "3")
	if err != nil {
		t.Fatal(err)
	}
	c := listCalls3986(t, calls, "AgentTaskListCursor")
	if _, has := c.Vars["after"]; has {
		t.Fatalf("no --after, no cursor on the wire: %v", c.Vars)
	}
	if c.Vars["offset"] != float64(3) {
		t.Fatalf("--offset stays: %v", c.Vars)
	}
}

// The page prints the server's cursor: stderr names it, --json carries it (null at the end).
func TestTaskListPrintsNextCursor3986(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListCursor"] = cursorPage3986(taskFieldsJSON, 5, true, "CUR2")
	res := runTeamTaskFactory(t, r, "team", "task", "list")
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	errOut := res.Factory.IOStreams.ErrOut.(*strings.Builder).String()
	if !strings.Contains(errOut, "continue with --after CUR2") || strings.Contains(errOut, "--offset") {
		t.Fatalf("the continuation is the cursor, not an offset: %q", errOut)
	}
	if strings.Contains(res.Out.String(), "CUR2") {
		t.Fatalf("stdout stays the table: %q", res.Out.String())
	}

	_, out, err := runTeamTask(t, r, "team", "task", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		NextCursor *string `json:"nextCursor"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil || page.NextCursor == nil || *page.NextCursor != "CUR2" {
		t.Fatalf("--json carries nextCursor: %v: %s", err, out)
	}

	r["AgentTaskListCursor"] = cursorPage3986(taskFieldsJSON, 1, false, "")
	_, out, err = runTeamTask(t, r, "team", "task", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var end map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &end); err != nil {
		t.Fatal(err)
	}
	if string(end["nextCursor"]) != "null" {
		t.Fatalf("the last page says nextCursor null, not absent: %s", out)
	}
	res = runTeamTaskFactory(t, r, "team", "task", "list")
	if e := res.Factory.IOStreams.ErrOut.(*strings.Builder).String(); strings.Contains(e, "continue with") {
		t.Fatalf("no continuation on the last page: %q", e)
	}
}

// Acceptance 4: a server without the cursor keeps the offset documents, and says nothing new.
func TestTaskListFallsBackToOffsetOnAServerWithoutTheCursor3986(t *testing.T) {
	for name, rejection := range map[string]string{"argument and field": cursorOld3986, "field only": cursorOldFieldOnly3986} {
		t.Run(name, func(t *testing.T) {
			r := taskResponses()
			r["AgentTaskListCursor"] = rejection
			r["AgentTaskList"] = taskPage2734(taskFieldsJSON, 5, true)
			res := runTeamTaskFactory(t, r, "team", "task", "list", "--offset", "2")
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			if got := len(*res.Calls); got < 2 {
				t.Fatalf("the cursor read and then the offset read: %+v", *res.Calls)
			}
			listCalls3986(t, res.Calls, "AgentTaskListCursor")
			off := listCalls3986(t, res.Calls, "AgentTaskList")
			if off.Op != "AgentTaskList" || off.RawOp != "AgentTaskList" || off.Vars["offset"] != float64(2) {
				t.Fatalf("the offset twin answers: %+v", off)
			}
			if strings.Contains(off.Query, "nextCursor") || strings.Contains(off.Query, "after") {
				t.Fatalf("the offset documents never name the cursor, so an older server accepts them: %s", off.Query)
			}
			if e := res.Factory.IOStreams.ErrOut.(*strings.Builder).String(); !strings.Contains(e, "continue with --offset 3") {
				t.Fatalf("the offset continuation: %q", e)
			}
			_, out, err := runTeamTask(t, r, "team", "task", "list", "--json")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out, "nextCursor") {
				t.Fatalf("a server without the cursor leaves nextCursor out of --json: %s", out)
			}
		})
	}
}

// An older server cannot honour a cursor the user gave: refused, never read as a first page.
func TestTaskListAfterOnAServerWithoutTheCursorIsRefused3986(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListCursor"] = cursorOld3986
	calls, _, err := runTeamTask(t, r, "team", "task", "list", "--after", "CUR1")
	if err == nil || exitOf(err) != exitcode.Usage {
		t.Fatalf("want exit %d, got %v", exitcode.Usage, err)
	}
	if !strings.Contains(err.Error(), "--offset") {
		t.Fatalf("the refusal names the way out: %v", err)
	}
	noCall3986(t, calls, "AgentTaskList")
}

// Acceptance 2: a refused cursor is its error, never an empty list.
func TestTaskListRefusedCursorSurfacesItsError3986(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListCursor"] = `{"errors":[{"message":"BAD_USER_INPUT: that cursor is not valid for this list","extensions":{"code":"BAD_USER_INPUT"}}],"data":{"agentTasksPage":null}}`
	calls, out, err := runTeamTask(t, r, "team", "task", "list", "--after", "FORGED")
	if err == nil {
		t.Fatalf("a refused cursor is an error, got output %q", out)
	}
	if exitOf(err) != exitcode.Usage || !strings.Contains(err.Error(), "that cursor is not valid for this list") {
		t.Fatalf("exit %d with %v", exitOf(err), err)
	}
	if strings.Contains(out, "app:") {
		t.Fatalf("no table, no empty list: %q", out)
	}
	noCall3986(t, calls, "AgentTaskList")
}

// --after refused before any request (acceptance 1 of the scope).
func TestTaskListAfterRefusals3986(t *testing.T) {
	for name, argv := range map[string][]string{
		"with offset":        {"--after", "C", "--offset", "5"},
		"with offset zero":   {"--after", "C", "--offset", "0"},
		"limit zero":         {"--after", "C", "--limit", "0"},
		"limit negative":     {"--after", "C", "--limit", "-1"},
		"empty":              {"--after", ""},
		"blank":              {"--after", "  "},
		"with the team view": {"--after", "C", "--team"},
	} {
		t.Run(name, func(t *testing.T) {
			// A server that would serve the request: the refusal must be the
			// command's own, not the fake's "no such field".
			r := taskResponses()
			r["AgentTaskListCursor"] = cursorPage3986(taskFieldsJSON, 1, false, "")
			calls, _, err := runTeamTask(t, r, append([]string{"team", "task", "list"}, argv...)...)
			if err == nil || exitOf(err) != exitcode.Usage {
				t.Fatalf("want exit %d, got %v", exitcode.Usage, err)
			}
			for _, c := range *calls {
				if strings.HasPrefix(c.RawOp, "AgentTask") {
					t.Fatalf("nothing is sent before the refusal: %+v", *calls)
				}
			}
		})
	}
}

// Every list variant follows the cursor, and each carries after.
func TestTaskListEveryVariantCarriesTheCursor3986(t *testing.T) {
	for name, tc := range map[string]struct {
		op   string
		argv []string
	}{
		"plain":      {"AgentTaskListCursor", nil},
		"text":       {"AgentTaskListTextCursor", []string{"--text", "x"}},
		"filtered":   {"AgentTaskListFilteredCursor", []string{"--tag-any", "a"}},
		"unresolved": {"AgentTaskListUnresolvedCursor", []string{"--unresolved"}},
		"creator":    {"AgentTaskListCreatorCursor", []string{"--creator", "user:holger"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := taskResponses()
			r[tc.op] = cursorPage3986(taskFieldsJSON, 5, true, "NEXT")
			argv := append([]string{"team", "task", "list", "--after", "C0"}, tc.argv...)
			calls, out, err := runTeamTask(t, r, append(argv, "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			c := listCalls3986(t, calls, tc.op)
			if c.Vars["after"] != "C0" {
				t.Fatalf("%s carries the cursor: %v", tc.op, c.Vars)
			}
			if _, has := c.Vars["offset"]; has {
				t.Fatalf("no offset beside the cursor: %v", c.Vars)
			}
			if !strings.Contains(out, `"nextCursor": "NEXT"`) {
				t.Fatalf("nextCursor in --json: %s", out)
			}
		})
	}
}

// Walking the cursor to its end reads every task once, whatever changed between pages.
func TestTaskListWalkFollowsTheCursorToTheEnd3986(t *testing.T) {
	pages := []struct{ after, next string }{{"", "P2"}, {"P2", "P3"}, {"P3", ""}}
	r := taskResponses()
	var seen []string
	for i, p := range pages {
		r["AgentTaskListCursor"] = cursorPage3986(taskWithID2734(fmt.Sprintf("t%d", i)), 3, p.next != "", p.next)
		argv := []string{"team", "task", "list", "--json", "--limit", "1"}
		if p.after != "" {
			argv = append(argv, "--after", p.after)
		}
		calls, out, err := runTeamTask(t, r, argv...)
		if err != nil {
			t.Fatal(err)
		}
		c := listCalls3986(t, calls, "AgentTaskListCursor")
		if p.after == "" {
			if _, has := c.Vars["after"]; has {
				t.Fatalf("the first page carries no cursor: %v", c.Vars)
			}
		} else if c.Vars["after"] != p.after {
			t.Fatalf("page %d continues from %q: %v", i, p.after, c.Vars)
		}
		var page struct {
			Tasks      []struct{ ID string } `json:"tasks"`
			NextCursor *string               `json:"nextCursor"`
		}
		if err := json.Unmarshal([]byte(out), &page); err != nil {
			t.Fatal(err)
		}
		seen = append(seen, page.Tasks[0].ID)
		if (p.next == "") != (page.NextCursor == nil) {
			t.Fatalf("page %d cursor %v, want %q", i, page.NextCursor, p.next)
		}
	}
	if strings.Join(seen, ",") != "t0,t1,t2" {
		t.Fatalf("walked %v", seen)
	}
}

// The other readers of the list documents stay on offset: `task mine`, the session
// recovery read and the externalIds readers do not follow the cursor.
func TestTaskMineStaysOnTheOffsetDocument3986(t *testing.T) {
	r := taskResponses()
	r["AgentTaskList"] = taskPage2734(startedTaskFieldsJSON, 1, false)
	calls, _, err := runTeamTask(t, r, "team", "task", "mine")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range *calls {
		if strings.HasSuffix(c.RawOp, "Cursor") {
			t.Fatalf("task mine reads by offset: %+v", c)
		}
	}
	if c := taskListCall(t, calls); strings.Contains(c.Query, "nextCursor") || strings.Contains(c.Query, "after") {
		t.Fatalf("the offset document never names the cursor: %s", c.Query)
	}
}

// ---- review round 1 (Jill, BLIND) ----------------------------------------

// The --team view walks every page, so it follows the cursor: a list that changes
// between pages must not skip or repeat a task.
func TestTeamViewWalksTheCursor3986(t *testing.T) {
	r := taskResponses()
	r["TeamReportingLines"] = r["TeamRoster"]
	r["AgentTaskListCursor"] = cursorPage3986(taskWithID2734("v1"), 2, true, "P2")
	seen := 0
	stage := func(op string) {
		if op != "AgentTaskListCursor" {
			return
		}
		if seen++; seen == 2 {
			setAttnResponse(r, "AgentTaskListCursor", cursorPage3986(taskWithID2734("v2"), 2, false, ""))
		}
	}
	calls, out, _, err := runTeamTaskStaged2734(t, r, stage, "team", "task", "list", "--team")
	if err != nil {
		t.Fatal(err)
	}
	var reads []attnCall
	for _, c := range *calls {
		if strings.HasPrefix(c.RawOp, "AgentTaskList") {
			reads = append(reads, c)
		}
	}
	if len(reads) != 2 || reads[0].RawOp != "AgentTaskListCursor" || reads[1].RawOp != "AgentTaskListCursor" {
		t.Fatalf("two cursor reads: %+v", reads)
	}
	if reads[1].Vars["after"] != "P2" {
		t.Fatalf("page 2 continues from the cursor: %v", reads[1].Vars)
	}
	if _, has := reads[1].Vars["offset"]; has {
		t.Fatalf("no offset beside the cursor: %v", reads[1].Vars)
	}
	if n := strings.Count(out, "Fix the flaky CI build"); n != 2 {
		t.Fatalf("both tasks render once: %d: %s", n, out)
	}
}

// A server that hands the same cursor back would loop: refused.
func TestTeamViewRefusesARepeatedCursor3986(t *testing.T) {
	r := taskResponses()
	r["TeamReportingLines"] = r["TeamRoster"]
	r["AgentTaskListCursor"] = cursorPage3986(taskWithID2734("w0"), 9, true, "SAME")
	pages := 0
	stage := func(op string) {
		if op != "AgentTaskListCursor" {
			return
		}
		pages++
		setAttnResponse(r, "AgentTaskListCursor", cursorPage3986(taskWithID2734(fmt.Sprintf("w%d", pages)), 9, true, "SAME"))
	}
	_, _, _, err := runTeamTaskStaged2734(t, r, stage, "team", "task", "list", "--team")
	if err == nil || !strings.Contains(err.Error(), "did not advance") || pages != 2 {
		t.Fatalf("a repeated cursor is refused at once: %v after %d pages", err, pages)
	}
}

// nextCursor null means no task remains, so hasMore with none is not trustworthy:
// printing an --offset from it would send the reader back to the start.
func TestTaskListRefusesHasMoreWithoutACursor3986(t *testing.T) {
	for name, page := range map[string]string{
		"null":  cursorPage3986(taskFieldsJSON, 5, true, ""),
		"empty": `{"data":{"agentTasksPage":{"items":[` + taskFieldsJSON + `],"total":5,"hasMore":true,"nextCursor":""}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := taskResponses()
			r["AgentTaskListCursor"] = page
			res := runTeamTaskFactory(t, r, "team", "task", "list", "--after", "C")
			if res.Err == nil || exitOf(res.Err) != exitcode.Error || !strings.Contains(res.Err.Error(), "cursor") {
				t.Fatalf("malformed: %v", res.Err)
			}
			if res.Out.Len() != 0 {
				t.Fatalf("nothing printed: %q", res.Out.String())
			}
		})
	}
}

// An older server may refuse something else in the same document. Validation is
// before execution, so the offset twin answers for itself.
func TestTaskListFallsBackWhenTheOldServerRefusesMoreThanTheCursor3986(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListCursor"] = strings.TrimSuffix(cursorOld3986, "]}") + `,{"message":"Unknown argument \"text\" on field \"Query.agentTasksPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	calls, _, err := runTeamTask(t, r, "team", "task", "list")
	if err != nil {
		t.Fatal(err)
	}
	listCalls3986(t, calls, "AgentTaskList")
}

// Many servers answer a validation error with HTTP 400; the fallback must fire there too.
func TestTaskListFallsBackOnAnHTTP400Rejection3986(t *testing.T) {
	writeTeamBinding(t)
	responses := taskResponses()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if body.OperationName == "AgentTaskListCursor" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, cursorOld3986)
			return
		}
		resp, ok := responses[body.OperationName]
		if !ok {
			resp = `{"errors":[{"message":"unstaged","extensions":{"code":"NOT_FOUND"}}]}`
		}
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "task", "list"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Fix the flaky CI build") {
		t.Fatalf("the offset twin's page: %q", out.String())
	}
}
