package cmd

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4615 slice A: channel mine, channel membership, channel member list.

const (
	chRef4615 = `{"id":"c1","name":"team","chatRootUrn":"hrn:node:acme.com:team-shared:chats:team"}`
	// My own row: notify and lastSeenSeq are mine to see.
	mine4615 = `{"id":"m1","active":true,"canPost":true,"createdAt":"2026-12-01T00:00:00Z","notify":"MENTIONS","lastSeenSeq":7,"user":{"handle":"holger","displayName":"Holger"},"worker":null`
	// Somebody else's: the server returns null for both.
	other4615  = `{"id":"m2","active":false,"canPost":false,"createdAt":"2026-12-02T00:00:00Z","notify":null,"lastSeenSeq":null,"user":null,"worker":{"id":"w1","name":"Dara","displayName":"Dara","runBy":"AGENT"}}`
	member4615 = mine4615 + `}`
)

// run4615 runs `amalit channel ...`, answering each operation from respond (called once per request).
func run4615(t *testing.T, respond func(op string, n int) string, args ...string) (string, map[string]json.RawMessage, error) {
	t.Helper()
	var mu sync.Mutex
	counts := map[string]int{}
	gql, captured := captureGraphQLFunc(t, func(op string) string {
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
	return out.String(), captured, err
}

func page4615(items, end string, more bool) string {
	cursor := "null"
	if end != "" {
		cursor = `"` + end + `"`
	}
	has := "false"
	if more {
		has = "true"
	}
	return `{"endCursor":` + cursor + `,"hasNextPage":` + has + `,"items":[` + items + `]}`
}

func TestChannelMemberListPagesPastAShortPage4615(t *testing.T) {
	// The first page is SHORT (one row of fifty asked) yet hasNextPage is true: the server leaves rows out after paging.
	out, captured, err := run4615(t, func(op string, n int) string {
		if n == 1 {
			return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":` + page4615(member4615, "cur1", true) + `}}}`
		}
		return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":` + page4615(other4615, "", false) + `}}}`
	}, "member", "list", "room", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Members []map[string]any `json:"members"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || len(got.Members) != 2 {
		t.Fatalf("want both pages' rows: %v %s", e, out)
	}
	if !strings.Contains(string(captured["ChannelMembers"]), `"after":"cur1"`) {
		t.Errorf("the second request must carry the cursor: %s", captured["ChannelMembers"])
	}
}

func TestChannelMemberListBlanksOthersPrivateFields4615(t *testing.T) {
	respond := func(op string, n int) string {
		return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":` + page4615(member4615+","+other4615, "", false) + `}}}`
	}
	out, _, err := run4615(t, respond, "member", "list", "room", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Members []struct {
			ID          string  `json:"id"`
			Notify      *string `json:"notify"`
			LastSeenSeq *int    `json:"lastSeenSeq"`
			Member      struct {
				Kind string `json:"kind"`
			} `json:"member"`
		} `json:"members"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || len(got.Members) != 2 {
		t.Fatalf("%v %s", e, out)
	}
	if got.Members[0].Notify == nil || *got.Members[0].Notify != "MENTIONS" || got.Members[0].LastSeenSeq == nil {
		t.Errorf("my own row keeps its fields: %+v", got.Members[0])
	}
	if got.Members[1].Notify != nil || got.Members[1].LastSeenSeq != nil || got.Members[1].Member.Kind != "worker" {
		t.Errorf("someone else's notify/lastSeenSeq are null, not a value: %+v", got.Members[1])
	}
	text, _, err := run4615(t, respond, "member", "list", "room")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(text), "none") {
		t.Errorf("a blank cell must not read \"none\": %q", text)
	}
}

func TestChannelMemberListNeverPrintsEmptyOnSessionExpired4615(t *testing.T) {
	// A closed encrypted host memory: members is null WITH an error, and the Channel itself still answers.
	for _, asJSON := range []bool{false, true} {
		args := []string{"member", "list", "room"}
		if asJSON {
			args = append(args, "--json")
		}
		out, _, err := run4615(t, func(string, int) string {
			return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":null}},"errors":[{"message":"session expired","path":["channel","members"],"extensions":{"code":"SESSION_EXPIRED"}}]}`
		}, args...)
		if err == nil || exitCodeFor(err) == exitcode.OK {
			t.Fatalf("json=%v: must exit non-zero, got err=%v", asJSON, err)
		}
		if strings.Contains(out, `"members"`) || strings.Contains(out, "MEMBER") {
			t.Errorf("json=%v: printed a member list on a refusal: %q", asJSON, out)
		}
	}
}

func TestChannelMemberListNullWithoutErrorIsNotEmpty4615(t *testing.T) {
	out, _, err := run4615(t, func(string, int) string {
		return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":null}}}`
	}, "member", "list", "room", "--json")
	if err == nil || strings.Contains(out, `"members"`) {
		t.Errorf("a null list without an error is not an empty Channel: err=%v out=%q", err, out)
	}
}

