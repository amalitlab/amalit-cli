package cmd

// hadron-cli#4657: `team host set --reset-worktree-on-start` and the setting shown by `show`, `hosts` and `set`,
// over amalit-server#9345. Uses the #3239 fake server.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

func set4657(t *testing.T, s *srv3239, args ...string) run3239 {
	t.Helper()
	return exec3239(t, s, nil, append([]string{"team", "host", "set", "box1", "--app", "acme.com:eng"}, args...)...)
}

func TestHostSet4657SendsTrueFalseNullAndNothing(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string // the input as sent
	}{
		{[]string{"--reset-worktree-on-start"}, `{"appRef":"ama:app:acme.com:eng","hostId":"box1","resetWorktreeOnStart":true}`},
		{[]string{"--no-reset-worktree-on-start"}, `{"appRef":"ama:app:acme.com:eng","hostId":"box1","resetWorktreeOnStart":false}`},
		{[]string{"--default-reset-worktree-on-start"}, `{"appRef":"ama:app:acme.com:eng","hostId":"box1","resetWorktreeOnStart":null}`},
		// with another setting: the field is not sent, so the server keeps it
		{[]string{"--no-delivery"}, `{"appRef":"ama:app:acme.com:eng","deliveryEnabled":false,"hostId":"box1"}`},
		{[]string{"--delivery", "--reset-worktree-on-start"}, `{"appRef":"ama:app:acme.com:eng","deliveryEnabled":true,"hostId":"box1","resetWorktreeOnStart":true}`},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			s := newSrv3239(t, nil)
			r := set4657(t, s, append([]string{"--json"}, c.args...)...)
			if r.err != nil {
				t.Fatalf("set: %v", r.err)
			}
			got, _ := json.Marshal(s.last("UpdateAgentTeamHost").vars["input"])
			if string(got) != c.want {
				t.Errorf("input %s, want %s", got, c.want)
			}
			s.assertPersonOnly(t)
		})
	}
}

func TestHostSet4657ContradictionsAndNothingToChangeNameTheFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--reset-worktree-on-start", "--no-reset-worktree-on-start"},
		{"--no-reset-worktree-on-start", "--default-reset-worktree-on-start"},
		{"--reset-worktree-on-start", "--default-reset-worktree-on-start"},
	} {
		s := newSrv3239(t, nil)
		r := set4657(t, s, args...)
		if r.code != exitcode.Usage || len(s.ops()) != 0 {
			t.Errorf("%v: exit %d, calls %v; want 2 and none", args, r.code, s.ops())
		}
	}
	s := newSrv3239(t, nil)
	r := set4657(t, s)
	if r.code != exitcode.Usage || len(s.ops()) != 0 || !strings.Contains(r.err.Error(), "--reset-worktree-on-start") {
		t.Fatalf("nothing to change: exit %d, err %v, calls %v", r.code, r.err, s.ops())
	}
}

func TestHostSet4657AnswerShowsTheSettingTextAndJSON(t *testing.T) {
	s := newSrv3239(t, func(op string, _ map[string]any) string {
		if op == "AgentTeamHostResetWorktree" {
			return `{"data":{"agentTeamHost":{"hostId":"box1","resetWorktreeOnStart":true}}}`
		}
		return ""
	})
	r := set4657(t, s, "--reset-worktree-on-start")
	if r.err != nil || !strings.Contains(r.out, "reset worktree on start: on") {
		t.Fatalf("text: %v %q", r.err, r.out)
	}
	r = set4657(t, s, "--reset-worktree-on-start", "--json")
	var d map[string]any
	if err := json.Unmarshal([]byte(r.out), &d); err != nil || d["resetWorktreeOnStart"] != true {
		t.Fatalf("json: %v %q", err, r.out)
	}
}

func TestHostSet4657ServerRefusalIsPrintedAsTheOthersAre(t *testing.T) {
	s := newSrv3239(t, func(op string, _ map[string]any) string {
		if op == "UpdateAgentTeamHost" {
			return refusal3239("FORBIDDEN")
		}
		return ""
	})
	r := set4657(t, s, "--reset-worktree-on-start")
	if r.code != exitcode.Forbidden || s.count("AgentTeamHostResetWorktree") != 0 {
		t.Fatalf("exit %d, calls %v; want 8 and no read-back", r.code, s.ops())
	}
	r.assertNoKey(t)
}

