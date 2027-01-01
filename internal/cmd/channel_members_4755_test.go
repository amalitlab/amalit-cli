package cmd

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4755: P3 follow-ups of #4754 (channel membership reads). Output wording and tests; the one --json addition is additive
// ("skipped" on mine and member list, "unreadable" on membership, each present only when it applies; kind may now be "unknown").

type run4755Result struct {
	out, errOut string
	requests    map[string]int
	err         error
}

// run4755 is run4615 that also returns stderr and the number of requests per operation.
func run4755(t *testing.T, respond func(op string, n int) string, args ...string) run4755Result {
	t.Helper()
	var mu sync.Mutex
	counts := map[string]int{}
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		mu.Lock()
		counts[op]++
		n := counts[op]
		mu.Unlock()
		return respond(op, n)
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"channel"}, args...), "--server", gql.URL))
	err := root.Execute()
	mu.Lock()
	defer mu.Unlock()
	cp := map[string]int{}
	for k, v := range counts {
		cp[k] = v
	}
	return run4755Result{out: out.String(), errOut: f.IOStreams.ErrOut.(*strings.Builder).String(), requests: cp, err: err}
}

const (
	// A membership row that names neither a person nor a Worker.
	neither4755 = `{"id":"m9","active":true,"canPost":false,"createdAt":"2026-12-03T00:00:00Z","notify":null,"lastSeenSeq":null,"user":null,"worker":null}`
)

func memberListPage4755(items string) string {
	return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":` + page4615(items, "", false) + `}}}`
}

