package cmd

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// cli#4490 (cor:dmo:090:06, amalit-server#8458): a chat read prints whether the
// reader's own mark moved and, if not, why and where it stands, from the page's
// readMark. One case per ChatReadMarkReason, after the case list of the server's
// resolvers.readMark1616.test.ts; the wording after "not moved:" is pinned by a
// fragment that tells the reasons apart.

type readMarkCase4490 struct {
	reason   string
	moved    bool
	readPos  string // the JSON of the position, "null" when the server gave none
	delivery string
	want     []string // fragments the line must carry
	wantNot  []string
}

var readMarkCases4490 = []readMarkCase4490{
	{"ADVANCED", true, "12", "12", []string{"read mark: moved", "read position #12", "delivered through #12"}, []string{"not moved"}},
	{"ALL_TICKER", false, "5", "9", []string{"read mark: not moved", "all-relevance ticker", "read position #5", "delivered through #9"}, nil},
	{"ALREADY_CURRENT", false, "5", "5", []string{"read mark: not moved", "ended at or before the mark"}, nil},
	{"BEFORE_WINDOW", false, "5", "5", []string{"read mark: not moved", "--before"}, nil},
	{"CHANNEL_CHANGED", false, "null", "null", []string{"read mark: not moved", "recreated or removed", "read position unknown", "delivered through unknown"}, nil},
	{"CURSORLESS", false, "5", "5", []string{"read mark: not moved", "no --since"}, nil},
	{"DEFERRED", false, "5", "5", []string{"read mark: moves after this read is delivered"}, []string{"not moved"}},
	{"ENCRYPTED", false, "5", "5", []string{"read mark: not moved", "encrypted"}, nil},
	{"FAILED", false, "null", "null", []string{"read mark: not confirmed", "may or may not have moved"}, []string{"not moved"}},
	{"FILTERED", false, "5", "5", []string{"read mark: not moved", "only some of the channel's messages"}, nil},
	{"GAP", false, "5", "5", []string{"read mark: not moved", "starts after your mark", "read from the mark"}, nil},
	{"NOT_APPLICABLE", false, "null", "null", []string{"read mark: not applicable", "not made from a live worker session of yours"}, []string{"moved", "read position"}},
	{"NOT_ATTENDING", false, "null", "null", []string{"read mark: not moved", "not attending"}, nil},
	{"NO_LIMIT", false, "5", "5", []string{"read mark: not moved", "only counts"}, nil},
	{"OFFSET", false, "5", "5", []string{"read mark: not moved", "offset"}, nil},
}

func readMarkJSON4490(c readMarkCase4490) string {
	moved := "false"
	if c.moved {
		moved = "true"
	}
	return `"readMark":{"moved":` + moved + `,"reason":"` + c.reason + `","readPosition":` + c.readPos + `,"deliveredThrough":` + c.delivery + `}`
}

func channelPage4490(mark string) string {
	if mark != "" {
		mark = mark + ","
	}
	return `{"data":{"channelMessages":{"total":1,` + mark + `"items":[` + messageJSON + `]}}}`
}

func TestChannelReadPrintsTheReadMarkVerdict4490(t *testing.T) {
	for _, c := range readMarkCases4490 {
		t.Run(c.reason, func(t *testing.T) {
			gql, _ := captureGraphQL(t, map[string]string{"ChannelMessages": channelPage4490(readMarkJSON4490(c))})
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs([]string{"channel", "read", "r", "--server", gql.URL})
			if err := root.Execute(); err != nil {
				t.Fatalf("a read whose mark did not move is not a failure: %v", err)
			}
			got := out.String()
			if n := strings.Count(got, "read mark:"); n != 1 {
				t.Fatalf("one verdict line per read, got %d:\n%s", n, got)
			}
			line := got[strings.Index(got, "read mark:"):]
			for _, w := range c.want {
				if !strings.Contains(line, w) {
					t.Errorf("verdict lacks %q:\n%s", w, line)
				}
			}
			for _, w := range c.wantNot {
				if strings.Contains(line, w) {
					t.Errorf("verdict must not say %q:\n%s", w, line)
				}
			}
			if !strings.Contains(got, "hello") {
				t.Errorf("the messages still print:\n%s", got)
			}
		})
	}
}