func TestHostShowAndHosts4657TellOnFromOffFromDefault(t *testing.T) {
	for _, c := range []struct{ val, text string }{{"true", "on"}, {"false", "off"}, {"null", "default (off)"}} {
		s := newSrv3239(t, func(op string, _ map[string]any) string {
			switch op {
			case "AgentTeamHostResetWorktree":
				return `{"data":{"agentTeamHost":{"hostId":"box1","resetWorktreeOnStart":` + c.val + `}}}`
			case "AgentTeamHostsResetWorktree":
				return `{"data":{"agentTeamHosts":[{"hostId":"box1","resetWorktreeOnStart":` + c.val + `}]}}`
			}
			return ""
		})
		r := exec3239(t, s, nil, "team", "host", "show", "box1", "--app", "acme.com:eng")
		if r.err != nil || !strings.Contains(r.out, "reset worktree on start: "+c.text+"\n") {
			t.Errorf("show %s: %v %q", c.val, r.err, r.out)
		}
		r = exec3239(t, s, nil, "team", "host", "hosts", "--app", "acme.com:eng")
		if r.err != nil || !strings.Contains(r.out, "WORKTREE RESET") || !strings.Contains(r.out, c.text) {
			t.Errorf("hosts %s: %v %q", c.val, r.err, r.out)
		}
		r = exec3239(t, s, nil, "team", "host", "hosts", "--app", "acme.com:eng", "--json")
		var rows []map[string]any
		if err := json.Unmarshal([]byte(r.out), &rows); err != nil || len(rows) != 1 {
			t.Fatalf("hosts json: %v %q", err, r.out)
		}
		var want any
		_ = json.Unmarshal([]byte(c.val), &want)
		if rows[0]["resetWorktreeOnStart"] != want {
			t.Errorf("hosts --json %s: got %v", c.val, rows[0]["resetWorktreeOnStart"])
		}
	}
}

// Delta 4 of the gate: a server without amalit-server#9345 refuses a document that names the field. join, show, hosts
// and set must not name it in the shared host fields, so each still answers; the setting reads null (off).
func TestHost4657ServerWithoutTheFieldStillAnswersJoinShowHostsSet(t *testing.T) {
	newOld := func() *srv3239 {
		s := newSrv3239(t, nil)
		s.withoutField = "resetWorktreeOnStart"
		return s
	}
	s := newOld()
	r := exec3239(t, s, nil, "team", "host", "join", "--app", "acme.com:eng", "--host-id", "box1", "--label", "Box")
	if r.err != nil || s.count("JoinAgentTeamHost") != 1 {
		t.Fatalf("join: %v %q calls %v", r.err, r.errOut, s.ops())
	}
	r.assertNoKey(t)

	s = newOld()
	r = exec3239(t, s, nil, "team", "host", "show", "box1", "--app", "acme.com:eng", "--json")
	var d map[string]any
	if r.err != nil || json.Unmarshal([]byte(r.out), &d) != nil || d["hostId"] != "box1" || d["resetWorktreeOnStart"] != nil {
		t.Fatalf("show --json: %v %q", r.err, r.out)
	}
	r = exec3239(t, s, nil, "team", "host", "show", "box1", "--app", "acme.com:eng")
	if r.err != nil || !strings.Contains(r.out, "reset worktree on start: default (off)") {
		t.Fatalf("show text: %v %q", r.err, r.out)
	}

	s = newOld()
	r = exec3239(t, s, nil, "team", "host", "hosts", "--app", "acme.com:eng")
	if r.err != nil || !strings.Contains(r.out, "box1") || !strings.Contains(r.out, "default (off)") {
		t.Fatalf("hosts: %v %q", r.err, r.out)
	}

	s = newOld()
	r = set4657(t, s, "--no-delivery")
	if r.err != nil || !strings.Contains(r.out, "default (off)") {
		t.Fatalf("set --no-delivery: %v %q", r.err, r.out)
	}
}

