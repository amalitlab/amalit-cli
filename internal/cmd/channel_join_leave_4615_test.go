package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4615 slice B: channel join, channel leave (spec cor:dmo:090:00). The CLI decides nothing about who may
// join; the server's refusals ride api.MapError.

func joined4615() string {
	return `{"data":{"joinChannel":` + mine4615 + `,"channel":` + chRef4615 + `}}}`
}

// mutations counts the requests made for the two write operations.
func mutationCount4615(counts map[string]int) int {
	return counts["JoinChannel"] + counts["LeaveChannel"]
}

func TestChannelJoinSendsTheRefAsTyped4615(t *testing.T) {
	out, captured, err := run4615(t, func(string, int) string { return joined4615() }, "join", "hrn:node:acme.com:team-shared:chats:team", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(captured["JoinChannel"]), `"channelRef":"hrn:node:acme.com:team-shared:chats:team"`) {
		t.Errorf("the ref is passed through unexamined: %s", captured["JoinChannel"])
	}
	var got struct {
		ID      string `json:"id"`
		Active  bool   `json:"active"`
		CanPost bool   `json:"canPost"`
		Notify  string `json:"notify"`
		Channel struct {
			ID      string  `json:"id"`
			Address *string `json:"address"`
		} `json:"channel"`
		Member struct {
			Kind string `json:"kind"`
		} `json:"member"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || got.ID != "m1" || !got.Active || got.Channel.ID != "c1" || got.Channel.Address == nil || got.Member.Kind != "user" || got.Notify != "MENTIONS" {
		t.Errorf("join prints the row it made, with its id (leave and member rm take it): %v %s", e, out)
	}
}

func TestChannelJoinTextNamesTheChannelAndMemberID4615(t *testing.T) {
	text, _, err := run4615(t, func(string, int) string { return joined4615() }, "join", "room")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "team") || !strings.Contains(text, "m1") {
		t.Errorf("text: %q", text)
	}
}

func TestChannelJoinWithoutAnAnswerRowFails4615(t *testing.T) {
	// A row with no Channel is not a join we can report.
	_, _, err := run4615(t, func(string, int) string { return `{"data":{"joinChannel":` + member4615 + `,"channel":null}}` }, "join", "room")
	if err == nil {
		t.Error("an answer without its Channel must not print as a success")
	}
}

func TestChannelJoinRefusalsKeepTheirExit4615(t *testing.T) {
	for code, want := range map[string]int{
		"CHANNEL_MEMBER_WRITE_REQUIRED":     exitcode.Forbidden,
		"CHANNEL_MEMBER_PRIVATE_MEMORY":     exitcode.Forbidden,
		"CHANNEL_MEMBER_WORKER_CANNOT_JOIN": exitcode.Forbidden,
		"CHANNEL_NOT_FOUND":                 exitcode.NotFound,
		"CHANNEL_MEMBER_BUSY":               exitcode.Unavailable,
		"CHANNEL_MEMBER_RESTORE_RACE":       exitcode.Unavailable,
		"UNAUTHENTICATED":                   exitcode.AuthRequired,
	} {
		_, _, err := run4615(t, func(string, int) string {
			return `{"errors":[{"message":"no","extensions":{"code":"` + code + `"}}]}`
		}, "join", "room")
		if err == nil || exitCodeFor(err) != want {
			t.Errorf("%s: exit %v, want %d (err %v)", code, exitCodeFor(err), want, err)
		}
	}
}

func TestChannelJoinDryRunSendsNoMutation4615(t *testing.T) {
	counts := map[string]int{}
	// The server would refuse the join; a dry run must not find that out by asking.
	out, _, err := run4615(t, func(op string, n int) string {
		counts[op]++
		return `{"errors":[{"message":"no","extensions":{"code":"CHANNEL_MEMBER_WRITE_REQUIRED"}}]}`
	}, "join", "room", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("a dry run exits 0: %v", err)
	}
	if mutationCount4615(counts) != 0 {
		t.Errorf("a dry run sends no mutation: %v", counts)
	}
	var got struct {
		DryRun    bool           `json:"dryRun"`
		Operation string         `json:"operation"`
		Variables map[string]any `json:"variables"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || !got.DryRun || got.Operation != "joinChannel" || got.Variables["channelRef"] != "room" {
		t.Errorf("it prints the operation and variables it would send: %v %s", e, out)
	}
}

func TestChannelLeaveNeedsYesOffATerminal4615(t *testing.T) {
	counts := map[string]int{}
	_, _, err := run4615(t, func(op string, n int) string {
		counts[op]++
		return `{"data":{"leaveChannel":true}}`
	}, "leave", "room")
	if err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Errorf("exit %v, err %v: want usage (2)", exitCodeFor(err), err)
	}
	if mutationCount4615(counts) != 0 {
		t.Errorf("a refused leave makes no request: %v", counts)
	}
}

