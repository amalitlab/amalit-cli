package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4615 slice C: channel member add | rm | update (spec cor:dmo:090:00). Somebody else's row: the CLI decides
// nothing about who may; the server's refusals ride api.MapError, and a --dry-run sends no mutation.

func writeCount4615(c map[string]int) int {
	return c["AddChannelMember"] + c["RemoveChannelMember"] + c["UpdateChannelMember"]
}

func added4615() string {
	return `{"data":{"addChannelMember":` + mine4615 + `,"channel":` + chRef4615 + `}}}`
}

func vars4615(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("variables %q: %v", raw, err)
	}
	return v
}

func TestChannelMemberAddUserSendsOnlyWhatWasGiven4615(t *testing.T) {
	_, captured, err := run4615(t, func(string, int) string { return added4615() }, "member", "add", "room", "--user", "holger", "--json")
	if err != nil {
		t.Fatal(err)
	}
	v := vars4615(t, captured["AddChannelMember"])
	if v["channelRef"] != "room" || v["userRef"] != "holger" {
		t.Errorf("refs go through unexamined: %v", v)
	}
	for _, k := range []string{"workerRef", "canPost", "notify"} {
		if _, ok := v[k]; ok {
			t.Errorf("%s was not given, so it must be omitted (omitted = the server's default; null would differ): %v", k, v)
		}
	}
}

func TestChannelMemberAddWorkerAndTriState4615(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want any
	}{
		{[]string{"--can-post"}, true},
		{[]string{"--can-post=false"}, false},
	} {
		_, captured, err := run4615(t, func(string, int) string { return added4615() }, append([]string{"member", "add", "room", "--worker", "dara", "--notify", "none"}, tc.args...)...)
		if err != nil {
			t.Fatal(err)
		}
		v := vars4615(t, captured["AddChannelMember"])
		if v["workerRef"] != "dara" || v["canPost"] != tc.want || v["notify"] != "NONE" {
			t.Errorf("%v: %v", tc.args, v)
		}
		if _, ok := v["userRef"]; ok {
			t.Errorf("userRef must be omitted: %v", v)
		}
	}
}

func TestChannelMemberAddNeedsExactlyOneOfUserAndWorker4615(t *testing.T) {
	for _, args := range [][]string{
		{"member", "add", "room"},
		{"member", "add", "room", "--user", "a", "--worker", "b"},
		{"member", "add", "--user", "a"},
		{"member", "add", "room", "--user", ""},
		{"member", "add", "room", "--user", "", "--worker", "dara"},
		{"member", "add", "room", "--worker", "  "},
		{"member", "add", "room", "--user", "a", "--notify", "loud"},
	} {
		counts := map[string]int{}
		_, _, err := run4615(t, func(op string, n int) string { counts[op]++; return added4615() }, args...)
		if err == nil || exitCodeFor(err) != exitcode.Usage || writeCount4615(counts) != 0 || len(counts) != 0 {
			t.Errorf("%v: want usage (2) and no request at all (err %v, counts %v)", args, err, counts)
		}
	}
}

