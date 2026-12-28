package cmd

import (
	"fmt"
	"strings"
	"testing"
	"unicode"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4599: follow-ups to the `team host consent` commands (#4588, #4596). Each item of the issue was re-read
// against main; what main already did is pinned here, what it did not is the red part of this file.

// A hostile field carries every kind of character a terminal acts on: ESC sequences, BEL, CR, BS, NUL, a C1 control
// (U+009B CSI), bidi overrides and isolates, a zero-width space and a line separator (see hostile4599Json).

func hostileRow4599(id, host string, live bool) string {
	end := `"withdrawnAt":"` + hostile4599Json("W") + `","withdrawnReason":"` + hostile4599Json("R") + `"`
	if live {
		end = `"withdrawnAt":null,"withdrawnReason":null`
	}
	return `{"id":"` + id + `","appId":"` + app3239 + `","appUrn":"` + hostile4599Json("urn") + `","hostId":"` + host +
		`","givenAt":"` + hostile4599Json("G") + `",` + end + `}`
}

// hostile4599Json is hostile4599 behind a one-letter marker, written as JSON escapes (a raw control byte is not JSON).
func hostile4599Json(marker string) string {
	return marker + `\u001b[31m\u0007\r\b\u0000\u009b\u202e\u2066\u200b\u2028` + marker
}

// onlyPrintable4599 fails when s holds any control or format rune other than the newline the commands print themselves.
func onlyPrintable4599(t *testing.T, what, s string) {
	t.Helper()
	for _, r := range s {
		if r == '\n' {
			continue
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			t.Errorf("%s printed U+%04X: %q", what, r, s)
			return
		}
	}
}

// Item 1: every server field a command prints goes through the sanitiser, and the command SUCCEEDED and printed it
// (a refusal before printing would pass a bare "no control character" check).
func TestConsentEveryPrintedServerFieldIsSanitised4599(t *testing.T) {
	ended := hostileRow4599("c-bad", "box2", false)
	endedHostileID := hostileRow4599(hostile4599Json("I"), "box2", false)
	live := hostileRow4599("c-bad", "box1", true)
	cases := map[string]struct {
		rows    string
		replies map[string]string
		args    []string
		frag    []string // a sanitised fragment of each field the command prints
	}{
		"list":           {endedHostileID, nil, consentArgs("list"), []string{"W", "R", "G", "urn", "I"}},
		"withdraw ended": {ended, nil, consentArgs("withdraw", "c-bad", "--yes"), []string{"already ended", "W", "R"}},
		"withdraw live": {live, map[string]string{"WithdrawHostLaunchConsent": `{"data":{"withdrawHostLaunchConsent":` + strings.Replace(live, `"withdrawnAt":null,"withdrawnReason":null`, `"withdrawnAt":"`+hostile4599Json("W")+`","withdrawnReason":"`+hostile4599Json("R")+`"`, 1) + `}}`},
			consentArgs("withdraw", "c-bad", "--yes"), []string{"withdrew", "W", "R"}},
		"give already": {live, nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes"), []string{"already given", "box1"}},
		"give new":     {"", map[string]string{"GiveHostLaunchConsent": `{"data":{"giveHostLaunchConsent":` + hostileRow4599("c-bad", "box9", true) + `}}`}, consentArgs("give", "box9", "--app", "acme.com:eng", "--yes"), []string{"gave host", "withdraw c-bad"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := exec3239(t, consentSrv4588(t, c.rows, c.replies), nil, c.args...)
			if r.err != nil {
				t.Fatalf("the command refused, so nothing was printed to check: %v\n%s", r.err, r.errOut)
			}
			onlyPrintable4599(t, "stdout", r.out)
			onlyPrintable4599(t, "stderr", r.errOut)
			for _, f := range c.frag {
				if !strings.Contains(r.out, f) {
					t.Errorf("stdout lacks %q, so the field was dropped rather than sanitised: %q", f, r.out)
				}
			}
		})
	}
}

// Item 4: the precheck reads at most 500 rows and says so when it was cut. 499 rows were not cut: no note. The boundary
// is pinned from both sides.
func TestConsentCutNoteAppearsAt500AndNotAt4994599(t *testing.T) {
	rowsOf := func(n int) string {
		rows := make([]string, n)
		for i := range rows {
			rows[i] = strings.Replace(consentEnded4588, `"id":"c-old"`, fmt.Sprintf(`"id":"c-%d"`, i), 1)
		}
		return strings.Join(rows, ",")
	}
	for name, args := range map[string][]string{
		"give":     consentArgs("give", "boxN", "--app", "acme.com:eng", "--yes"),
		"withdraw": consentArgs("withdraw", "c-1", "--yes"),
	} {
		for n, want := range map[int]bool{499: false, 500: true} {
			t.Run(fmt.Sprintf("%s %d rows", name, n), func(t *testing.T) {
				r := exec3239(t, consentSrv4588(t, rowsOf(n), nil), nil, args...)
				if name == "withdraw" && n == 499 {
					// c-1 is an ended row: the command answers from the list, and says so
					if r.err != nil {
						t.Fatal(r.err)
					}
				}
				if got := strings.Contains(r.errOut, "at least 500 permissions"); got != want {
					t.Fatalf("%d rows: cut note = %v, want %v\n%s", n, got, want, r.errOut)
				}
			})
		}
	}
}

// Item 3: the three paths no test named. A lost answer to a withdraw may have happened; an older server is said for
// every one of the three commands, not only give.
func TestConsentLostWithdrawAndOlderServerForEveryCommand4599(t *testing.T) {
	s := consentSrv4588(t, consentLive4588, map[string]string{"WithdrawHostLaunchConsent": ""})
	s.down = true
	r := exec3239(t, s, nil, consentArgs("withdraw", "c-live", "--yes")...)
	// the precheck read is lost first: a note, then the withdraw itself is lost
	if r.err == nil || r.code != exitcode.Unavailable {
		t.Fatalf("withdraw, lost: code %d err %v", r.code, r.err)
	}
	if !strings.Contains(r.err.Error(), "may or may not have happened") {
		t.Fatalf("a lost WRITE must say it may have happened: %v", r.err)
	}
	old := func(op, field, on string) map[string]string {
		return map[string]string{op: `{"errors":[{"message":"Cannot query field \"` + field + `\" on type \"` + on + `\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`}
	}
	for name, c := range map[string]struct {
		args    []string
		replies map[string]string
	}{
		"list":     {consentArgs("list"), old("MyHostLaunchConsents", "myHostLaunchConsents", "Query")},
		"withdraw": {consentArgs("withdraw", "c-live", "--yes"), old("WithdrawHostLaunchConsent", "withdrawHostLaunchConsent", "Mutation")},
	} {
		t.Run("older server "+name, func(t *testing.T) {
			r := exec3239(t, consentSrv4588(t, consentLive4588, c.replies), nil, c.args...)
			if r.err == nil || !strings.Contains(r.err.Error(), "does not have host launch permissions") {
				t.Fatalf("older server: %v", r.err)
			}
		})
	}
}

// Item 5: give checks the host id before any request, as its sibling host commands do; the value given is not shown.
func TestConsentGiveRefusesAMalformedHostBeforeAnyRequest4599(t *testing.T) {
	for _, bad := range []string{"a b", "a/b", "-a", ".a", "box\u001b[31m1", strings.Repeat("a", 129), "a\u202eb"} {
		t.Run(fmt.Sprintf("%q", bad), func(t *testing.T) {
			s := consentSrv4588(t, "", nil)
			r := exec3239(t, s, nil, consentArgs("give", bad, "--app", "acme.com:eng", "--yes")...)
			if r.err == nil || r.code != exitcode.Usage {
				t.Fatalf("code %d err %v, want a usage refusal", r.code, r.err)
			}
			if !strings.Contains(r.err.Error(), "not shown") || strings.Contains(r.err.Error()+r.errOut+r.out, bad) {
				t.Fatalf("the refusal must not echo the value: %v", r.err)
			}
			for _, op := range s.ops() {
				if op != "" && op != "App" {
					t.Fatalf("a request went out before the refusal: %v", s.ops())
				}
			}
		})
	}
}

// Item 5: --as-person is the person's own word, which neither the CLI nor the server can check. The help says so rather
// than wording it as a control, in the group page and on each command.
func TestConsentHelpSaysAsPersonIsAStatementNotAControl4599(t *testing.T) {
	for _, args := range [][]string{consentArgs("--help"), consentArgs("give", "--help"), consentArgs("list", "--help"), consentArgs("withdraw", "--help")} {
		r := exec3239(t, consentSrv4588(t, "", nil), nil, args...)
		if r.err != nil {
			t.Fatal(r.err)
		}
		h := strings.Join(strings.Fields(r.out), " ")
		if !strings.Contains(h, "your word") || !strings.Contains(h, "not a check") {
			t.Errorf("%v: help does not say --as-person is your word and not a check:\n%s", args, r.out)
		}
	}
}

// Item 5 / BLIND delta 4: the list of variables a launched agent carries is one list (team.AgentEnvMarks), and each
// of the five named here alone makes the commands refuse a process with no --as-person. Written out on purpose, so
// dropping one from the list is a red test, not a silent narrowing.
func TestConsentEachLaunchedAgentVariableAloneRefuses4599(t *testing.T) {
	for _, env := range []string{"AMALIT_LAUNCH_GRANT", "AMALIT_LAUNCHED_WORKER", "AMALIT_LAUNCHED_SERVER", "AMALIT_SESSION_ID", "AMALIT_WORKER_ID"} {
		t.Run(env, func(t *testing.T) {
			s := consentSrv4588(t, "", nil)
			r := exec3239(t, s, func(string) { t.Setenv(env, "x") }, consentArgs("list")...)
			if r.err == nil || r.code != exitcode.Usage || len(s.ops()) != 0 {
				t.Fatalf("%s alone: code %d err %v ops %v", env, r.code, r.err, s.ops())
			}
			s = consentSrv4588(t, "", nil)
			r = exec3239(t, s, func(string) { t.Setenv(env, "x") }, consentArgs("list", "--as-person")...)
			if r.err != nil {
				t.Fatalf("%s with --as-person: %v", env, r.err)
			}
		})
	}
}
