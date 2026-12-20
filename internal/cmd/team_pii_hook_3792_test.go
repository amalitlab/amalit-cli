package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// cli#3792: the pre-tool hook posts one personal-data access row for a call the
// App's list matches, and nothing else. The payloads in testdata/pii-hook-3792
// were captured from Claude Code 2.1.348 and codex-cli 0.174.0.

const piiMarker = "MARKER-CONTENT"

type piiRequest struct {
	op, session string
	vars        map[string]any
	raw         string
}

// piiServer is the two operations of hadron-server#6321.
type piiServer struct {
	mu       sync.Mutex
	url      string
	revision int
	entries  [][2]string
	fail     string // the recordPiiAccess answer while set
	status   int    // its HTTP status
	listFail bool
	requests []piiRequest
}

func newPIIServer(t *testing.T, entries ...[2]string) *piiServer {
	t.Helper()
	s := &piiServer{revision: 1, entries: entries}
	if len(entries) == 0 {
		s.revision = 0
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(raw, &body)
		s.requests = append(s.requests, piiRequest{op: body.OperationName, session: r.Header.Get("X-Hadron-Session"), vars: body.Variables, raw: string(raw)})
		w.Header().Set("Content-Type", "application/json")
		switch body.OperationName {
		case "AppPiiAccessList":
			if s.listFail {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			list := []map[string]string{}
			for _, e := range s.entries {
				list = append(list, map[string]string{"kind": e[0], "pattern": e[1]})
			}
			b, _ := json.Marshal(map[string]any{"data": map[string]any{"appPiiAccessList": map[string]any{"appId": "app1", "revision": s.revision, "entries": list}}})
			_, _ = w.Write(b)
		case "RecordPiiAccess":
			if s.fail != "" {
				w.WriteHeader(s.status)
				_, _ = w.Write([]byte(s.fail))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"recordPiiAccess":{"id":"r1","recordedAt":"2026-12-15T10:00:00Z"}}}`))
		default:
			t.Errorf("unexpected operation %q", body.OperationName)
		}
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// entriesPosted are the `entry` inputs of every recordPiiAccess, in order.
func (s *piiServer) posted() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, r := range s.requests {
		if r.op == "RecordPiiAccess" {
			out = append(out, r.vars["entry"].(map[string]any))
		}
	}
	return out
}

func (s *piiServer) lists() (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.requests {
		if r.op == "AppPiiAccessList" {
			n++
		}
	}
	return n
}

func (s *piiServer) set(f func()) { s.mu.Lock(); defer s.mu.Unlock(); f() }

type piiTree struct{ root, gitDir string }

// piiWorktree is a real Git worktree, the process directory, bound (session
// "s-new", App "app1") unless bound is false.
func piiWorktree(t *testing.T, srv *piiServer, bound bool) piiTree {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(root, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secrets", "a.csv"), []byte(piiMarker), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("AMALIT_TEAM_GIT_DIR", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("AMALIT_LAUNCH_FAMILY", "")
	tree := piiTree{root: root, gitDir: filepath.Join(root, ".git")}
	if bound {
		b, _ := json.Marshal(map[string]any{"sessionId": "s-new", "workerId": "wkr1", "workerName": "Iris", "appId": "app1", "server": srv.url, "tool": "claude-code", "prNumbers": []int{}})
		if err := os.WriteFile(filepath.Join(tree.gitDir, "hadron-team-session.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return tree
}

func (p piiTree) payload(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(piiTestdata, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	q, _ := json.Marshal(p.root)
	return strings.ReplaceAll(string(b), "__ROOT__", strings.Trim(string(q), `"`))
}

// call is a payload for one tool call, in the captured shape.
func (p piiTree) call(tool string, input map[string]any) string {
	b, _ := json.Marshal(map[string]any{"session_id": "h1", "cwd": p.root, "hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": input})
	return string(b)
}

var piiTestdata, _ = filepath.Abs(filepath.Join("testdata", "pii-hook-3792"))

// runPII runs the hook once. It must never fail or print: exit 2 and stdout are
// both control channels of the harness.
func runPII(t *testing.T, srv *piiServer, tool, stdin string) {
	t.Helper()
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.In, f.IOStreams.ErrOut = strings.NewReader(stdin), &errOut
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "record-pii-access", "--tool", tool, "--server", srv.url})
	if err := root.Execute(); err != nil {
		t.Fatalf("the hook failed, which a harness can read as a refusal of the tool call: %v", err)
	}
	if out.String() != "" || errOut.String() != "" {
		t.Fatalf("the hook printed: stdout %q stderr %q", out.String(), errOut.String())
	}
}