func TestChannelMemberAddPrintsTheRowWithItsID4615(t *testing.T) {
	out, _, err := run4615(t, func(string, int) string { return added4615() }, "member", "add", "room", "--user", "holger", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ID      string `json:"id"`
		Channel struct {
			ID string `json:"id"`
		} `json:"channel"`
		Member struct {
			Kind string `json:"kind"`
		} `json:"member"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || got.ID != "m1" || got.Channel.ID != "c1" || got.Member.Kind != "user" {
		t.Errorf("rm and update take the id, so add prints it: %v %s", e, out)
	}
	text, _, err := run4615(t, func(string, int) string { return added4615() }, "member", "add", "room", "--user", "holger")
	if err != nil || !strings.Contains(text, "m1") || !strings.Contains(text, "team") {
		t.Errorf("text names the member id and the Channel: %v %q", err, text)
	}
}

func TestChannelMemberAddNullAnswerIsAnError4615(t *testing.T) {
	out, _, err := run4615(t, func(string, int) string { return `{"data":{"addChannelMember":null}}` }, "member", "add", "room", "--user", "a")
	if err == nil || exitCodeFor(err) != exitcode.Error || strings.Contains(out, "added") {
		t.Errorf("a null answer must not print as an add: exit %v err %v out %q", exitCodeFor(err), err, out)
	}
	out, _, err = run4615(t, func(string, int) string { return `{"data":{"updateChannelMember":null}}` }, "member", "update", "m1", "--active")
	if err == nil || exitCodeFor(err) != exitcode.Error || strings.Contains(out, "updated") {
		t.Errorf("a null answer must not print as an update: exit %v err %v out %q", exitCodeFor(err), err, out)
	}
}

func TestChannelMemberWriteRefusalsKeepTheirExit4615(t *testing.T) {
	for code, want := range map[string]int{
		"CHANNEL_MEMBER_WRITE_REQUIRED": exitcode.Forbidden,
		"CHANNEL_MEMBER_PRIVATE_MEMORY": exitcode.Forbidden,
		"FORBIDDEN":                     exitcode.Forbidden,
		"CHANNEL_NOT_FOUND":             exitcode.NotFound,
		"NOT_CHANNEL_MEMBER":            exitcode.NotFound,
		"USER_NOT_FOUND":                exitcode.NotFound,
		"URN_NOT_QUALIFIED":             exitcode.Usage,
		"CHANNEL_MEMBER_PAUSED":         exitcode.Conflict,
		"CHANNEL_MEMBER_BUSY":           exitcode.Unavailable,
		"CHANNEL_MEMBER_RESTORE_RACE":   exitcode.Unavailable,
		"UNAUTHENTICATED":               exitcode.AuthRequired,
	} {
		for _, args := range [][]string{
			{"member", "add", "room", "--user", "a"},
			{"member", "rm", "m1", "--yes"},
			{"member", "update", "m1", "--active=false"},
		} {
			_, _, err := run4615(t, func(string, int) string {
				return `{"errors":[{"message":"no","extensions":{"code":"` + code + `"}}]}`
			}, args...)
			if err == nil || exitCodeFor(err) != want {
				t.Errorf("%s via %s: exit %v, want %d (err %v)", code, args[1], exitCodeFor(err), want, err)
			}
		}
	}
}

func TestChannelMemberRmNeedsYesOffATerminal4615(t *testing.T) {
	counts := map[string]int{}
	_, _, err := run4615(t, func(op string, n int) string { counts[op]++; return `{"data":{"removeChannelMember":true}}` }, "member", "rm", "m1")
	if err == nil || exitCodeFor(err) != exitcode.Usage || len(counts) != 0 {
		t.Errorf("want usage (2) and no request: exit %v err %v counts %v", exitCodeFor(err), err, counts)
	}
}

func TestChannelMemberRmYesSendsTheMemberID4615(t *testing.T) {
	out, captured, err := run4615(t, func(string, int) string { return `{"data":{"removeChannelMember":true}}` }, "member", "rm", "m1", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if v := vars4615(t, captured["RemoveChannelMember"]); v["memberId"] != "m1" || len(v) != 1 {
		t.Errorf("variables: %v", v)
	}
	var got map[string]any
	if e := json.Unmarshal([]byte(out), &got); e != nil || len(got) != 2 || got["ref"] != "m1" || got["status"] != "removed" {
		t.Errorf("%v %s", e, out)
	}
}

func TestChannelMemberRmFalseIsNotASuccess4615(t *testing.T) {
	out, _, err := run4615(t, func(string, int) string { return `{"data":{"removeChannelMember":false}}` }, "member", "rm", "m1", "--yes", "--json")
	if err == nil || exitCodeFor(err) != exitcode.NotFound || strings.Contains(out, "removed") {
		t.Errorf("exit %v err %v out %q: a false answer is exit 4, never a success", exitCodeFor(err), err, out)
	}
}

func TestChannelMemberUpdateTriState4615(t *testing.T) {
	upd := func() string { return `{"data":{"updateChannelMember":` + mine4615 + `,"channel":` + chRef4615 + `}}}` }
	for _, tc := range []struct {
		args []string
		want map[string]any
	}{
		{[]string{"--active=false"}, map[string]any{"memberId": "m1", "active": false}},
		{[]string{"--active"}, map[string]any{"memberId": "m1", "active": true}},
		{[]string{"--can-post=false", "--notify", "all"}, map[string]any{"memberId": "m1", "canPost": false, "notify": "ALL"}},
		{[]string{"--notify", "Mentions"}, map[string]any{"memberId": "m1", "notify": "MENTIONS"}},
	} {
		_, captured, err := run4615(t, func(string, int) string { return upd() }, append([]string{"member", "update", "m1"}, tc.args...)...)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		got := vars4615(t, captured["UpdateChannelMember"])
		if len(got) != len(tc.want) {
			t.Errorf("%v: only the flags given are sent (omitted = preserved): %v", tc.args, got)
		}
		for k, w := range tc.want {
			if got[k] != w {
				t.Errorf("%v: %s = %v, want %v (%v)", tc.args, k, got[k], w, got)
			}
		}
	}
}

func TestChannelMemberUpdateNeedsAFlagAndAMemberID4615(t *testing.T) {
	for _, args := range [][]string{
		{"member", "update", "m1"},
		{"member", "update", "--active=false"},
		{"member", "update", "m1", "--notify", "loud"},
		{"member", "update", "m1", "m2", "--active"},
	} {
		counts := map[string]int{}
		_, _, err := run4615(t, func(op string, n int) string { counts[op]++; return "{}" }, args...)
		if err == nil || exitCodeFor(err) != exitcode.Usage || len(counts) != 0 {
			t.Errorf("%v: want usage (2) and no request (err %v, counts %v)", args, err, counts)
		}
	}
}

func TestChannelMemberUpdatePrintsTheRow4615(t *testing.T) {
	out, _, err := run4615(t, func(string, int) string {
		return `{"data":{"updateChannelMember":` + other4615[:len(other4615)-1] + `,"channel":` + chRef4615 + `}}}`
	}, "member", "update", "m2", "--active=false", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if e := json.Unmarshal([]byte(out), &keys); e != nil {
		t.Fatal(e)
	}
	for _, k := range []string{"notify", "lastSeenSeq"} {
		if string(keys[k]) != "null" {
			t.Errorf("%s must be present and null on another person's row, got %q", k, keys[k])
		}
	}
	var got struct {
		ID          string  `json:"id"`
		Active      bool    `json:"active"`
		Notify      *string `json:"notify"`
		LastSeenSeq *int    `json:"lastSeenSeq"`
		Member      struct {
			Kind string `json:"kind"`
		} `json:"member"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || got.ID != "m2" || got.Active || got.Notify != nil || got.LastSeenSeq != nil || got.Member.Kind != "worker" {
		t.Errorf("another person's row keeps notify/lastSeenSeq null: %v %s", e, out)
	}
}

