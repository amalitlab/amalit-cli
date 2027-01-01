package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4770: the review follow-ups of #4766 (channel member write commands). Items 1 to 5 and 7 are pins; item 6 is the
// optional --channel check.

// Item 1: `member rm` and `leave` print an explicit DTO; the JSON is byte for byte what the map printed (a golden captured on
// main before the change: keys sorted, indented by two, a trailing newline).
func TestChannelMemberRmAndLeaveJSONAreByteStable4770(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		resp string
		want string
	}{
		{"member rm", []string{"member", "rm", "m1", "--yes", "--json"}, `{"data":{"removeChannelMember":true}}`, "{\n  \"ref\": \"m1\",\n  \"status\": \"removed\"\n}\n"},
		{"leave", []string{"leave", "room", "--yes", "--json"}, `{"data":{"leaveChannel":true}}`, "{\n  \"ref\": \"room\",\n  \"status\": \"left\"\n}\n"},
	} {
		out, _, err := run4615(t, func(string, int) string { return tc.resp }, tc.args...)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if out != tc.want {
			t.Errorf("%s: JSON = %q, want %q", tc.name, out, tc.want)
		}
	}
}

// Item 2: the dry run of `update --can-post` names canPost, both ways; a mutant that drops it from the variables is red.
func TestChannelMemberUpdateDryRunCarriesCanPost4770(t *testing.T) {
	for _, tc := range []struct {
		flag string
		want bool
	}{{"--can-post", true}, {"--can-post=false", false}} {
		out, _, err := run4615(t, func(string, int) string { return `{"errors":[{"message":"no"}]}` }, "member", "update", "m1", tc.flag, "--dry-run", "--json")
		if err != nil {
			t.Fatalf("%s: %v", tc.flag, err)
		}
		var got struct {
			Operation string         `json:"operation"`
			Variables map[string]any `json:"variables"`
		}
		if e := json.Unmarshal([]byte(out), &got); e != nil || got.Operation != "updateChannelMember" {
			t.Fatalf("%s: %v %s", tc.flag, e, out)
		}
		if v, ok := got.Variables["canPost"]; !ok || v != tc.want || len(got.Variables) != 2 {
			t.Errorf("%s: variables = %v, want memberId and canPost=%v only", tc.flag, got.Variables, tc.want)
		}
	}
}

// Item 4: an escape sequence in the Channel name and in createdAt is not printed raw; dropping SafeCell on either cell is red.
func TestChannelMemberWriteTextScrubsChannelNameAndCreatedAt4770(t *testing.T) {
	esc := `\u001b[31m`
	for _, tc := range []struct {
		what string
		resp string
	}{
		{"the Channel name", `{"data":{"addChannelMember":` + mine4615 + `,"channel":{"id":"c1","name":"te` + esc + `am","chatRootUrn":null}}}}`},
		{"createdAt", `{"data":{"addChannelMember":` + strings.Replace(mine4615, `"2026-12-01T00:00:00Z"`, `"2026-12-01`+esc+`"`, 1) + `,"channel":` + chRef4615 + `}}}`},
	} {
		if !strings.Contains(tc.resp, esc) {
			t.Fatalf("%s: the fixture did not take the escape, the test would pass vacuously", tc.what)
		}
		text, _, err := run4615(t, func(string, int) string { return tc.resp }, "member", "add", "room", "--user", "holger")
		if err != nil {
			t.Fatalf("%s: %v", tc.what, err)
		}
		if strings.ContainsRune(text, 0x1b) {
			t.Errorf("%s: a raw escape reached the terminal: %q", tc.what, text)
		}
		// The visible part is printed, not dropped.
		if want := map[string]string{"the Channel name": "te", "createdAt": "2026-12-01"}[tc.what]; !strings.Contains(text, want) {
			t.Errorf("%s: the visible part %q is missing: %q", tc.what, want, text)
		}
	}
}

// Item 5: the server's answer for a member id it does not know is NOT_FOUND ("No match for memberId."): exit 4 on rm and
// update, read from the server's source (resolvers.channelMembers.ts memberNotFound), the code and not only its text.
func TestChannelMemberUnknownMemberIDIsNotFoundExit44770(t *testing.T) {
	for _, args := range [][]string{
		{"member", "rm", "nope", "--yes"},
		{"member", "update", "nope", "--active=false"},
	} {
		_, _, err := run4615(t, func(string, int) string {
			return `{"errors":[{"message":"No match for memberId.","extensions":{"code":"NOT_FOUND"}}]}`
		}, args...)
		if err == nil || exitCodeFor(err) != exitcode.NotFound {
			t.Errorf("%s: want exit 4, got %d: %v", args[1], exitCodeFor(err), err)
		}
	}
}