func TestChannelLeaveYes4615(t *testing.T) {
	out, captured, err := run4615(t, func(string, int) string { return `{"data":{"leaveChannel":true}}` }, "leave", "room", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(captured["LeaveChannel"]), `"channelRef":"room"`) {
		t.Errorf("variables: %s", captured["LeaveChannel"])
	}
	var got map[string]any
	if e := json.Unmarshal([]byte(out), &got); e != nil || len(got) != 2 || got["ref"] != "room" || got["status"] != "left" {
		t.Errorf("%v %s", e, out)
	}
}

func TestChannelLeaveFalseIsNotASuccess4615(t *testing.T) {
	// Same lesson as channel rm: a false boolean is "nothing happened", never a quiet exit 0.
	out, _, err := run4615(t, func(string, int) string { return `{"data":{"leaveChannel":false}}` }, "leave", "room", "--yes", "--json")
	if err == nil || exitCodeFor(err) != exitcode.NotFound {
		t.Errorf("exit %v, err %v: want not found (4)", exitCodeFor(err), err)
	}
	if strings.Contains(out, "left") {
		t.Errorf("printed a success: %q", out)
	}
}

func TestChannelLeaveNotAMemberKeepsItsExit4615(t *testing.T) {
	_, _, err := run4615(t, func(string, int) string {
		return `{"errors":[{"message":"no","extensions":{"code":"NOT_CHANNEL_MEMBER"}}]}`
	}, "leave", "room", "--yes")
	if err == nil || exitCodeFor(err) != exitcode.NotFound {
		t.Errorf("exit %v, err %v", exitCodeFor(err), err)
	}
}

func TestChannelLeaveDryRunNeedsNoConfirmationAndSendsNothing4615(t *testing.T) {
	counts := map[string]int{}
	out, _, err := run4615(t, func(op string, n int) string {
		counts[op]++
		return `{"errors":[{"message":"no","extensions":{"code":"NOT_CHANNEL_MEMBER"}}]}`
	}, "leave", "room", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("a dry run needs no --yes and exits 0: %v", err)
	}
	if mutationCount4615(counts) != 0 {
		t.Errorf("a dry run sends no mutation: %v", counts)
	}
	var got struct {
		DryRun    bool           `json:"dryRun"`
		Operation string         `json:"operation"`
		Variables map[string]any `json:"variables"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || !got.DryRun || got.Operation != "leaveChannel" || got.Variables["channelRef"] != "room" {
		t.Errorf("%v %s", e, out)
	}
}

func TestChannelJoinLeaveTakeExactlyOneRef4615(t *testing.T) {
	for _, args := range [][]string{{"join"}, {"join", "a", "b"}, {"leave"}, {"leave", "a", "b", "--yes"}} {
		counts := map[string]int{}
		_, _, err := run4615(t, func(op string, n int) string { counts[op]++; return joined4615() }, args...)
		if err == nil || mutationCount4615(counts) != 0 {
			t.Errorf("%v: want a usage refusal with no request (err %v, counts %v)", args, err, counts)
		}
	}
}

// Delta pins (BLIND F1, LOCAL F1, BLIND P3s).

func TestChannelJoinNullAnswerIsAnErrorNotAPanic4615(t *testing.T) {
	_, _, err := run4615(t, func(string, int) string { return `{"data":{"joinChannel":null}}` }, "join", "room")
	if err == nil {
		t.Error("a null joinChannel must not print as a join")
	}
}

func TestChannelJoinTextSaysWhenTheRowCannotPostOrIsPaused4615(t *testing.T) {
	paused := strings.Replace(strings.Replace(mine4615, `"active":true`, `"active":false`, 1), `"canPost":true`, `"canPost":false`, 1)
	text, _, err := run4615(t, func(string, int) string {
		return `{"data":{"joinChannel":` + paused + `,"channel":` + chRef4615 + `}}}`
	}, "join", "room")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "paused") || !strings.Contains(text, "cannot post") {
		t.Errorf("a restored paused or muted row must not read as a plain join: %q", text)
	}
}

func TestChannelLeaveRefusesBeforeBuildingAClient4615(t *testing.T) {
	// Not signed in: the usage refusal (no --yes, no terminal) must not depend on credentials.
	f, _ := testFactory(t)
	t.Setenv("AMALIT_TOKEN", "")
	root := NewRootCmd(f)
	root.SetArgs([]string{"channel", "leave", "room"})
	if err := root.Execute(); err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Errorf("exit %v, err %v: want usage (2)", exitCodeFor(err), err)
	}
}

func TestChannelLeaveInteractiveAnswer4615(t *testing.T) {
	for answer, wantSent := range map[string]bool{"n\n": false, "y\n": true} {
		counts := map[string]int{}
		gql, _ := captureGraphQLFunc(t, func(op string) string { counts[op]++; return `{"data":{"leaveChannel":true}}` })
		f, _, _ := testFactoryTTY(t, answer)
		root := NewRootCmd(f)
		root.SetArgs([]string{"channel", "leave", "room", "--server", gql.URL})
		err := root.Execute()
		if sent := counts["LeaveChannel"] == 1; sent != wantSent {
			t.Errorf("answer %q: sent=%v want %v (err %v)", answer, sent, wantSent, err)
		}
	}
}