func TestChannelMemberWritesDryRunSendNothing4615(t *testing.T) {
	for _, tc := range []struct {
		args []string
		op   string
		want map[string]any
	}{
		{[]string{"member", "add", "room", "--user", "holger", "--can-post=false", "--notify", "none"}, "addChannelMember", map[string]any{"channelRef": "room", "userRef": "holger", "canPost": false, "notify": "NONE"}},
		{[]string{"member", "rm", "m1"}, "removeChannelMember", map[string]any{"memberId": "m1"}},
		{[]string{"member", "update", "m1", "--active=false"}, "updateChannelMember", map[string]any{"memberId": "m1", "active": false}},
	} {
		counts := map[string]int{}
		// The server would refuse; a dry run must not find that out by asking.
		out, _, err := run4615(t, func(op string, n int) string {
			counts[op]++
			return `{"errors":[{"message":"no","extensions":{"code":"CHANNEL_MEMBER_WRITE_REQUIRED"}}]}`
		}, append(tc.args, "--dry-run", "--json")...)
		if err != nil {
			t.Fatalf("%s: a dry run needs no --yes and exits 0: %v", tc.op, err)
		}
		if writeCount4615(counts) != 0 || len(counts) != 0 {
			t.Errorf("%s: a dry run sends no request at all: %v", tc.op, counts)
		}
		var got struct {
			DryRun    bool           `json:"dryRun"`
			Operation string         `json:"operation"`
			Variables map[string]any `json:"variables"`
		}
		if e := json.Unmarshal([]byte(out), &got); e != nil || !got.DryRun || got.Operation != tc.op || len(got.Variables) != len(tc.want) {
			t.Errorf("%s: %v %s", tc.op, e, out)
		}
		for k, w := range tc.want {
			if got.Variables[k] != w {
				t.Errorf("%s: variable %s = %v, want %v", tc.op, k, got.Variables[k], w)
			}
		}
	}
}