func accessRow(tool, harness, path string, revision int) map[string]any {
	row := map[string]any{"kind": "ACCESS", "toolName": tool, "harness": harness, "sessionId": "s-new", "listRevision": float64(revision)}
	if path != "" {
		row["path"] = path
	}
	return row
}

func wantPosted(t *testing.T, srv *piiServer, want ...map[string]any) {
	t.Helper()
	got := srv.posted()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("posted rows\n got %v\nwant %v", got, want)
	}
}

func TestPIIHookPostsOneRowForAListedPath3792(t *testing.T) {
	for _, c := range []struct {
		payload, tool string
		want          []map[string]any
	}{
		{"claude-read", "claude", []map[string]any{accessRow("Read", "claude", "secrets/a.csv", 1)}},
		{"claude-edit", "claude", []map[string]any{accessRow("Edit", "claude", "secrets/a.csv", 1)}},
		{"codex-apply-patch", "codex", []map[string]any{accessRow("apply_patch", "codex", "secrets/a.csv", 1), accessRow("apply_patch", "codex", "secrets/new.csv", 1)}},
		{"codex-view-image", "codex", []map[string]any{accessRow("view_image", "codex", "secrets/a.png", 1)}},
		// A shell command that reads the same file is documented as not covered.
		{"claude-bash", "claude", nil},
		{"codex-bash", "codex", nil},
	} {
		t.Run(c.payload, func(t *testing.T) {
			srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
			tree := piiWorktree(t, srv, true)
			runPII(t, srv, c.tool, tree.payload(t, c.payload))
			wantPosted(t, srv, c.want...)
			for _, r := range srv.requests {
				if strings.Contains(r.raw, piiMarker) || strings.Contains(r.raw, "MARKER") {
					t.Fatalf("a request carries content: %s", r.raw)
				}
				if r.session != "s-new" {
					t.Fatalf("%s was sent with session %q", r.op, r.session)
				}
				if r.vars["appRef"] != "app1" {
					t.Fatalf("%s names App %v", r.op, r.vars["appRef"])
				}
			}
		})
	}
}

// The row's fields are a closed set: no actor, no time, no outcome, no argument
// beyond the path.
func TestPIIHookRowFieldsAreAClosedSet3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"TOOL", "mcp__crm__lookup"}, [2]string{"TOOL", "Bash"})
	tree := piiWorktree(t, srv, true)
	runPII(t, srv, "claude", tree.call("mcp__crm__lookup", map[string]any{"customer": piiMarker, "path": piiMarker, "file_path": piiMarker}))
	runPII(t, srv, "claude", tree.call("Bash", map[string]any{"command": "cat " + piiMarker}))
	wantPosted(t, srv, accessRow("mcp__crm__lookup", "claude", "", 1), accessRow("Bash", "claude", "", 1))
}

func TestPIIHookPathIsRelativeInsideTheWorktreeAndAbsoluteOutside3792(t *testing.T) {
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.ToSlash(filepath.Join(outside, "b.csv"))
	srv := newPIIServer(t, [2]string{"PATH", "secrets/*.csv"}, [2]string{"PATH", filepath.ToSlash(outside) + "/**"})
	tree := piiWorktree(t, srv, true)
	for _, p := range []string{"secrets/a.csv", "./secrets/../secrets/a.csv", filepath.Join(tree.root, "secrets", "a.csv"), filepath.Join(outside, "b.csv"), "other/a.csv", "secrets/sub/a.csv"} {
		runPII(t, srv, "claude", tree.call("Read", map[string]any{"file_path": p}))
	}
	in := accessRow("Read", "claude", "secrets/a.csv", 1)
	wantPosted(t, srv, in, in, in, accessRow("Read", "claude", out, 1))
}