func TestChannelMemberListUnreadableChannelIsNotFound4615(t *testing.T) {
	_, _, err := run4615(t, func(string, int) string { return `{"data":{"channel":null}}` }, "member", "list", "nope")
	if err == nil || exitCodeFor(err) != exitcode.NotFound {
		t.Errorf("exit %v, err %v", exitCodeFor(err), err)
	}
}

func TestChannelMemberListEmptyIsAnEmptyArray4615(t *testing.T) {
	out, _, err := run4615(t, func(string, int) string {
		return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":` + page4615("", "", false) + `}}}`
	}, "member", "list", "room", "--json")
	if err != nil || !strings.Contains(out, `"members": []`) && !strings.Contains(out, `"members":[]`) {
		t.Errorf("err=%v out=%s", err, out)
	}
}

func TestChannelMemberListRefusesACursorThatDoesNotAdvance4615(t *testing.T) {
	_, _, err := run4615(t, func(string, int) string {
		return `{"data":{"channel":{"id":"c1","name":"team","chatRootUrn":null,"members":` + page4615(member4615, "same", true) + `}}}`
	}, "member", "list", "room")
	if err == nil {
		t.Error("a cursor that never advances must stop with an error, not loop or show a partial list")
	}
}

func TestChannelMembershipNotAMemberIsExitZero4615(t *testing.T) {
	out, _, err := run4615(t, func(string, int) string { return `{"data":{"myChannelMembership":null}}` }, "membership", "room", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if e := json.Unmarshal([]byte(out), &got); e != nil || got["member"] != false || got["membership"] != nil || len(got) != 2 {
		t.Errorf("%v %s", e, out)
	}
}

func TestChannelMembershipMember4615(t *testing.T) {
	out, captured, err := run4615(t, func(string, int) string {
		return `{"data":{"myChannelMembership":` + mine4615 + `,"channel":` + chRef4615 + `}}}`
	}, "membership", "room", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Member     bool `json:"member"`
		Membership struct {
			ID      string `json:"id"`
			Channel struct {
				ID      string  `json:"id"`
				Address *string `json:"address"`
			} `json:"channel"`
			Notify *string `json:"notify"`
		} `json:"membership"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || !got.Member || got.Membership.ID != "m1" || got.Membership.Channel.Address == nil || got.Membership.Notify == nil {
		t.Errorf("%v %s", e, out)
	}
	if !strings.Contains(string(captured["MyChannelMembership"]), `"channelRef":"room"`) {
		t.Errorf("the ref is passed through unexamined: %s", captured["MyChannelMembership"])
	}
}

func TestChannelMembershipUnauthenticatedMapsToAuth4615(t *testing.T) {
	_, _, err := run4615(t, func(string, int) string {
		return `{"errors":[{"message":"no","extensions":{"code":"UNAUTHENTICATED"}}]}`
	}, "membership", "room")
	if err == nil || exitCodeFor(err) != exitcode.AuthRequired {
		t.Errorf("exit %v, err %v", exitCodeFor(err), err)
	}
}

func TestChannelMinePagesAndFilters4615(t *testing.T) {
	row := func(id string) string {
		return strings.Replace(mine4615, `"id":"m1"`, `"id":"`+id+`"`, 1) + `,"channel":` + chRef4615 + `}`
	}
	out, captured, err := run4615(t, func(op string, n int) string {
		if n == 1 {
			return `{"data":{"myChannels":` + page4615(row("m1"), "cur1", true) + `}}`
		}
		return `{"data":{"myChannels":` + page4615(row("m2"), "", false) + `}}`
	}, "mine", "--owner-app", "hrn:app:acme.com:support", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Memberships []map[string]any `json:"memberships"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil || len(got.Memberships) != 2 {
		t.Fatalf("%v %s", e, out)
	}
	last := string(captured["MyChannels"])
	if !strings.Contains(last, `"after":"cur1"`) || !strings.Contains(last, `"appRef":"hrn:app:acme.com:support"`) {
		t.Errorf("variables: %s", last)
	}
}

func TestChannelMineEmptyAndText4615(t *testing.T) {
	out, _, err := run4615(t, func(string, int) string { return `{"data":{"myChannels":` + page4615("", "", false) + `}}` }, "mine", "--json")
	if err != nil || !strings.Contains(strings.ReplaceAll(out, " ", ""), `"memberships":[]`) {
		t.Errorf("empty must be [] not null: err=%v out=%s", err, out)
	}
	row := mine4615 + `,"channel":` + chRef4615 + `}`
	text, _, err := run4615(t, func(string, int) string { return `{"data":{"myChannels":` + page4615(row, "", false) + `}}` }, "mine")
	if err != nil || !strings.Contains(text, "CHANNEL") || !strings.Contains(text, "team") || !strings.Contains(text, "mentions") {
		t.Errorf("err=%v text=%q", err, text)
	}
}
