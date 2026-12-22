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
	if strings.Contains(out, "kept note") || strings.Contains(out, "ev-other") {
		t.Errorf("the text names only the use asked for, never another use's note:\n%s", out)
	}
	if !strings.Contains(out, "uses listed: 2 of 2") {
		t.Errorf("listed count beside total missing:\n%s", out)
	}
	if strings.Contains(errOut, "rotate") {
		t.Errorf("text mode warns on stdout, not stderr: %q", errOut)
	}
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
	// The first blanking stands: the time printed is the one the server holds.
	if !strings.Contains(out, "note blanked at 2026-12-22T01:02:03Z") {
		t.Errorf("the first blanking time is not shown:\n%s", out)
	}
	if strings.Contains(out, "blanked it") || strings.Contains(out, "now blanked") {
		t.Errorf("the output claims a blanking it cannot know:\n%s", out)
	}
}

func TestBlankUseNoteRefusals4288(t *testing.T) {
	_, _, _, err := blank4288(t, gqlRefusal1846("GRANT_NOT_MANAGER"), "ev1")
	if exitCodeFor(err) != exitcode.Forbidden {
		t.Fatalf("GRANT_NOT_MANAGER exit %d (%v), want 8", exitCodeFor(err), err)
	}
	for _, guess := range []string{"does not exist", "not a use", "another App"} {
		if strings.Contains(err.Error(), guess) {
			t.Errorf("the message guesses at the cause (%q): %v", guess, err)
		}
	}
	_, _, _, err = blank4288(t, gqlRefusal1846("GRANT_USE_HAS_NO_NOTE"), "ev1")
	if exitCodeFor(err) != exitcode.GrantUseHasNoNote || exitcode.GrantUseHasNoNote == exitcode.Forbidden {
		t.Fatalf("GRANT_USE_HAS_NO_NOTE exit %d (%v), want its own code", exitCodeFor(err), err)
	}
}

// The warning and the "blanked" claim follow what the server showed, not the
// bare fact that it answered .
func TestBlankUseNoteOutputFollowsTheListedUse4288(t *testing.T) {
	grant := func(uses string) string {
		head, _, found := strings.Cut(blankedGrant4288, `"uses":`)
		if !found {
			t.Fatal("fixture has no uses")
		}
		return `{"data":{"blankGrantUseNote":` + head + uses + `}}}`
	}
	cases := map[string]struct {
		uses       string
		wantErr    bool
		wantOut    []string
		wantAbsent []string
		// --json: the one rotate line on stderr (a prefix), and the stdout stays the grant.
		jsonStderr string
	}{
		"use absent from the page": {`"uses":{"total":300,"items":[{"id":"ev-other","at":"t","detail":null,"detailBlankedAt":null,"detailBlankedByUserId":null,"runId":null,"sessionId":null,"workerId":null}]}`, false,
			[]string{"not among the uses listed", "1 of 300 listed", "rotate"}, []string{"note blanked at"}, "Blanking does not reach"},
		"uses null": {`"uses":null`, false, []string{"not among the uses listed"}, []string{"note blanked at"}, "Blanking does not reach"},
		"null item skipped": {`"uses":{"total":1,"items":[null,{"id":"ev1","at":"t","detail":null,"detailBlankedAt":"T","detailBlankedByUserId":null,"runId":null,"sessionId":null,"workerId":null}]}`, false,
			[]string{"note blanked at T by —", "uses listed: 1 of 1", "rotate"}, nil, "The note is blanked here"},
		"note still present": {`"uses":{"total":1,"items":[{"id":"ev1","at":"t","detail":"kept","detailBlankedAt":null,"detailBlankedByUserId":null,"runId":null,"sessionId":null,"workerId":null}]}`, true,
			nil, []string{"note blanked at"}, ""},
	}
	for name, c := range cases {
		_, out, _, err := blank4288(t, grant(c.uses), "ev1")
		_, jsonOut, jsonErrOut, jsonErr := blank4288(t, grant(c.uses), "--json", "ev1")
		if (jsonErr != nil) != c.wantErr || (c.wantErr && jsonOut != "") {
			t.Errorf("%s: --json err %v, stdout %q: it must decide as text does, before writing", name, jsonErr, jsonOut)
		}
		if c.wantErr && strings.Contains(jsonErrOut, "is blanked here") {
			t.Errorf("%s: --json claims a blanking on stderr: %q", name, jsonErrOut)
		}
		if !c.wantErr {
			if !strings.HasPrefix(jsonErrOut, c.jsonStderr) {
				t.Errorf("%s: --json stderr %q, want it to start %q", name, jsonErrOut, c.jsonStderr)
			}
			if c.jsonStderr == "Blanking does not reach" && strings.Contains(jsonErrOut, "is blanked here") {
				t.Errorf("%s: --json claims a blanking it cannot show: %q", name, jsonErrOut)
			}
		}
		if c.wantErr && strings.Contains(out, "id: g1") {
			t.Errorf("%s: a refused answer wrote the grant to stdout", name)
		}
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err %v, want error %v", name, err, c.wantErr)
		}
		if c.wantErr && exitCodeFor(err) != exitcode.Error {
			t.Errorf("%s: exit %d", name, exitCodeFor(err))
		}
		for _, w := range c.wantOut {
			if !strings.Contains(out, w) {
				t.Errorf("%s: output lacks %q:\n%s", name, w, out)
			}
		}
		for _, w := range c.wantAbsent {
			if strings.Contains(out, w) {
				t.Errorf("%s: output claims %q:\n%s", name, w, out)
			}
		}
	}
	_, _, _, err := blank4288(t, `{"data":{"blankGrantUseNote":null}}`, "ev1")
	if exitCodeFor(err) != exitcode.Error {
		t.Errorf("a null result exits %d, want 1", exitCodeFor(err))
	}
}

func TestBlankUseNoteUsage4288(t *testing.T) {
	for name, argv := range map[string][]string{"none": {}, "blank": {" "}, "two": {"a", "b"}} {
		calls, _, _, err := blank4288(t, `{"data":{}}`, argv...)
		if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
			t.Errorf("%s: exit %d, %d requests", name, exitCodeFor(err), len(*calls))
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
	help := out.String()
	for _, want := range []string{"rotate", "backup", "outside a bound", "never put a secret", "GRANT_USE_HAS_NO_NOTE", "GRANT_NOT_MANAGER"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