// An entry that starts with / watches only paths outside the worktree, however
// the call wrote the path (the gate's second binding reading).
func TestPIIHookAbsoluteEntryDoesNotMatchInsideTheWorktree3792(t *testing.T) {
	srv := newPIIServer(t)
	tree := piiWorktree(t, srv, true)
	srv.set(func() { srv.revision, srv.entries = 1, [][2]string{{"PATH", filepath.ToSlash(tree.root) + "/**"}} })
	runPII(t, srv, "claude", tree.payload(t, "claude-read"))
	wantPosted(t, srv)
}

func TestPIIHookRecordsNothingWithoutAListOrABinding3792(t *testing.T) {
	for _, c := range []struct {
		name  string
		bound bool
		lists int
	}{{"no list", true, 1}, {"no bound session", false, 0}} {
		t.Run(c.name, func(t *testing.T) {
			srv := newPIIServer(t)
			tree := piiWorktree(t, srv, c.bound)
			for range 3 {
				runPII(t, srv, "claude", tree.payload(t, "claude-read"))
			}
			wantPosted(t, srv)
			if n := srv.lists(); n != c.lists {
				t.Fatalf("read the list %d times, want %d", n, c.lists)
			}
			log, _ := os.ReadFile(filepath.Join(tree.gitDir, "hadron-pii-access.log"))
			if n := strings.Count(string(log), "\n"); n != 1 {
				t.Fatalf("want one notice for the session, log has %d lines: %s", n, log)
			}
		})
	}
}

// age rewrites the hook's local times as if d had passed.
func (p piiTree) age(t *testing.T, d time.Duration) {
	t.Helper()
	for _, name := range []string{"hadron-pii-access.json", "hadron-pii-queue.json"} {
		file := filepath.Join(p.gitDir, name)
		b, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		b, _ = json.Marshal(shiftTimes(v, d))
		if err := os.WriteFile(file, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func shiftTimes(v any, d time.Duration) any {
	switch x := v.(type) {
	case map[string]any:
		for k := range x {
			x[k] = shiftTimes(x[k], d)
		}
	case []any:
		for i := range x {
			x[i] = shiftTimes(x[i], d)
		}
	case string:
		if at, err := time.Parse(time.RFC3339Nano, x); err == nil && !at.IsZero() {
			return at.Add(-d).Format(time.RFC3339Nano)
		}
	}
	return v
}

func TestPIIHookListChangeAppliesAfterTheFiveMinutePoll3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "other/**"})
	tree := piiWorktree(t, srv, true)
	read := tree.payload(t, "claude-read")
	runPII(t, srv, "claude", read)
	srv.set(func() { srv.revision, srv.entries = 2, [][2]string{{"PATH", "secrets/**"}} })
	tree.age(t, 4*time.Minute+50*time.Second)
	runPII(t, srv, "claude", read)
	wantPosted(t, srv)
	tree.age(t, 15*time.Second)
	runPII(t, srv, "claude", read)
	wantPosted(t, srv, accessRow("Read", "claude", "secrets/a.csv", 2))
	if n := srv.lists(); n != 2 {
		t.Fatalf("read the list %d times, want 2", n)
	}
}

const piiRateLimited = `{"errors":[{"message":"slow down","extensions":{"code":"RATE_LIMITED","retryAfterSeconds":30}}],"data":null}`