func TestChannelReadJSONPassesTheReadMarkThrough4490(t *testing.T) {
	c := readMarkCases4490[1] // ALL_TICKER, positions 5 and 9
	gql, _ := captureGraphQL(t, map[string]string{"ChannelMessages": channelPage4490(readMarkJSON4490(c))})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"channel", "read", "r", "--json", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	var got struct {
		ReadMark json.RawMessage `json:"readMark"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	var a, b any
	_ = json.Unmarshal(got.ReadMark, &a)
	_ = json.Unmarshal([]byte(`{"moved":false,"reason":"ALL_TICKER","readPosition":5,"deliveredThrough":9}`), &b)
	if !jsonEqual4490(a, b) {
		t.Errorf("readMark must pass through unchanged, got %s", got.ReadMark)
	}
}

func jsonEqual4490(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// An older server refuses the field (a validation error, no path): the read
// goes on without it and prints no verdict.
const refusedReadMark4490 = `{"errors":[{"message":"Cannot query field \"readMark\" on type \"TeamChatMessagesPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

func TestChannelReadAgainstAnOlderServerPrintsNoVerdict4490(t *testing.T) {
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		if op == "ChannelMessagesNoMark" {
			return channelPage4490("")
		}
		return refusedReadMark4490
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"channel", "read", "r", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("an older server's refusal of readMark must not fail the read: %v", err)
	}
	if !strings.Contains(out.String(), "hello") || strings.Contains(out.String(), "read mark") {
		t.Errorf("messages and no verdict expected:\n%s", out.String())
	}
	// --json: the key is there and null, not absent.
	f, out = testFactory(t)
	root = NewRootCmd(f)
	root.SetArgs([]string{"channel", "read", "r", "--json", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out.String(), `"readMark": null`) && !strings.Contains(out.String(), `"readMark":null`) {
		t.Errorf("readMark must be null on an older server:\n%s", out.String())
	}
}

// An unrelated validation refusal is the read's own failure, not a reason to
// retry without the field.
func TestChannelReadOtherRefusalStillFails4490(t *testing.T) {
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		if op == "ChannelMessagesNoMark" {
			t.Errorf("must not retry on a refusal that is not readMark's")
		}
		return `{"errors":[{"message":"Cannot query field \"items\" on type \"TeamChatMessagesPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"channel", "read", "r", "--server", gql.URL})
	if err := root.Execute(); err == nil {
		t.Fatal("a refusal that is not readMark's must fail the read")
	}
}

// teamChatStaged4490 answers the operations around a bound read: the head probe
// and the rest come from chatReadResponses, which stages the page itself.
func teamChatStaged4490(op string, base map[string]string) string {
	if op == "TeamChatReadHead" {
		return `{"data":{"teamChatMessages":{"items":[{"seq":2}]}}}`
	}
	if op == "TeamChatReadMetadata" {
		return `{"data":{"app":{"id":"capp100000000000000000000","defaultChannel":{"id":"ch1","lastSeq":2}}}}`
	}
	return base[op]
}

func teamChatMark4490(t *testing.T, args []string, respond func(op string) string) (string, error) {
	t.Helper()
	return teamChatMarkBound4490(t, true, args, respond)
}

// bound=false reads with --app and no worker binding: the plain page document.
func teamChatMarkBound4490(t *testing.T, bound bool, args []string, respond func(op string) string) (string, error) {
	t.Helper()
	if bound {
		writeTeamBinding(t)
	} else {
		args = append(args, "--app", "hrn:app:acme.com:team")
	}
	srv, _ := captureGraphQLFunc(t, respond)
	if bound {
		setTeamBindingServer(t, srv.URL)
	}
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"team", "chat", "read"}, args...), "--server", srv.URL))
	err := root.Execute()
	return out.String(), err
}

func teamChatMarked4490(c readMarkCase4490) func(op string) string {
	base := chatReadResponses()
	page := strings.Replace(teamChatPage(2, 1, 2), `"total":2,`, `"total":2,`+readMarkJSON4490(c)+",", 1)
	return func(op string) string {
		if op == "TeamChatMessages" {
			return page
		}
		return teamChatStaged4490(op, base)
	}
}

func TestTeamChatReadPrintsTheReadMarkVerdict4490(t *testing.T) {
	for _, c := range readMarkCases4490 {
		t.Run(c.reason, func(t *testing.T) {
			got, err := teamChatMark4490(t, []string{"--since", "0"}, teamChatMarked4490(c))
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if n := strings.Count(got, "read mark:"); n != 1 {
				t.Fatalf("one verdict line per read, got %d:\n%s", n, got)
			}
			line := got[strings.Index(got, "read mark:"):]
			for _, w := range c.want {
				if !strings.Contains(line, w) {
					t.Errorf("verdict lacks %q:\n%s", w, line)
				}
			}
			for _, w := range c.wantNot {
				if strings.Contains(line, w) {
					t.Errorf("verdict must not say %q:\n%s", w, line)
				}
			}
		})
	}
}

func TestTeamChatReadJSONPassesTheReadMarkThrough4490(t *testing.T) {
	c := readMarkCases4490[1]
	got, err := teamChatMark4490(t, []string{"--since", "0", "--json"}, teamChatMarked4490(c))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var res struct {
		ReadMark json.RawMessage `json:"readMark"`
	}
	if err := json.Unmarshal([]byte(got), &res); err != nil {
		t.Fatalf("json: %v\n%s", err, got)
	}
	var a, b any
	_ = json.Unmarshal(res.ReadMark, &a)
	_ = json.Unmarshal([]byte(`{"moved":false,"reason":"ALL_TICKER","readPosition":5,"deliveredThrough":9}`), &b)
	if !jsonEqual4490(a, b) {
		t.Errorf("readMark must pass through unchanged, got %s", res.ReadMark)
	}
}

// opCount4490 counts operations asked of a fake server. The handler answers
// each request on its own goroutine (the bound read's head probe and metadata
// overlap its page), so the count is guarded: an unlocked map is a data race
// that fails any PR's race job intermittently.
type opCount4490 struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *opCount4490) add(op string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	c.n[op]++
}

func (c *opCount4490) get(op string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[op]
}

func TestTeamChatReadAgainstAnOlderServerPrintsNoVerdict4490(t *testing.T) {
	base := chatReadResponses()
	for name, bound := range map[string]bool{"bound": true, "unbound": false} {
		t.Run(name, func(t *testing.T) {
			asked := &opCount4490{}
			got, err := teamChatMarkBound4490(t, bound, []string{"--since", "0"}, func(op string) string {
				asked.add(op)
				switch op {
				case "TeamChatMessages": // the readMark documents, refused
					return refusedReadMark4490
				case "TeamChatReadPageAttributedNoMark", "TeamChatReadPageNoMark":
					return base["TeamChatMessages"]
				}
				return teamChatStaged4490(op, base)
			})
			if err != nil {
				t.Fatalf("an older server's refusal of readMark must not fail the read: %v", err)
			}
			if strings.Contains(got, "read mark") || !strings.Contains(got, "[2]") {
				t.Errorf("messages and no verdict expected:\n%s", got)
			}
			if asked.get("TeamChatMessages") != 1 {
				t.Errorf("the refused document is asked once, then the command stays on the older one: %v", asked.n)
			}
		})
	}
}

// A refusal that is not readMark's is the read's own failure on either path, and
// the document without the field is not asked.
func TestTeamChatReadOtherRefusalStillFails4490(t *testing.T) {
	base := chatReadResponses()
	for name, bound := range map[string]bool{"bound": true, "unbound": false} {
		t.Run(name, func(t *testing.T) {
			respond := func(op string) string {
				switch op {
				case "TeamChatMessages":
					return `{"errors":[{"message":"Cannot query field \"items\" on type \"TeamChatMessagesPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
				case "TeamChatReadPageAttributedNoMark", "TeamChatReadPageNoMark":
					t.Errorf("must not retry without readMark on a refusal that is not readMark's (%s)", op)
				}
				return teamChatStaged4490(op, base)
			}
			args := []string{"team", "chat", "read", "--since", "0"}
			if bound {
				writeTeamBinding(t)
			} else {
				args = append(args, "--app", "hrn:app:acme.com:team")
			}
			srv, _ := captureGraphQLFunc(t, respond)
			if bound {
				setTeamBindingServer(t, srv.URL)
			}
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(args, "--server", srv.URL))
			if err := root.Execute(); err == nil {
				t.Fatal("a refusal that is not readMark's must fail the read")
			}
		})
	}
}

// LOCAL F1 (AT0.19259.1.1): a bound read's page always says DEFERRED, so the
// line may promise a move only for the reads the command then marks; the others
// say why they are not counted. Each row also pins whether the mark call was made.
func TestTeamChatReadDeferredLineFollowsTheMarkRule4490(t *testing.T) {
	deferred := readMarkCase4490{"DEFERRED", false, "5", "9", nil, nil}
	for _, tc := range []struct {
		args    []string
		marked  bool
		wantSay string
		// foreign: the binding names another server than --server (LOCAL P2).
		// empty: the page holds no message, so nothing is there to mark.
		foreign, empty bool
	}{
		{[]string{"--since", "0"}, true, "moves after this read is delivered", false, false},
		{[]string{"--since", "0", "--all"}, true, "moves after this read is delivered", false, false},
		{[]string{"--mentions-me", "--limit", "1"}, false, "shows only some of the messages", false, false},
		{[]string{}, false, "newest-page read", false, false},
		{[]string{"--before", "3"}, false, "--before reads backward", false, false},
		{[]string{"--since", "5"}, false, "read from the mark", false, false},
		{[]string{"--since", "0"}, false, "not the server this worktree is bound to", true, false},
		{[]string{"--since", "0"}, false, "no message to mark", false, true},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			writeTeamBinding(t)
			resp := chatReadResponses()
			page := teamChatPage(2, 1, 2)
			if tc.empty {
				page = teamChatPage(0)
			}
			resp["TeamChatMessages"] = strings.Replace(page, `"total":`, `"total":`, 1)
			resp["TeamChatMessages"] = strings.Replace(resp["TeamChatMessages"], `"items"`, readMarkJSON4490(deferred)+`,"items"`, 1)
			srv, calls := attnServer(t, resp)
			if tc.foreign {
				setTeamBindingServer(t, "http://other.invalid")
			} else {
				setTeamBindingServer(t, srv.URL)
			}
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append([]string{"team", "chat", "read", "--server", srv.URL}, tc.args...))
			if err := root.Execute(); err != nil {
				t.Fatalf("execute: %v", err)
			}
			marked := false
			for _, c := range *calls {
				marked = marked || c.Op == "MarkOwnTeamChatRead"
			}
			if marked != tc.marked {
				t.Errorf("mark call = %v, want %v", marked, tc.marked)
			}
			got := out.String()
			i := strings.Index(got, "read mark:")
			if i < 0 {
				t.Fatalf("no verdict line:\n%s", got)
			}
			line := got[i:]
			if !strings.Contains(line, tc.wantSay) {
				t.Errorf("line lacks %q:\n%s", tc.wantSay, line)
			}
			if strings.Contains(line, "mark-read") {
				t.Errorf("never advise marking by hand (it would mark skipped messages):\n%s", line)
			}
			if tc.marked == strings.Contains(line, "not moved") {
				t.Errorf("a read that will be marked must not say 'not moved' (and one that will not must):\n%s", line)
			}
		})
	}
}