// Item 7: a write the server answers without its Channel is not a reachable case against a real server (#9905: an unreadable
// Channel is the same not-found, before anything is written), so it is no longer a successful row with channelUnreadable:
// it is an error that names the member id.
func TestChannelMemberWriteWithoutItsChannelIsAnError4770(t *testing.T) {
	for _, tc := range []struct {
		key  string
		args []string
	}{
		{"addChannelMember", []string{"member", "add", "room", "--user", "holger"}},
		{"updateChannelMember", []string{"member", "update", "m1", "--active=false"}},
	} {
		out, _, err := run4615(t, func(string, int) string { return `{"data":{"` + tc.key + `":` + mine4615 + `,"channel":null}}}` }, append(tc.args, "--json")...)
		if err == nil || exitCodeFor(err) != exitcode.Error || !strings.Contains(err.Error(), "m1") {
			t.Errorf("%s: want exit 1 naming member m1, got %d: %v", tc.key, exitCodeFor(err), err)
		}
		if strings.Contains(out, "channelUnreadable") {
			t.Errorf("%s: the channelUnreadable field is gone: %s", tc.key, out)
		}
	}
}

// ---- Item 6: the optional, advisory --channel check on `member rm` and `member update` ----

func membersOf4770(rows string, end string, more bool) string {
	return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":` + page4615(rows, end, more) + `}}}`
}

func row4770(id string) string {
	return strings.Replace(member4615, `"id":"m1"`, `"id":"`+id+`"`, 1)
}

// respond4770 answers the members read from pages (by request number) and every write as accepted.
func respond4770(pages ...string) func(string, int) string {
	return func(op string, n int) string {
		switch op {
		case "ChannelMembers":
			if n > len(pages) {
				n = len(pages)
			}
			return pages[n-1]
		case "RemoveChannelMember":
			return `{"data":{"removeChannelMember":true}}`
		case "UpdateChannelMember":
			return `{"data":{"updateChannelMember":` + mine4615 + `,"channel":` + chRef4615 + `}}}`
		}
		return `{"errors":[{"message":"unexpected ` + op + `"}]}`
	}
}

var writes4770 = []struct {
	name string
	args []string
	op   string
}{
	{"member rm", []string{"member", "rm", "m1", "--yes"}, "RemoveChannelMember"},
	{"member update", []string{"member", "update", "m1", "--active=false"}, "UpdateChannelMember"},
}

// Without the flag nothing changes: the members are never read.
func TestChannelMemberWritesWithoutChannelFlagNeverReadMembers4770(t *testing.T) {
	for _, w := range writes4770 {
		r := run4755(t, respond4770(membersOf4770(row4770("zz"), "", false)), w.args...)
		if r.err != nil || r.requests["ChannelMembers"] != 0 || r.requests[w.op] != 1 {
			t.Errorf("%s: err=%v requests=%v", w.name, r.err, r.requests)
		}
	}
}

// With it, an id that is in that Channel goes on to the write, after the read.
func TestChannelMemberWritesWithChannelFlagGoOnWhenTheIDIsListed4770(t *testing.T) {
	for _, w := range writes4770 {
		r := run4755(t, respond4770(membersOf4770(row4770("m9")+","+row4770("m1"), "", false)), append(append([]string{}, w.args...), "--channel", "room")...)
		if r.err != nil || r.requests["ChannelMembers"] != 1 || r.requests[w.op] != 1 {
			t.Errorf("%s: err=%v requests=%v", w.name, r.err, r.requests)
		}
	}
}

// An id not in that Channel is refused, exit 4, and nothing is written.
func TestChannelMemberWritesRefuseAnIDThatIsNotInTheChannel4770(t *testing.T) {
	for _, w := range writes4770 {
		r := run4755(t, respond4770(membersOf4770(row4770("m9"), "", false)), append(append([]string{}, w.args...), "--channel", "room")...)
		if r.err == nil || exitCodeFor(r.err) != exitcode.NotFound {
			t.Fatalf("%s: want exit 4, got %d: %v", w.name, exitCodeFor(r.err), r.err)
		}
		if r.requests[w.op] != 0 {
			t.Errorf("%s: the write was sent: %v", w.name, r.requests)
		}
		if msg := r.err.Error(); !strings.Contains(msg, "m1") || !strings.Contains(msg, "nothing was changed") {
			t.Errorf("%s: the refusal must name the id and say nothing was changed: %v", w.name, r.err)
		}
	}
}