func TestPIIHookQueuesAFailedPostAndRecordsTheGap3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
	tree := piiWorktree(t, srv, true)
	queue := filepath.Join(tree.gitDir, "hadron-pii-queue.json")
	srv.set(func() { srv.fail, srv.status = `{"errors":[{"message":"down"}]}`, 503 })
	start := time.Now()
	read := tree.payload(t, "claude-read")
	runPII(t, srv, "claude", read)
	runPII(t, srv, "claude", tree.payload(t, "claude-edit"))
	fi, err := os.Stat(queue)
	if err != nil {
		t.Fatalf("no queue file: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("queue mode %v", fi.Mode().Perm())
	}
	if b, _ := os.ReadFile(queue); strings.Contains(string(b), "MARK") {
		t.Fatalf("the queue holds content: %s", b)
	}
	if n := len(srv.posted()); n != 1 {
		t.Fatalf("tried %d posts; the second call is inside the backoff and must go straight to the queue", n)
	}
	srv.set(func() { srv.fail, srv.requests = "", nil })
	tree.age(t, 10*time.Minute)
	runPII(t, srv, "claude", tree.payload(t, "claude-bash")) // any later call sends what waits
	got := srv.posted()
	if len(got) != 3 {
		t.Fatalf("posted %v", got)
	}
	if !reflect.DeepEqual(got[:2], []map[string]any{accessRow("Read", "claude", "secrets/a.csv", 1), accessRow("Edit", "claude", "secrets/a.csv", 1)}) {
		t.Fatalf("queued rows sent as %v", got[:2])
	}
	gap := got[2]
	if gap["kind"] != "GAP" || gap["missedCount"] != float64(2) || gap["harness"] != "claude" || gap["sessionId"] != "s-new" || len(gap) != 6 {
		t.Fatalf("gap row = %v", gap)
	}
	first, err1 := time.Parse(time.RFC3339Nano, fmt.Sprint(gap["gapFirstAt"]))
	last, err2 := time.Parse(time.RFC3339Nano, fmt.Sprint(gap["gapLastAt"]))
	if err1 != nil || err2 != nil || last.Before(first) || first.Before(start.Add(-11*time.Minute)) || last.After(time.Now().Add(-9*time.Minute)) {
		t.Fatalf("gap times %v..%v", gap["gapFirstAt"], gap["gapLastAt"])
	}
	if _, err := os.Stat(queue); !os.IsNotExist(err) {
		t.Fatalf("the queue file is still there: %v", err)
	}
	runPII(t, srv, "claude", tree.payload(t, "claude-bash"))
	if n := len(srv.posted()); n != 3 {
		t.Fatalf("the gap was reported again: %d posts", n)
	}
}

func TestPIIHookWaitsAsLongAsTheRateLimitSays3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
	tree := piiWorktree(t, srv, true)
	srv.set(func() { srv.fail, srv.status = piiRateLimited, 200 })
	runPII(t, srv, "claude", tree.payload(t, "claude-read"))
	srv.set(func() { srv.fail, srv.requests = "", nil })
	tree.age(t, 25*time.Second)
	runPII(t, srv, "claude", tree.payload(t, "claude-bash"))
	if n := len(srv.posted()); n != 0 {
		t.Fatalf("retried %d times before retryAfterSeconds passed", n)
	}
	tree.age(t, 6*time.Second)
	runPII(t, srv, "claude", tree.payload(t, "claude-bash"))
	if n := len(srv.posted()); n != 2 {
		t.Fatalf("sent %d posts after the wait, want the row and the gap", n)
	}
}

func TestPIIHookDropsRowsPastTheWindowAndCountsThem3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
	tree := piiWorktree(t, srv, true)
	srv.set(func() { srv.fail, srv.status = "", 502; srv.fail = "bad gateway" })
	runPII(t, srv, "claude", tree.payload(t, "claude-read"))
	tree.age(t, 4*time.Hour+time.Minute)
	srv.set(func() { srv.fail, srv.requests = "", nil })
	runPII(t, srv, "claude", tree.payload(t, "claude-bash"))
	got := srv.posted()
	if len(got) != 1 || got[0]["kind"] != "GAP" || got[0]["missedCount"] != float64(1) {
		t.Fatalf("posted %v, want only the gap row", got)
	}
	log, _ := os.ReadFile(filepath.Join(tree.gitDir, "hadron-pii-access.log"))
	if strings.Count(string(log), "dropped 1") != 1 || strings.Contains(string(log), "secrets") {
		t.Fatalf("log = %s", log)
	}
}