// BLIND F3: a server older than both amalit-server#8458 and the acknowledgement
// suppression refuses readMark AND advanceReadState in one envelope; the bound
// read must still arrive, on the plain no-mark document.
func TestTeamChatReadAgainstAnOlderServerLackingBothFields4490(t *testing.T) {
	base := chatReadResponses()
	both := `{"errors":[{"message":"Unknown argument \"advanceReadState\" on field \"Query.teamChatMessages\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"readMark\" on type \"TeamChatMessagesPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	asked := &opCount4490{}
	got, err := teamChatMark4490(t, []string{"--since", "0"}, func(op string) string {
		asked.add(op)
		switch op {
		case "TeamChatMessages":
			return both
		case "TeamChatReadPageAttributedNoMark":
			return `{"errors":[{"message":"Unknown argument \"advanceReadState\" on field \"Query.teamChatMessages\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
		case "TeamChatReadPageNoMark":
			return base["TeamChatMessages"]
		}
		return teamChatStaged4490(op, base)
	})
	if err != nil {
		t.Fatalf("the read must arrive: %v", err)
	}
	if strings.Contains(got, "read mark") || !strings.Contains(got, "[2]") {
		t.Errorf("messages and no verdict expected:\n%s", got)
	}
	if asked.get("TeamChatReadPageNoMark") != 1 {
		t.Errorf("the plain no-mark document is the last stop: %v", asked.n)
	}
}

// BLIND F8: the thread read has its own documents and prints no verdict, and
// its --json readMark is null.
func TestTeamChatThreadReadPrintsNoVerdict4490(t *testing.T) {
	got, err := teamChatMark4490(t, []string{"--thread", "1", "--json"}, func(op string) string {
		if op == "TeamChatThread" {
			return teamChatPage(1, 2)
		}
		return teamChatStaged4490(op, chatReadResponses())
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if strings.Contains(got, "read mark") || !strings.Contains(got, `"readMark": null`) {
		t.Errorf("a thread read has no verdict (readMark null):\n%s", got)
	}
}