func TestChannelMemberDryRunStillRefusesBadUsage4615(t *testing.T) {
	counts := map[string]int{}
	_, _, err := run4615(t, func(op string, n int) string { counts[op]++; return "{}" }, "member", "add", "room", "--dry-run")
	if err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Errorf("a dry run that would be refused as usage is refused as usage, not shown: %v", err)
	}
	_, _, err = run4615(t, func(op string, n int) string { counts[op]++; return "{}" }, "member", "update", "m1", "--dry-run")
	if err == nil || exitCodeFor(err) != exitcode.Usage || len(counts) != 0 {
		t.Errorf("update with no flag under --dry-run: %v %v", err, counts)
	}
}

// A write that went out is never reported as a failure because the answer had no Channel (BLIND P2-1).
func TestChannelMemberWriteWithoutItsChannelStillReportsTheRow4615(t *testing.T) {
	for _, tc := range []struct {
		op, key string
		args    []string
	}{
		{"AddChannelMember", "addChannelMember", []string{"member", "add", "room", "--user", "holger"}},
		{"UpdateChannelMember", "updateChannelMember", []string{"member", "update", "m1", "--active=false"}},
	} {
		resp := func(string, int) string { return `{"data":{"` + tc.key + `":` + mine4615 + `,"channel":null}}}` }
		out, _, err := run4615(t, resp, append(append([]string{}, tc.args...), "--json")...)
		if err != nil {
			t.Fatalf("%s: the write was accepted, so exit 0: %v", tc.op, err)
		}
		var got struct {
			ID         string          `json:"id"`
			Channel    json.RawMessage `json:"channel"`
			Unreadable bool            `json:"channelUnreadable"`
		}
		if e := json.Unmarshal([]byte(out), &got); e != nil || got.ID != "m1" || string(got.Channel) != "null" || !got.Unreadable {
			t.Errorf("%s: the row keeps its id and says the Channel is not shown: %v %s", tc.op, e, out)
		}
		text, _, err := run4615(t, resp, tc.args...)
		if err != nil || !strings.Contains(text, "m1") || !strings.Contains(text, "not shown") {
			t.Errorf("%s text: %v %q", tc.op, err, text)
		}
	}
}

// Text carries every field --json carries (gate condition 8; BLIND P2-3).
func TestChannelMemberWriteTextCarriesTheJSONFields4615(t *testing.T) {
	text, _, err := run4615(t, func(string, int) string { return added4615() }, "member", "add", "room", "--user", "holger")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"m1", "c1", "team", "hrn:node:acme.com:team-shared:chats:team", "Holger", "user", "mentions", "7", "2026-12-01T00:00:00Z", "active", "can post", "notify", "last seen", "created"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q: %s", want, text)
		}
	}
}