func TestPIIHookDoesNotQueueARefusalThatCannotSucceed3792(t *testing.T) {
	for code, logged := range map[string]string{
		"APP_NOT_FOUND": "APP_NOT_FOUND", "BAD_USER_INPUT": "BAD_USER_INPUT", "FORBIDDEN": "FORBIDDEN",
		"secrets/a.csv": "(refused)", // not a code, so it may be text: it stays out of the log
	} {
		t.Run(logged, func(t *testing.T) {
			srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
			tree := piiWorktree(t, srv, true)
			srv.set(func() {
				srv.fail, srv.status = `{"errors":[{"message":"secrets/a.csv no","extensions":{"code":"`+code+`"}}],"data":null}`, 200
			})
			runPII(t, srv, "claude", tree.payload(t, "claude-read"))
			tree.age(t, time.Hour)
			runPII(t, srv, "claude", tree.payload(t, "claude-bash"))
			access := slices.DeleteFunc(srv.posted(), func(m map[string]any) bool { return m["kind"] != "ACCESS" })
			if len(access) != 1 {
				t.Fatalf("the refused row was sent %d times", len(access))
			}
			if _, err := os.Stat(filepath.Join(tree.gitDir, "hadron-pii-queue.json")); !os.IsNotExist(err) {
				t.Fatalf("a queue file is left: %v", err)
			}
			log, _ := os.ReadFile(filepath.Join(tree.gitDir, "hadron-pii-access.log"))
			if !strings.Contains(string(log), logged) || strings.Contains(string(log), "secrets") {
				t.Fatalf("log = %s", log)
			}
		})
	}
}

func TestPIIHookNeverFailsTheToolCall3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
	tree := piiWorktree(t, srv, true)
	for _, in := range []string{"", "not json", "[]", `{"tool_name":7}`, `{"tool_name":"Read"}`, `{"tool_name":"Read","tool_input":"x"}`, `{"tool_name":"Read","tool_input":{"file_path":9}}`} {
		runPII(t, srv, "claude", in)
	}
	wantPosted(t, srv)
	srv.set(func() { srv.listFail = true })
	tree.age(t, time.Hour)
	runPII(t, srv, "claude", tree.payload(t, "claude-read"))
	// The last list the server gave still applies while it cannot be read.
	srv.set(func() { srv.listFail = false })
}

func TestPIIHookNamesTheLaunchedFamily3792(t *testing.T) {
	for family, want := range map[string]string{"glm": "glm", "kimi": "kimi", "": "claude", "Not A Family!": "claude"} {
		srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
		tree := piiWorktree(t, srv, true)
		t.Setenv("AMALIT_LAUNCH_FAMILY", family)
		runPII(t, srv, "claude", tree.payload(t, "claude-read"))
		wantPosted(t, srv, accessRow("Read", want, "secrets/a.csv", 1))
	}
}

// The binding is the launched worktree's, also after the agent changed its
// directory into another worker's worktree.
func TestPIIHookUsesTheProjectDirectorysBinding3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
	mine := piiWorktree(t, srv, true)
	piiWorktree(t, srv, false) // now the process directory, and unbound
	t.Setenv("CLAUDE_PROJECT_DIR", mine.root)
	runPII(t, srv, "claude", mine.payload(t, "claude-read"))
	wantPosted(t, srv, accessRow("Read", "claude", "secrets/a.csv", 1))
}

// The credential goes only to the server the session was started on.
func TestPIIHookRecordsNothingForASessionOfAnotherServer3792(t *testing.T) {
	other, srv := newPIIServer(t, [2]string{"PATH", "secrets/**"}), newPIIServer(t, [2]string{"PATH", "secrets/**"})
	tree := piiWorktree(t, other, true)
	runPII(t, srv, "claude", tree.payload(t, "claude-read"))
	if len(other.requests)+len(srv.requests) != 0 {
		t.Fatalf("sent %v and %v", other.requests, srv.requests)
	}
}

func installPII(t *testing.T, srv *piiServer, args ...string) (map[string]any, error) {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "install-pii-hook", "--json", "--server", srv.url}, args...))
	if err := root.Execute(); err != nil {
		return nil, err
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out.String()), &v); err != nil {
		t.Fatalf("not JSON: %v: %s", err, out.String())
	}
	return v, nil
}