// Setting it on a server that does not have it is refused with the server's own answer, never a silent success.
func TestHostSet4657OnAServerWithoutTheFieldIsAnError(t *testing.T) {
	s := newSrv3239(t, func(op string, _ map[string]any) string {
		if op == "UpdateAgentTeamHost" {
			return `{"errors":[{"message":"Variable \"$input\" got invalid value; Field \"resetWorktreeOnStart\" is not defined by type \"UpdateAgentTeamHostInput\".","extensions":{"code":"BAD_USER_INPUT"}}]}`
		}
		return ""
	})
	r := set4657(t, s, "--reset-worktree-on-start")
	if r.code != exitcode.Usage {
		t.Fatalf("want exit 2 (the server refused the input), got exit %d err %v out %q", r.code, r.err, r.out)
	}
	if !strings.Contains(r.err.Error(), "refused") {
		t.Errorf("the refusal is not named: %v", r.err)
	}
}

// cli#4659 BLIND P2: the update went through, so a failed read-back never turns it into a failure, whatever the
// command changed.
func TestHostSet4657FailedReadBackAfterASuccessfulWriteIsNotAFailure(t *testing.T) {
	for _, args := range [][]string{{"--no-delivery"}, {"--reset-worktree-on-start"}} {
		s := newSrv3239(t, nil)
		s.downOps = map[string]bool{"AgentTeamHostResetWorktree": true}
		r := set4657(t, s, args...)
		if r.err != nil || r.code != 0 {
			t.Fatalf("%v: exit %d err %v; the write succeeded", args, r.code, r.err)
		}
		if !strings.Contains(r.errOut, "the change was made") || !strings.Contains(r.out, "host: box1") {
			t.Errorf("%v: stderr %q stdout %q", args, r.errOut, r.out)
		}
	}
	// show is a read: its failed second request is the command's failure.
	s := newSrv3239(t, nil)
	s.downOps = map[string]bool{"AgentTeamHostResetWorktree": true}
	if r := exec3239(t, s, nil, "team", "host", "show", "box1", "--app", "acme.com:eng"); r.code != exitcode.Unavailable {
		t.Errorf("show with the second read down: exit %d, want 7", r.code)
	}
}

func TestHostSetHelp4657SaysWhatItDoes(t *testing.T) {
	s := newSrv3239(t, nil)
	r := exec3239(t, s, nil, "team", "host", "set", "--help")
	for _, want := range []string{"--reset-worktree-on-start", "--no-reset-worktree-on-start", "--default-reset-worktree-on-start",
		"clean", "uncommitted changes", "no remote branch", "older CLI"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}

// cli#4659 LOCAL P2: only the validation error naming exactly this field means "no such setting". Any other failure of
// the read apart is an error, never a host shown as off.
func TestHost4657OtherFailuresOfTheReadApartAreNotOff(t *testing.T) {
	deny := func(op string, _ map[string]any) string {
		if op == "AgentTeamHostResetWorktree" || op == "AgentTeamHostsResetWorktree" {
			return refusal3239("FORBIDDEN")
		}
		return ""
	}
	for _, argv := range [][]string{
		{"team", "host", "show", "box1", "--app", "acme.com:eng"},
		{"team", "host", "show", "box1", "--app", "acme.com:eng", "--json"},
		{"team", "host", "hosts", "--app", "acme.com:eng"},
		{"team", "host", "hosts", "--app", "acme.com:eng", "--json"},
	} {
		s := newSrv3239(t, deny)
		r := exec3239(t, s, nil, argv...)
		if r.code != exitcode.Forbidden || strings.Contains(r.out, "default (off)") || strings.Contains(r.out, "resetWorktreeOnStart") {
			t.Errorf("%v: exit %d, out %q; want 8 and no setting shown", argv, r.code, r.out)
		}
		r.assertNoKey(t)
	}
	// after a write the update already went through: said on stderr, exit 0, and the setting is not claimed
	s := newSrv3239(t, deny)
	r := set4657(t, s, "--reset-worktree-on-start", "--json")
	var d map[string]any
	if r.code != 0 || !strings.Contains(r.errOut, "the change was made") || json.Unmarshal([]byte(r.out), &d) != nil {
		t.Fatalf("set: exit %d stderr %q out %q", r.code, r.errOut, r.out)
	}
}