func TestChannelMemberTextShowsPausedAndCannotPost4615(t *testing.T) {
	paused := strings.Replace(strings.Replace(mine4615, `"active":true`, `"active":false`, 1), `"canPost":true`, `"canPost":false`, 1)
	text, _, err := run4615(t, func(string, int) string {
		return `{"data":{"updateChannelMember":` + paused + `,"channel":` + chRef4615 + `}}}`
	}, "member", "update", "m1", "--active=false")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Join(strings.Fields(text), " ")
	if !strings.Contains(fields, "active no") || !strings.Contains(fields, "can post no") {
		t.Errorf("a paused member that cannot post says so in the table: %q", text)
	}
}

// A control character in a name or an id must not reach the terminal (SafeCell).
func TestChannelMemberTextIsTerminalSafe4615(t *testing.T) {
	evil := strings.Replace(mine4615, `"displayName":"Holger"`, `"displayName":"Hol\u001b[31mger"`, 1)
	text, _, err := run4615(t, func(string, int) string {
		return `{"data":{"addChannelMember":` + evil + `,"channel":` + chRef4615 + `}}}`
	}, "member", "add", "room", "--user", "holger")
	if err != nil || strings.ContainsRune(text, 0x1b) {
		t.Errorf("escape in output: %v %q", err, text)
	}
}

// A blank positional (an unset variable) is usage, and nothing is sent, under --dry-run too (BLIND P3-4).
func TestChannelMemberBlankPositionalsAreUsage4615(t *testing.T) {
	for _, args := range [][]string{
		{"member", "add", "", "--user", "a"},
		{"member", "add", "  ", "--user", "a", "--dry-run"},
		{"member", "rm", "", "--yes"},
		{"member", "rm", "", "--dry-run"},
		{"member", "update", "", "--active"},
		{"member", "update", "", "--active", "--dry-run"},
	} {
		counts := map[string]int{}
		_, _, err := run4615(t, func(op string, n int) string { counts[op]++; return "{}" }, args...)
		if err == nil || exitCodeFor(err) != exitcode.Usage || len(counts) != 0 {
			t.Errorf("%q: want usage (2) and no request (err %v, counts %v)", args, err, counts)
		}
	}
}

// What --dry-run prints is what the real call sends (BLIND P3-6).
func TestChannelMemberDryRunMatchesTheRealRequest4615(t *testing.T) {
	upd := `{"data":{"updateChannelMember":` + mine4615 + `,"channel":` + chRef4615 + `}}}`
	for _, tc := range []struct {
		op, key string
		args    []string
		resp    string
	}{
		{"AddChannelMember", "addChannelMember", []string{"member", "add", "room", "--worker", "dara", "--can-post=false", "--notify", "all"}, added4615()},
		{"AddChannelMember", "addChannelMember", []string{"member", "add", "room", "--user", "holger"}, added4615()},
		{"UpdateChannelMember", "updateChannelMember", []string{"member", "update", "m1", "--active=false", "--notify", "none"}, upd},
		{"RemoveChannelMember", "removeChannelMember", []string{"member", "rm", "m1", "--yes"}, `{"data":{"removeChannelMember":true}}`},
	} {
		_, captured, err := run4615(t, func(string, int) string { return tc.resp }, tc.args...)
		if err != nil {
			t.Fatal(err)
		}
		real := vars4615(t, captured[tc.op])
		dry, _, err := run4615(t, func(string, int) string { return "{}" }, append(append([]string{}, tc.args...), "--dry-run", "--json")...)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Variables map[string]any `json:"variables"`
		}
		if e := json.Unmarshal([]byte(dry), &got); e != nil || len(got.Variables) != len(real) {
			t.Errorf("%s: dry-run variables %v differ from the request %v (%v)", tc.op, got.Variables, real, e)
		}
		for k, v := range real {
			if got.Variables[k] != v {
				t.Errorf("%s: %s dry-run %v, request %v", tc.op, k, got.Variables[k], v)
			}
		}
	}
}

func TestChannelMemberRmFalseMessageIsPlain4615(t *testing.T) {
	_, _, err := run4615(t, func(string, int) string { return `{"data":{"removeChannelMember":false}}` }, "member", "rm", "m1", "--yes")
	if err == nil || !strings.Contains(err.Error(), "reported that nothing was removed") {
		t.Errorf("%v", err)
	}
}