func TestInstallPIIHookIsIdempotentAndKeepsTheUsersHooks3792(t *testing.T) {
	for _, tool := range []string{"claude", "codex"} {
		t.Run(tool, func(t *testing.T) {
			srv := newPIIServer(t)
			tree := piiWorktree(t, srv, true)
			home := t.TempDir()
			t.Setenv("CODEX_HOME", home)
			file := filepath.Join(tree.root, ".claude", "settings.local.json")
			if tool == "codex" {
				file = filepath.Join(home, "hooks.json")
			}
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			mine := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"mine"}]}],"Stop":[{"hooks":[{"type":"command","command":"stop"}]}]},"n":12345678901234567890}`
			if err := os.WriteFile(file, []byte(mine), 0o600); err != nil {
				t.Fatal(err)
			}
			v, err := installPII(t, srv, "--tool", tool)
			if err != nil {
				t.Fatal(err)
			}
			if v["changed"] != true || v["file"] != file || v["tool"] != tool || v["needsTrust"] != (tool == "codex") {
				t.Fatalf("result %v", v)
			}
			first, _ := os.ReadFile(file)
			for _, want := range []string{`"mine"`, `"stop"`, "12345678901234567890", `"matcher": "Bash"`, "record-pii-access --tool " + tool} {
				if !strings.Contains(string(first), want) {
					t.Fatalf("%s is missing from %s", want, first)
				}
			}
			if v, err = installPII(t, srv, "--tool", tool); err != nil || v["changed"] != false {
				t.Fatalf("second install: %v %v", v, err)
			}
			if again, _ := os.ReadFile(file); string(again) != string(first) {
				t.Fatalf("second install rewrote the file: %s", again)
			}
		})
	}
}

func TestInstallPIIHookRefusals3792(t *testing.T) {
	srv := newPIIServer(t)
	tree := piiWorktree(t, srv, true)
	t.Setenv("CODEX_HOME", filepath.Join(tree.root, "secrets"))
	if _, err := installPII(t, srv, "--tool", "codex"); err == nil || !strings.Contains(err.Error(), "inside the Git worktree") {
		t.Fatalf("a Codex home inside a worktree: %v", err)
	}
	// --codex-home="$UNSET" must not fall back to another home.
	other := t.TempDir()
	t.Setenv("CODEX_HOME", other)
	if _, err := installPII(t, srv, "--tool", "codex", "--codex-home", ""); err == nil || !strings.Contains(err.Error(), "--codex-home is empty") {
		t.Fatalf("an empty --codex-home: %v", err)
	}
	if entries, _ := os.ReadDir(other); len(entries) != 0 {
		t.Fatalf("an empty --codex-home changed $CODEX_HOME: %v", entries)
	}
	if _, err := installPII(t, srv, "--tool", "cursor"); err == nil {
		t.Fatal("an unknown tool was accepted")
	}
	piiWorktree(t, srv, false)
	if _, err := installPII(t, srv, "--tool", "claude"); err == nil || !strings.Contains(err.Error(), "no active session") {
		t.Fatalf("an unbound worktree: %v", err)
	}
}

// Exit 2 from a pre-tool hook denies the call in both harnesses, and an older
// amalit on PATH answers an unknown command with 2. The installed line must
// turn every failure into 0.
func TestInstalledPIIHookLineNeverDeniesTheCall3792(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	srv := newPIIServer(t)
	tree := piiWorktree(t, srv, true)
	if _, err := installPII(t, srv, "--tool", "claude"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(tree.root, ".claude", "settings.local.json"))
	var cfg struct {
		Hooks struct {
			PreToolUse []struct {
				Matcher *string `json:"matcher"`
				Hooks   []struct {
					Command string  `json:"command"`
					Timeout float64 `json:"timeout"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil || len(cfg.Hooks.PreToolUse) != 1 || len(cfg.Hooks.PreToolUse[0].Hooks) != 1 {
		t.Fatalf("%v: %s", err, b)
	}
	h := cfg.Hooks.PreToolUse[0].Hooks[0]
	if cfg.Hooks.PreToolUse[0].Matcher != nil || h.Timeout != 10 {
		t.Fatalf("group %+v", cfg.Hooks.PreToolUse[0])
	}
	bin := t.TempDir()
	run := func(what string) {
		t.Helper()
		c := exec.Command(sh, "-c", h.Command)
		c.Env = []string{"PATH=" + bin}
		if out, err := c.CombinedOutput(); err != nil || len(out) != 0 {
			t.Errorf("%s: %v: %q", what, err, out)
		}
	}
	run("no amalit on PATH")
	// An older release names the unknown command and exits 2. The stub is the
	// binary the hook line runs, `amalit`: written as `hadron` it was never run,
	// and this case passed as a copy of the one above (#4130 review).
	if err := os.WriteFile(filepath.Join(bin, "amalit"), []byte("#!"+sh+"\necho out\necho unknown command >&2\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run("an older release")
}

// A session that belongs to another worktree than the terminal is refused by
// this CLI itself (cli#3091). Waiting cannot change that, so nothing is queued.
func TestPIIHookDoesNotQueueWhatThisCLIRefused3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
	tree := piiWorktree(t, srv, true)
	launcherEnv3091 = "id1::" + t.TempDir()
	t.Cleanup(func() { launcherEnv3091 = "" })
	runPII(t, srv, "claude", tree.payload(t, "claude-read"))
	wantPosted(t, srv)
	if _, err := os.Stat(filepath.Join(tree.gitDir, "hadron-pii-queue.json")); !os.IsNotExist(err) {
		t.Fatalf("queued: %v", err)
	}
	if log, _ := os.ReadFile(filepath.Join(tree.gitDir, "hadron-pii-access.log")); !strings.Contains(string(log), "another worktree") {
		t.Fatalf("log = %s", log)
	}
}