// Item 1: a row with neither user nor worker is kind "unknown", in --json and in the text table.
func TestChannelMemberListUnknownShapeIsKindUnknown4755(t *testing.T) {
	respond := func(string, int) string { return memberListPage4755(neither4755) }
	r := run4755(t, respond, "member", "list", "room", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var got struct {
		Members []struct {
			Member struct {
				Kind string `json:"kind"`
			} `json:"member"`
		} `json:"members"`
	}
	if e := json.Unmarshal([]byte(r.out), &got); e != nil || len(got.Members) != 1 || got.Members[0].Member.Kind != "unknown" {
		t.Fatalf("want kind unknown: %v %s", e, r.out)
	}
	if text := run4755(t, respond, "member", "list", "room"); !strings.Contains(text.out, "unknown") {
		t.Errorf("the KIND cell must say unknown, not stay blank: %q", text.out)
	}
}

// Item 2 and 6: a null Channel on a membership, and a null element in items, are counted and noted, never skipped silently.
func TestChannelMineCountsAndNotesRowsLeftOut4755(t *testing.T) {
	good := mine4615 + `,"channel":` + chRef4615 + `}`
	noChannel := mine4615 + `,"channel":null}`
	respond := func(string, int) string {
		return `{"data":{"myChannels":` + page4615(good+",null,"+noChannel, "", false) + `}}`
	}
	r := run4755(t, respond, "mine", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var got struct {
		Memberships []map[string]any `json:"memberships"`
		Skipped     int              `json:"skipped"`
	}
	if e := json.Unmarshal([]byte(r.out), &got); e != nil || len(got.Memberships) != 1 || got.Skipped != 2 {
		t.Fatalf("want 1 row and skipped 2: %v %s", e, r.out)
	}
	if !strings.Contains(r.errOut, "2 membership(s) left out") {
		t.Errorf("the note must name the count: %q", r.errOut)
	}
	// Nothing left out: no field, no note (the old shape, byte for byte).
	clean := run4755(t, func(string, int) string { return `{"data":{"myChannels":` + page4615(good, "", false) + `}}` }, "mine", "--json")
	if strings.Contains(clean.out, "skipped") || clean.errOut != "" {
		t.Errorf("nothing was left out, so nothing is added: out=%s err=%q", clean.out, clean.errOut)
	}
}

func TestChannelMemberListCountsAndNotesNullItems4755(t *testing.T) {
	r := run4755(t, func(string, int) string { return memberListPage4755(member4615 + ",null,null") }, "member", "list", "room", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var got struct {
		Members []map[string]any `json:"members"`
		Skipped int              `json:"skipped"`
	}
	if e := json.Unmarshal([]byte(r.out), &got); e != nil || len(got.Members) != 1 || got.Skipped != 2 {
		t.Fatalf("want 1 member and skipped 2: %v %s", e, r.out)
	}
	if !strings.Contains(r.errOut, "2 empty member row(s) left out") {
		t.Errorf("the note must name the count: %q", r.errOut)
	}
}

// Item 2: `membership` does not read a membership that came back without its Channel as "not a member".
func TestChannelMembershipWithoutItsChannelIsNotNotAMember4755(t *testing.T) {
	respond := func(string, int) string { return `{"data":{"myChannelMembership":` + mine4615 + `,"channel":null}}}` }
	r := run4755(t, respond, "membership", "room", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var got map[string]any
	if e := json.Unmarshal([]byte(r.out), &got); e != nil || got["member"] != false || got["unreadable"] != true {
		t.Fatalf("want member false and unreadable true: %v %s", e, r.out)
	}
	text := run4755(t, respond, "membership", "room")
	if !strings.Contains(text.out, "without its Channel") || (strings.Contains(text.out, "not a member") && !strings.Contains(text.out, "not the same as not being a member")) {
		t.Errorf("the text must not read it as not a member: %q", text.out)
	}
}

// Item 3: the member list's ID column is the membership id, and says so; membership with an unresolvable ref is exit 4.
func TestChannelMemberListLabelsTheMembershipIDColumn4755(t *testing.T) {
	r := run4755(t, func(string, int) string { return memberListPage4755(member4615) }, "member", "list", "room")
	if r.err != nil || !strings.Contains(r.out, "MEMBERSHIP ID") || !strings.Contains(r.out, "m1") {
		t.Errorf("err=%v out=%q", r.err, r.out)
	}
}

// Items 3 and 7: an unresolvable ref is exit 4 with ONE wording, in membership and member list.
func TestChannelUnknownRefIsExit4WithOneWording4755(t *testing.T) {
	notFound := `{"errors":[{"message":"Channel not found","extensions":{"code":"CHANNEL_NOT_FOUND"}}]}`
	m := run4755(t, func(string, int) string { return notFound }, "membership", "nope-ref")
	l := run4755(t, func(string, int) string { return `{"data":{"channel":null}}` }, "member", "list", "nope-ref")
	for name, r := range map[string]run4755Result{"membership": m, "member list": l} {
		if r.err == nil || exitCodeFor(r.err) != exitcode.NotFound {
			t.Fatalf("%s: want exit 4, got %d: %v", name, exitCodeFor(r.err), r.err)
		}
		if strings.Contains(r.err.Error(), "nope-ref") {
			t.Errorf("%s echoes the ref: %v", name, r.err)
		}
	}
	if m.err.Error() != l.err.Error() {
		t.Errorf("one wording expected:\n membership: %v\n member list: %v", m.err, l.err)
	}
}

// Items 4 and 5: the cursor refusal fits `mine` too, and the same-cursor guard is pinned ALONE: it stops at the second request,
// long before the page bound.
func TestChannelSameCursorStopsAtTheSecondRequest4755(t *testing.T) {
	row := mine4615 + `,"channel":` + chRef4615 + `}`
	cases := map[string]struct {
		args    []string
		op      string
		respond func(string, int) string
	}{
		"member list": {[]string{"member", "list", "room"}, "ChannelMembers", func(string, int) string {
			return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":` + page4615(member4615, "same", true) + `}}}`
		}},
		"mine": {[]string{"mine"}, "MyChannels", func(string, int) string {
			return `{"data":{"myChannels":` + page4615(row, "same", true) + `}}`
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := run4755(t, c.respond, c.args...)
			if r.err == nil || exitCodeFor(r.err) != exitcode.Error {
				t.Fatalf("a cursor that does not advance must be exit 1: %d %v", exitCodeFor(r.err), r.err)
			}
			if r.requests[c.op] != 2 {
				t.Errorf("want exactly 2 requests (the first page, then the repeated cursor), got %d", r.requests[c.op])
			}
			if strings.Contains(r.err.Error(), "more members follow") || !strings.Contains(r.err.Error(), "more rows follow") {
				t.Errorf("the wording must fit both commands: %v", r.err)
			}
		})
	}
}

// Item 8: the help says a Channel whose host is sealed is dropped by the server's filter.
func TestChannelMineHelpSaysASealedHostIsFilteredOut4755(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"channel", "mine", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if h := out.String() + f.IOStreams.ErrOut.(*strings.Builder).String(); !strings.Contains(h, "sealed") || !strings.Contains(h, "server's filter") {
		t.Errorf("help must carry the sealed-host line: %s", h)
	}
}
