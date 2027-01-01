package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// cli#4759: rows of kind "unknown" are counted and noted like the rows left out (#4755). Additive in --json: "unknownKind" is
// present only when some row is unknown, so an answer with no unknown row prints no new field and no new note. (A row of kind
// "unknown" and the changed wording of the null, "not a member of this Channel", are the differences from before #4759.)

func TestChannelMemberListCountsAndNotesUnknownKindRows4759(t *testing.T) {
	r := run4755(t, func(string, int) string {
		return memberListPage4755(member4615 + "," + neither4755 + "," + neither4755)
	}, "member", "list", "room", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var got struct {
		Members     []map[string]any `json:"members"`
		UnknownKind int              `json:"unknownKind"`
	}
	if e := json.Unmarshal([]byte(r.out), &got); e != nil || len(got.Members) != 3 || got.UnknownKind != 2 {
		t.Fatalf("want all 3 rows shown and unknownKind 2: %v %s", e, r.out)
	}
	for _, m := range got.Members[1:] {
		if k, _ := m["member"].(map[string]any)["kind"].(string); k != "unknown" {
			t.Errorf("the rows that name neither are kind unknown, got %q: %s", k, r.out)
		}
	}
	if !strings.Contains(r.errOut, `2 row(s) name neither a person nor a Worker`) {
		t.Errorf("the note must name the count: %q", r.errOut)
	}
	clean := run4755(t, func(string, int) string { return memberListPage4755(member4615) }, "member", "list", "room", "--json")
	if strings.Contains(clean.out, "unknownKind") || clean.errOut != "" {
		t.Errorf("no unknown row, so nothing is added: out=%s err=%q", clean.out, clean.errOut)
	}
}

func TestChannelMineCountsAndNotesUnknownKindRows4759(t *testing.T) {
	row := strings.Replace(neither4755, `"worker":null}`, `"worker":null,"channel":`+chRef4615+`}`, 1)
	r := run4755(t, func(string, int) string { return `{"data":{"myChannels":` + page4615(row, "", false) + `}}` }, "mine", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var got struct {
		Memberships []map[string]any `json:"memberships"`
		UnknownKind int              `json:"unknownKind"`
	}
	if e := json.Unmarshal([]byte(r.out), &got); e != nil || len(got.Memberships) != 1 || got.UnknownKind != 1 {
		t.Fatalf("want the row shown and unknownKind 1: %v %s", e, r.out)
	}
	if k, _ := got.Memberships[0]["member"].(map[string]any)["kind"].(string); k != "unknown" {
		t.Errorf("the row that names neither is kind unknown, got %q: %s", k, r.out)
	}
	if !strings.Contains(r.errOut, `1 row(s) name neither a person nor a Worker`) {
		t.Errorf("the note must name the count: %q", r.errOut)
	}
	// A clean answer adds nothing. Red against removing omitempty from mine's unknownKind: the key would print as 0.
	good := mine4615 + `,"channel":` + chRef4615 + `}`
	clean := run4755(t, func(string, int) string { return `{"data":{"myChannels":` + page4615(good, "", false) + `}}` }, "mine", "--json")
	if clean.err != nil || strings.Contains(clean.out, "unknownKind") || clean.errOut != "" {
		t.Errorf("no unknown row, so nothing is added: err=%v out=%s err=%q", clean.err, clean.out, clean.errOut)
	}
}

// A disposable-stack run (cli#4759, server main f54a1b1254, seeded users) answered: a Channel that does not exist, an id nobody has,
// a garbage ref, and a Channel the caller cannot read all come back as the error CHANNEL_NOT_FOUND (exit 4, serverCode kept); only a
// readable Channel the caller is not a member of answers the null (exit 0). This pins the CLI's side of it with those codes.
func TestChannelMembershipRefusalIsExit4AndTheNullIsExitZero4759(t *testing.T) {
	refused := run4755(t, func(string, int) string {
		return `{"errors":[{"message":"Channel not found","path":["myChannelMembership"],"extensions":{"code":"CHANNEL_NOT_FOUND"}}]}`
	}, "membership", "ama:node:e2e-alpha:app:chats:nope", "--json")
	if exitCodeFor(refused.err) != 4 {
		t.Fatalf("an unresolvable or unreadable Channel is exit 4, got %d: %v", exitCodeFor(refused.err), refused.err)
	}
	if strings.Contains(refused.err.Error(), "nope") {
		t.Errorf("the ref is echoed: %v", refused.err)
	}
	null := run4755(t, func(string, int) string { return `{"data":{"myChannelMembership":null}}` }, "membership", "room")
	if null.err != nil || !strings.Contains(null.out, "not a member of this Channel") || strings.Contains(null.out, "readable") {
		t.Errorf("a readable Channel you are not in is the null: exit 0 and no claim about readability: err=%v out=%q", null.err, null.out)
	}
}