// The members are read to exhaustion: an id on the second page, after a first page that holds others (and a short page),
// is found; the check never stops at a short page.
func TestChannelMemberWritesCheckReadsEveryPage4770(t *testing.T) {
	for _, w := range writes4770 {
		r := run4755(t, respond4770(
			membersOf4770(row4770("m9"), "cur1", true),
			membersOf4770(row4770("m8")+","+row4770("m1"), "", false),
		), append(append([]string{}, w.args...), "--channel", "room")...)
		if r.err != nil || r.requests["ChannelMembers"] != 2 || r.requests[w.op] != 1 {
			t.Errorf("%s: err=%v requests=%v", w.name, r.err, r.requests)
		}
	}
}

// A read that fails is reported as it is, and nothing is written.
func TestChannelMemberWritesCheckReadFailureIsReportedAndWritesNothing4770(t *testing.T) {
	for _, w := range writes4770 {
		resp := func(op string, _ int) string {
			if op == "ChannelMembers" {
				return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":null}},"errors":[{"message":"closed","extensions":{"code":"SESSION_EXPIRED"}}]}`
			}
			return respond4770()(op, 1)
		}
		r := run4755(t, resp, append(append([]string{}, w.args...), "--channel", "room")...)
		if r.err == nil || exitCodeFor(r.err) != exitcode.AuthRequired {
			t.Fatalf("%s: want exit 3 (the read's own error), got %d: %v", w.name, exitCodeFor(r.err), r.err)
		}
		if r.requests[w.op] != 0 {
			t.Errorf("%s: the write was sent after a failed check: %v", w.name, r.requests)
		}
	}
}

// A Channel the server does not resolve, a null member list with no error, and a cursor that does not advance all stop
// the write.
func TestChannelMemberWritesCheckOtherFailuresWriteNothing4770(t *testing.T) {
	cases := map[string]struct {
		page string
		code int
	}{
		"no such Channel":         {`{"data":{"channel":null}}`, exitcode.NotFound},
		"null list, no error":     {`{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":null}}}`, exitcode.Error},
		"cursor that never moves": {membersOf4770(row4770("m9"), "same", true), exitcode.Error},
	}
	for name, c := range cases {
		for _, w := range writes4770 {
			r := run4755(t, respond4770(c.page), append(append([]string{}, w.args...), "--channel", "room")...)
			if r.err == nil || exitCodeFor(r.err) != c.code {
				t.Errorf("%s / %s: want exit %d, got %d: %v", name, w.name, c.code, exitCodeFor(r.err), r.err)
			}
			if r.requests[w.op] != 0 {
				t.Errorf("%s / %s: the write was sent: %v", name, w.name, r.requests)
			}
		}
	}
}

// --dry-run still runs the check: an unlisted id is refused, a listed one prints the dry run; neither writes.
func TestChannelMemberDryRunStillRunsTheChannelCheck4770(t *testing.T) {
	for _, w := range writes4770 {
		args := append(append([]string{}, w.args...), "--channel", "room", "--dry-run")
		refused := run4755(t, respond4770(membersOf4770(row4770("m9"), "", false)), args...)
		if refused.err == nil || exitCodeFor(refused.err) != exitcode.NotFound || refused.requests["ChannelMembers"] != 1 || refused.requests[w.op] != 0 {
			t.Errorf("%s: unlisted id under --dry-run: err=%v requests=%v", w.name, refused.err, refused.requests)
		}
		ok := run4755(t, respond4770(membersOf4770(row4770("m1"), "", false)), append(args, "--json")...)
		if ok.err != nil || ok.requests["ChannelMembers"] != 1 || ok.requests[w.op] != 0 || !strings.Contains(ok.out, `"dryRun": true`) {
			t.Errorf("%s: listed id under --dry-run: err=%v requests=%v out=%s", w.name, ok.err, ok.requests, ok.out)
		}
	}
}

// A blank --channel (an unset variable) is usage, before anything is sent.
func TestChannelMemberWritesBlankChannelFlagIsUsage4770(t *testing.T) {
	for _, w := range writes4770 {
		r := run4755(t, respond4770(membersOf4770(row4770("m1"), "", false)), append(append([]string{}, w.args...), "--channel", "")...)
		if r.err == nil || exitCodeFor(r.err) != exitcode.Usage || len(r.requests) != 0 {
			t.Errorf("%s: want exit 2 with nothing sent: err=%v requests=%v", w.name, r.err, r.requests)
		}
	}
}