type readerFunc3792 func([]byte) (int, error)

func (f readerFunc3792) Read(b []byte) (int, error) { return f(b) }

// Whatever the hook's own code does, the harness sees silence and exit 0.
func TestPIIHookIsSilentWhateverHappensInside3792(t *testing.T) {
	piiWorktree(t, newPIIServer(t), true)
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	f.IOStreams.In = readerFunc3792(func([]byte) (int, error) {
		fmt.Fprint(f.IOStreams.Out, "noise")
		fmt.Fprint(f.IOStreams.ErrOut, "noise")
		panic("boom")
	})
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "record-pii-access", "--tool", "claude"})
	if err := root.Execute(); err != nil || out.String() != "" || errOut.String() != "" {
		t.Fatalf("err %v, stdout %q, stderr %q", err, out.String(), errOut.String())
	}
}

// With the root unknown, a relative path would be judged from the wrong place.
func TestPIIHookSaysWhenTheWorktreeRootIsUnknown3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "**"})
	tree := piiWorktree(t, srv, true)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("needs git")
	}
	bin := t.TempDir()
	stub := "#!/bin/sh\ncase \"$*\" in *--show-toplevel*) exit 128;; esac\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	runPII(t, srv, "claude", tree.payload(t, "claude-read"))
	wantPosted(t, srv)
	if log, _ := os.ReadFile(filepath.Join(tree.gitDir, "hadron-pii-access.log")); !strings.Contains(string(log), "worktree's root") {
		t.Fatalf("log = %s", log)
	}
}

// A path goes to a server only when the session is known to be bound there.
func TestPIIHookNeedsTheBindingsServer3792(t *testing.T) {
	srv := newPIIServer(t, [2]string{"PATH", "secrets/**"})
	tree := piiWorktree(t, srv, true)
	file := filepath.Join(tree.gitDir, "hadron-team-session.json")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(b), srv.url, "", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	runPII(t, srv, "claude", tree.payload(t, "claude-read"))
	wantPosted(t, srv)
	if log, _ := os.ReadFile(filepath.Join(tree.gitDir, "hadron-pii-access.log")); !strings.Contains(string(log), "another server") {
		t.Fatalf("log = %s", log)
	}
}

// A plain directory can be bound too, and its root is the directory itself
// whatever else the binding lacks.
func TestInstallPIIHookInAPlainDirectory3792(t *testing.T) {
	for _, app := range []string{"app1", ""} {
		srv := newPIIServer(t)
		dir := t.TempDir()
		t.Chdir(dir)
		t.Setenv("AMALIT_TEAM_GIT_DIR", "")
		b, _ := json.Marshal(map[string]any{"sessionId": "s-new", "workerId": "wkr1", "appId": app, "server": srv.url, "tool": "claude-code", "prNumbers": []int{}})
		if err := os.Mkdir(filepath.Join(dir, ".hadron-team"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".hadron-team", "hadron-team-session.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := installPII(t, srv); err != nil {
			t.Errorf("app %q: %v", app, err)
		}
	}
}
