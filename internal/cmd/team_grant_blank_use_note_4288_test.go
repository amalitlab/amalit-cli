package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4288: `team grant blank-use-note <event-id>` (blankGrantUseNote,
// cor:acl:140:03). Every pin is red on a main without the command.

const blankedGrant4288 = `{"id":"g1","appId":"capp1","action":"node.read","values":["one"],"holderKind":"WORKER","holderId":"wkr1","issuerUserId":"u-issuer","requestedByUserId":null,"requestedByWorkerId":null,"requestedBySessionId":null,"requestedByAgentId":null,"startsAt":null,"expiresAt":null,"maxUses":null,"useCount":2,"reason":"why","createdAt":"created","activatedAt":"act","revokedAt":null,"revokedByUserId":null,"holderDepartedAt":null,"allows":true,"state":"ACTIVE",` +
	`"uses":{"total":2,"items":[{"id":"ev-other","at":"t2","detail":"kept note","detailBlankedAt":null,"detailBlankedByUserId":null,"runId":null,"sessionId":"s1","workerId":"wkr1"},` +
	`{"id":"ev1","at":"t1","detail":null,"detailBlankedAt":"2026-12-22T01:02:03Z","detailBlankedByUserId":"u-mgr","runId":null,"sessionId":null,"workerId":"wkr1"}]}}`

func blank4288(t *testing.T, resp string, argv ...string) (*[]attnCall, string, string, error) {
	t.Helper()
	return runManage1846(t, map[string]string{"TeamBlankGrantUseNote": resp}, append([]string{"team", "grant", "blank-use-note"}, argv...)...)
}

func TestBlankUseNoteSendsTheEventIdAndPrintsTheBlankedUse4288(t *testing.T) {
	calls, out, errOut, err := blank4288(t, `{"data":{"blankGrantUseNote":`+blankedGrant4288+`}}`, "ev1")
	if err != nil {
		t.Fatal(err)
	}
	c := sent1846(t, calls)
	var vars map[string]any
	_ = json.Unmarshal(c.RawVars, &vars)
	if c.Op != "TeamBlankGrantUseNote" || len(*calls) != 1 || vars["eventId"] != "ev1" {
		t.Fatalf("op %s vars %v", c.Op, vars)
	}
	for _, want := range []string{"id: g1", "ev1", "2026-12-22T01:02:03Z", "rotate"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "kept note") && !strings.Contains(out, "ev-other") {
		t.Errorf("a use the caller did not name is shown without its id:\n%s", out)
	}
	_ = errOut
}

func TestBlankUseNoteJSONIsTheGrantAsAnswered4288(t *testing.T) {
	_, out, errOut, err := blank4288(t, `{"data":{"blankGrantUseNote":`+blankedGrant4288+`}}`, "--json", "ev1")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct {
		ID   string `json:"id"`
		Uses struct {
			Total int `json:"total"`
			Items []struct {
				ID                    string  `json:"id"`
				Detail                *string `json:"detail"`
				DetailBlankedAt       *string `json:"detailBlankedAt"`
				DetailBlankedByUserID *string `json:"detailBlankedByUserId"`
			} `json:"items"`
		} `json:"uses"`
	}
	if e := json.Unmarshal([]byte(out), &dto); e != nil {
		t.Fatal(e, out)
	}
	if dto.ID != "g1" || dto.Uses.Total != 2 || len(dto.Uses.Items) != 2 || dto.Uses.Items[1].ID != "ev1" ||
		dto.Uses.Items[1].Detail != nil || dto.Uses.Items[1].DetailBlankedAt == nil || dto.Uses.Items[1].DetailBlankedByUserID == nil {
		t.Fatalf("DTO %s", out)
	}
	if !strings.Contains(errOut, "rotate") {
		t.Errorf("the warning must still reach the caller under --json, on stderr: %q", errOut)
	}
	if strings.Contains(out, "rotate") {
		t.Errorf("--json must stay the grant alone: %s", out)
	}
}

// The first blanking stands: a use already blanked comes back unchanged and is
// a success, never an error.
func TestBlankUseNoteAlreadyBlankedIsASuccess4288(t *testing.T) {
	_, out, _, err := blank4288(t, `{"data":{"blankGrantUseNote":`+blankedGrant4288+`}}`, "ev1")
	if err != nil {
		t.Fatalf("an already blanked use must exit 0: %v", err)
	}
	if !strings.Contains(out, "blanked") {
		t.Errorf("no blanked time shown:\n%s", out)
	}
}

func TestBlankUseNoteRefusals4288(t *testing.T) {
	notManager, _, _, err := blank4288(t, gqlRefusal1846("GRANT_NOT_MANAGER"), "ev1")
	_ = notManager
	if exitcode.FromError(err) != exitcode.Forbidden {
		t.Fatalf("GRANT_NOT_MANAGER exit %d (%v), want 8", exitcode.FromError(err), err)
	}
	for _, guess := range []string{"does not exist", "not a use", "another App"} {
		if strings.Contains(err.Error(), guess) {
			t.Errorf("the message guesses at the cause (%q): %v", guess, err)
		}
	}
	_, _, _, err = blank4288(t, gqlRefusal1846("GRANT_USE_HAS_NO_NOTE"), "ev1")
	if exitcode.FromError(err) != exitcode.GrantUseHasNoNote || exitcode.GrantUseHasNoNote == exitcode.Forbidden {
		t.Fatalf("GRANT_USE_HAS_NO_NOTE exit %d (%v), want its own code", exitcode.FromError(err), err)
	}
}

func TestBlankUseNoteUsage4288(t *testing.T) {
	for name, argv := range map[string][]string{"none": {}, "blank": {" "}, "two": {"a", "b"}} {
		calls, _, _, err := blank4288(t, `{"data":{}}`, argv...)
		if exitcode.FromError(err) != exitcode.Usage || len(*calls) != 0 {
			t.Errorf("%s: exit %d, %d requests", name, exitcode.FromError(err), len(*calls))
		}
	}
}

func TestBlankUseNoteHelp4288(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "grant", "blank-use-note", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := out.String() + f.IOStreams.ErrOut.(*strings.Builder).String()
	for _, want := range []string{"rotate", "backup", "outside a bound", "never put a secret", "GRANT_USE_HAS_NO_NOTE", "GRANT_NOT_MANAGER"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
