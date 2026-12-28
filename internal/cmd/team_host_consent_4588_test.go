package cmd

import (
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"context"
	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4588: `team host consent give|list|withdraw`. A person's own permission: sent as the person, refused
// before sending when the caller is a worker's directory without --as-person, an App key or an impersonation.

const (
	consentLive4588  = `{"id":"c-live","appId":"` + app3239 + `","appUrn":"ama:app:acme.com:eng","hostId":"box1","givenAt":"2026-12-28T09:00:00Z","withdrawnAt":null,"withdrawnReason":null}`
	consentEnded4588 = `{"id":"c-old","appId":"` + app3239 + `","appUrn":null,"hostId":"box2","givenAt":"2026-12-01T09:00:00Z","withdrawnAt":"2026-12-02T09:00:00Z","withdrawnReason":"host-removed"}`
)

func consentSrv4588(t *testing.T, listRows string, replies map[string]string) *srv3239 {
	// the suite may itself run inside a launched agent, whose environment is exactly what the commands refuse
	for _, v := range []string{"AMALIT_LAUNCH_GRANT", "AMALIT_LAUNCHED_WORKER", "AMALIT_SESSION_ID", "AMALIT_WORKER_ID"} {
		t.Setenv(v, "")
	}
	return newSrv3239(t, func(op string, _ map[string]any) string {
		if r, ok := replies[op]; ok {
			return r
		}
		switch op {
		case "MyHostLaunchConsents":
			return `{"data":{"myHostLaunchConsents":[` + listRows + `]}}`
		case "GiveHostLaunchConsent":
			return `{"data":{"giveHostLaunchConsent":` + consentLive4588 + `}}`
		case "WithdrawHostLaunchConsent":
			return `{"data":{"withdrawHostLaunchConsent":` + strings.Replace(consentLive4588, `"withdrawnAt":null,"withdrawnReason":null`, `"withdrawnAt":"2026-12-28T10:00:00Z","withdrawnReason":"withdrawn"`, 1) + `}}`
		}
		return ""
	})
}

func bindWorker4588(t *testing.T) func(string) {
	return func(string) {
		dir := os.Getenv(team.GitDirEnv)
		if err := os.WriteFile(filepath.Join(dir, "hadron-team-session.json"), []byte(bindingWithTeamFixture), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func nows(s string) string { return strings.Join(strings.Fields(s), "") }

func consentArgs(args ...string) []string {
	return append([]string{"team", "host", "consent"}, args...)
}

func TestConsentGiveSendsAsThePersonAndSaysWhatItAllows4588(t *testing.T) {
	s := consentSrv4588(t, "", nil)
	r := exec3239(t, s, nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes", "--json")...)
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	if !strings.Contains(r.errOut, "without your token") || !strings.Contains(r.errOut, "until you take it back") {
		t.Errorf("give says what it allows: %q", r.errOut)
	}
	v := s.last("GiveHostLaunchConsent").vars
	if v["hostId"] != "box1" || v["appRef"] == "" {
		t.Errorf("vars %v", v)
	}
	for _, k := range []string{`"id":"c-live"`, `"live":true`, `"already":false`, `"hostId":"box1"`} {
		if !strings.Contains(nows(r.out), k) {
			t.Errorf("--json lacks %s: %s", k, r.out)
		}
	}
	s.assertPersonOnly(t)
}

func TestConsentGiveWhenOneIsLiveSaysSoAndSendsNothing4588(t *testing.T) {
	s := consentSrv4588(t, consentLive4588, nil)
	r := exec3239(t, s, nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes", "--json")...)
	if r.err != nil || !strings.Contains(nows(r.out), `"already":true`) {
		t.Fatalf("%v %s", r.err, r.out)
	}
	for _, op := range s.ops() {
		if op == "GiveHostLaunchConsent" {
			t.Fatal("a live permission was given again")
		}
	}
	// an ended one for the same host does not count: giving again is a new permission
	s2 := consentSrv4588(t, strings.Replace(consentLive4588, `"withdrawnAt":null,"withdrawnReason":null`, `"withdrawnAt":"2026-12-02T09:00:00Z","withdrawnReason":"withdrawn"`, 1), nil)
	r2 := exec3239(t, s2, nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes")...)
	if r2.err != nil || s2.last("GiveHostLaunchConsent").op == "" {
		t.Fatalf("an ended permission blocked a new one: %v", r2.err)
	}
}

func TestConsentNeedsYesOffATerminalAndSendsNothing4588(t *testing.T) {
	s := consentSrv4588(t, "", nil)
	r := exec3239(t, s, nil, consentArgs("give", "box1", "--app", "acme.com:eng")...)
	if r.err == nil || r.code != exitcode.Usage {
		t.Fatalf("code %d err %v", r.code, r.err)
	}
	r = exec3239(t, s, nil, consentArgs("withdraw", "c-live")...)
	if r.err == nil || r.code != exitcode.Usage {
		t.Fatalf("withdraw: code %d err %v", r.code, r.err)
	}
	for _, op := range s.ops() {
		if op == "GiveHostLaunchConsent" || op == "WithdrawHostLaunchConsent" {
			t.Fatalf("%s was sent without confirmation", op)
		}
	}
}

func TestConsentInAWorkersDirectoryRefusesBeforeSendingUnlessAsPerson4588(t *testing.T) {
	for name, args := range map[string][]string{
		"give":     consentArgs("give", "box1", "--app", "acme.com:eng", "--yes"),
		"withdraw": consentArgs("withdraw", "c-live", "--yes"),
		"list":     consentArgs("list"),
	} {
		t.Run(name, func(t *testing.T) {
			s := consentSrv4588(t, consentLive4588, nil)
			r := exec3239(t, s, bindWorker4588(t), args...)
			if r.err == nil || r.code != exitcode.Usage || !strings.Contains(r.err.Error(), "--as-person") {
				t.Fatalf("code %d err %v", r.code, r.err)
			}
			if got := s.ops(); len(got) != 0 {
				t.Fatalf("a refusal sends nothing, sent %v", got)
			}
			// with --as-person it goes, with no worker session on any request
			rows := consentLive4588
			if name == "give" {
				rows = "" // nothing live for box1: give must really send
			}
			s2 := consentSrv4588(t, rows, nil)
			r2 := exec3239(t, s2, bindWorker4588(t), append(append([]string{}, args...), "--as-person")...)
			if r2.err != nil {
				t.Fatalf("--as-person: %v\n%s", r2.err, r2.errOut)
			}
			s2.assertPersonOnly(t)
			if len(s2.ops()) == 0 {
				t.Fatal("--as-person sent nothing")
			}
		})
	}
}

func TestConsentRefusesAnAppKeyBeforeSending4588(t *testing.T) {
	// testFactory sets its own person token, so the App key goes in after it (the setup hook runs after)
	appKey := func(string) { t.Setenv("AMALIT_TOKEN", "hdr_app_0123456789abcdef0123456789abcdef") }
	for _, args := range [][]string{
		consentArgs("give", "box1", "--app", "acme.com:eng", "--yes"),
		consentArgs("withdraw", "c-live", "--yes"),
		consentArgs("list"),
	} {
		s := consentSrv4588(t, "", nil)
		r := exec3239(t, s, appKey, args...)
		if r.err == nil || r.code != exitcode.Forbidden || !strings.Contains(r.err.Error(), "App key") {
			t.Fatalf("%v: code %d err %v", args, r.code, r.err)
		}
		if got := s.ops(); len(got) != 0 {
			t.Fatalf("an App key reached the server: %v", got)
		}
		if strings.Contains(r.errOut+r.out+r.err.Error(), "hdr_app_0123") {
			t.Error("the key is echoed")
		}
	}
}

func TestConsentListShowsEveryRowAndSaysWhenItMayBeCut4588(t *testing.T) {
	s := consentSrv4588(t, consentLive4588+","+consentEnded4588, nil)
	r := exec3239(t, s, nil, consentArgs("list")...)
	if r.err != nil {
		t.Fatal(r.err)
	}
	for _, want := range []string{"c-live", "box1", "ama:app:acme.com:eng", "c-old", "box2", "host-removed", app3239} {
		if !strings.Contains(r.out, want) {
			t.Errorf("list lacks %q:\n%s", want, r.out)
		}
	}
	if strings.Contains(r.out, "older permissions may exist") {
		t.Error("a list under its limit says it was cut")
	}
	if s.last("MyHostLaunchConsents").vars["limit"] != float64(100) {
		t.Errorf("default limit %v", s.last("MyHostLaunchConsents").vars)
	}
	// a list that fills its limit says so
	r = exec3239(t, consentSrv4588(t, consentLive4588+","+consentEnded4588, nil), nil, consentArgs("list", "--limit", "2", "--json")...)
	if r.err != nil || !strings.Contains(nows(r.out), `"mayBeCut":true`) {
		t.Fatalf("%v %s", r.err, r.out)
	}
	r = exec3239(t, consentSrv4588(t, "", nil), nil, consentArgs("list", "--json")...)
	if r.err != nil || !strings.Contains(nows(r.out), `"consents":[]`) || !strings.Contains(nows(r.out), `"mayBeCut":false`) {
		t.Fatalf("empty: %v %s", r.err, r.out)
	}
	for _, bad := range []string{"0", "501", "-1"} {
		if r := exec3239(t, consentSrv4588(t, "", nil), nil, consentArgs("list", "--limit", bad)...); r.err == nil || r.code != exitcode.Usage {
			t.Errorf("--limit %s: code %d err %v", bad, r.code, r.err)
		}
	}
}

func TestConsentWithdrawStatesFinalityAndHandlesAnEndedOne4588(t *testing.T) {
	s := consentSrv4588(t, consentLive4588, nil)
	r := exec3239(t, s, nil, consentArgs("withdraw", "c-live", "--yes", "--json")...)
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	if !strings.Contains(r.errOut, "final") || !strings.Contains(r.errOut, "end at once") {
		t.Errorf("withdraw says what it ends: %q", r.errOut)
	}
	if s.last("WithdrawHostLaunchConsent").vars["id"] != "c-live" || !strings.Contains(nows(r.out), `"live":false`) || !strings.Contains(nows(r.out), `"already":false`) {
		t.Errorf("%v %s", s.last("WithdrawHostLaunchConsent").vars, r.out)
	}
	s.assertPersonOnly(t)
	// already withdrawn: said, nothing sent
	s2 := consentSrv4588(t, consentEnded4588, nil)
	r = exec3239(t, s2, nil, consentArgs("withdraw", "c-old", "--yes", "--json")...)
	if r.err != nil || !strings.Contains(nows(r.out), `"already":true`) {
		t.Fatalf("%v %s", r.err, r.out)
	}
	for _, op := range s2.ops() {
		if op == "WithdrawHostLaunchConsent" {
			t.Fatal("an ended permission was withdrawn again")
		}
	}
}

func TestConsentTypedRefusals4588(t *testing.T) {
	refuse := func(code string) string {
		return `{"errors":[{"message":"x","extensions":{"code":"` + code + `"}}],"data":null}`
	}
	for _, c := range []struct {
		op, code string
		args     []string
		want     int
	}{
		{"GiveHostLaunchConsent", "FORBIDDEN", consentArgs("give", "box1", "--app", "acme.com:eng", "--yes"), exitcode.Forbidden},
		{"GiveHostLaunchConsent", "APP_NOT_FOUND", consentArgs("give", "box1", "--app", "acme.com:eng", "--yes"), exitcode.NotFound},
		{"GiveHostLaunchConsent", "HOST_NOT_FOUND", consentArgs("give", "nope", "--app", "acme.com:eng", "--yes"), exitcode.NotFound},
		{"GiveHostLaunchConsent", "BAD_HOST_LAUNCH_CONSENT_ARGS", consentArgs("give", "bad host", "--app", "acme.com:eng", "--yes"), exitcode.Usage},
		{"WithdrawHostLaunchConsent", "HOST_LAUNCH_CONSENT_NOT_FOUND", consentArgs("withdraw", "c-x", "--yes"), exitcode.NotFound},
		{"WithdrawHostLaunchConsent", "FORBIDDEN", consentArgs("withdraw", "c-x", "--yes"), exitcode.Forbidden},
		{"MyHostLaunchConsents", "FORBIDDEN", consentArgs("list"), exitcode.Forbidden},
	} {
		t.Run(c.op+"/"+c.code, func(t *testing.T) {
			s := consentSrv4588(t, "", map[string]string{c.op: refuse(c.code)})
			r := exec3239(t, s, nil, c.args...)
			if r.err == nil || r.code != c.want {
				t.Fatalf("code %d, want %d: %v", r.code, c.want, r.err)
			}
		})
	}
}

func TestConsentHelpStatesTheNoteAndNeverEchoesAServerMessage4588(t *testing.T) {
	for _, sub := range []string{"give", "list", "withdraw"} {
		r := exec3239(t, consentSrv4588(t, "", nil), nil, consentArgs(sub, "--help")...)
		if r.err != nil || !strings.Contains(r.out, "uses it only once the server accepts") {
			t.Errorf("%s help lacks the not-in-use-yet note: %v\n%s", sub, r.err, r.out)
		}
	}
	// a refusal's server message is not echoed
	s := consentSrv4588(t, "", map[string]string{"GiveHostLaunchConsent": `{"errors":[{"message":"LEAK-` + key3239 + `","extensions":{"code":"FORBIDDEN"}}],"data":null}`})
	r := exec3239(t, s, nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes")...)
	if r.err == nil || strings.Contains(r.err.Error()+r.errOut+r.out, "LEAK") {
		t.Fatalf("server text echoed: %v %q", r.err, r.errOut)
	}
}

// A context that already carries a worker session (a caller above the command attached one) must never reach the
// server from these commands: the permission is the person's, and a session header would make the server refuse it or,
// worse, act for the holder. Run each command with such a context and check no request carries the header.
func TestConsentNeverSendsAWorkerSessionEvenFromAContextThatHasOne4588(t *testing.T) {
	for name, args := range map[string][]string{
		"give":     consentArgs("give", "box1", "--app", "acme.com:eng", "--yes", "--as-person"),
		"withdraw": consentArgs("withdraw", "c-live", "--yes", "--as-person"),
		"list":     consentArgs("list", "--as-person"),
	} {
		t.Run(name, func(t *testing.T) {
			rows := ""
			if name != "give" {
				rows = consentLive4588
			}
			s := consentSrv4588(t, rows, nil)
			teamGitDir(t)
			f, _ := testFactory(t)
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			testConfigHome(t)
			bindWorker4588(t)("")
			root := NewRootCmd(f)
			root.SetArgs(append([]string{"--server", s.url}, args...))
			if err := root.ExecuteContext(api.WithSession(context.Background(), "ses-of-a-worker")); err != nil {
				t.Fatal(err)
			}
			if len(s.ops()) == 0 {
				t.Fatal("nothing was sent")
			}
			s.assertPersonOnly(t)
		})
	}
}

// An impersonation (an admin acting as someone else) is not the person acting as themselves: refused before sending.
func TestConsentRefusesAnImpersonationBeforeSending4588(t *testing.T) {
	s := consentSrv4588(t, "", nil)
	teamGitDir(t)
	f, _ := testFactory(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	testConfigHome(t)
	t.Setenv("AMALIT_TOKEN", "") // an env token would win over the stored impersonation
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"imp":{"sid":"sess-1"},"exp":%d}`, time.Now().Add(time.Hour).Unix())))
	jwt := "e30." + payload + ".sig"
	f.TokenStoreFn = func() store.Store { return memStore{auth.ImpersonationKey(s.url): jwt} }
	for _, args := range [][]string{
		consentArgs("give", "box1", "--app", "acme.com:eng", "--yes"),
		consentArgs("withdraw", "c-live", "--yes"),
		consentArgs("list"),
	} {
		root := NewRootCmd(f)
		root.SetArgs(append([]string{"--server", s.url}, args...))
		err := root.Execute()
		if err == nil || exitCodeFor(err) != exitcode.Forbidden || !strings.Contains(err.Error(), "impersonating") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if got := s.ops(); len(got) != 0 {
		t.Fatalf("an impersonation reached the server: %v", got)
	}
}

func TestConsentGiveIsNotSuppressedByAnotherAppsPermissionOrAFailedPrecheck4588(t *testing.T) {
	// a live permission for the same host id in ANOTHER App is not this App's
	other := strings.Replace(consentLive4588, `"appId":"`+app3239+`"`, `"appId":"capp-another-app"`, 1)
	s := consentSrv4588(t, other, nil)
	r := exec3239(t, s, nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes", "--json")...)
	if r.err != nil || !strings.Contains(nows(r.out), `"already":false`) || s.last("GiveHostLaunchConsent").op == "" {
		t.Fatalf("another App's permission suppressed give: %v\n%s", r.err, r.out)
	}
	// a precheck read that fails is a note; the give still goes
	s2 := consentSrv4588(t, "", map[string]string{"MyHostLaunchConsents": `{"errors":[{"message":"x","extensions":{"code":"INTERNAL_SERVER_ERROR"}}],"data":null}`})
	r = exec3239(t, s2, nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes")...)
	if r.err != nil || s2.last("GiveHostLaunchConsent").op == "" || !strings.Contains(r.errOut, "could not check") {
		t.Fatalf("a failed precheck stopped give: %v %q", r.err, r.errOut)
	}
}

func TestConsentLostAnswerAndOlderServer4588(t *testing.T) {
	s := consentSrv4588(t, "", nil)
	s.down = true // every request but the App lookup answers 503
	r := exec3239(t, s, nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes")...)
	if r.err == nil || r.code != exitcode.Unavailable || !strings.Contains(r.err.Error(), "answer was lost") {
		t.Fatalf("give, lost answer: code %d err %v", r.code, r.err)
	}
	s = consentSrv4588(t, "", nil)
	s.down = true
	r = exec3239(t, s, nil, consentArgs("list")...)
	if r.err == nil || r.code != exitcode.Unavailable || strings.Contains(r.err.Error(), "may or may not") {
		t.Fatalf("list read: code %d err %v (a read has no 'may have happened')", r.code, r.err)
	}
	old := func(op string) map[string]string {
		return map[string]string{op: `{"errors":[{"message":"Cannot query field \"` + strings.ToLower(op[:1]) + op[1:] + `\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`}
	}
	r = exec3239(t, consentSrv4588(t, "", old("GiveHostLaunchConsent")), nil, consentArgs("give", "box1", "--app", "acme.com:eng", "--yes")...)
	if r.err == nil || !strings.Contains(r.err.Error(), "does not have host launch permissions") {
		t.Fatalf("older server: %v", r.err)
	}
}

func TestConsentSanitisesWhatTheServerSends4588(t *testing.T) {
	evil := strings.Replace(consentEnded4588, `"withdrawnReason":"host-removed"`, `"withdrawnReason":"x\u001b[31mRED\u202e"`, 1)
	for _, args := range [][]string{consentArgs("list"), consentArgs("withdraw", "c-old", "--yes")} {
		r := exec3239(t, consentSrv4588(t, evil, nil), nil, args...)
		if r.err != nil {
			t.Fatal(r.err)
		}
		if strings.ContainsAny(r.out, "\x1b\u202e") {
			t.Fatalf("%v printed a control or bidi character: %q", args, r.out)
		}
	}
}

func TestConsentRefusesAWorkerBoundBySessionAloneByWorkerCredentialAndByAgentEnvironment4588(t *testing.T) {
	sessionOnly := strings.Replace(bindingWithTeamFixture, `"workerId":"wkr1",`, ``, 1)
	if strings.Contains(sessionOnly, "workerId") || !strings.Contains(sessionOnly, "sessionId") {
		t.Fatal("fixture")
	}
	bindSessionOnly := func(string) {
		if err := os.WriteFile(filepath.Join(os.Getenv(team.GitDirEnv), "hadron-team-session.json"), []byte(sessionOnly), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := consentSrv4588(t, "", nil)
	r := exec3239(t, s, bindSessionOnly, consentArgs("list")...)
	if r.err == nil || r.code != exitcode.Usage || len(s.ops()) != 0 {
		t.Fatalf("a binding with a session and no worker id: code %d err %v ops %v", r.code, r.err, s.ops())
	}
	wsc := func(string) { t.Setenv("AMALIT_TOKEN", "hdr_wsc_0123456789abcdef0123456789abcdef") }
	s = consentSrv4588(t, "", nil)
	r = exec3239(t, s, wsc, consentArgs("list")...)
	if r.err == nil || r.code != exitcode.Forbidden || len(s.ops()) != 0 {
		t.Fatalf("a worker credential: code %d err %v ops %v", r.code, r.err, s.ops())
	}
	for _, env := range []string{"AMALIT_LAUNCH_GRANT", "AMALIT_LAUNCHED_WORKER", "AMALIT_SESSION_ID", "AMALIT_WORKER_ID"} {
		agent := func(string) { t.Setenv(env, "x") }
		s = consentSrv4588(t, "", nil)
		r = exec3239(t, s, agent, consentArgs("list")...)
		if r.err == nil || r.code != exitcode.Usage || len(s.ops()) != 0 {
			t.Fatalf("%s set, no binding: code %d err %v ops %v", env, r.code, r.err, s.ops())
		}
		s = consentSrv4588(t, "", nil)
		if r = exec3239(t, s, agent, consentArgs("list", "--as-person")...); r.err != nil {
			t.Fatalf("%s with --as-person: %v", env, r.err)
		}
	}
}

// QA of #4596: `list` and `withdraw` take no App and a person runs them from anywhere, so a directory that is not
// inside a git worktree is no binding, not a refusal. An agent's environment there still needs --as-person.
func TestConsentWorksOutsideAGitWorktree4588(t *testing.T) {
	outside := func(string) {
		t.Cleanup(team.SetGitDirRunner(func(context.Context) ([]byte, []byte, error) {
			return nil, []byte("fatal: not a git repository (or any of the parent directories): .git\n"), errors.New("exit status 128")
		}))
		t.Setenv(team.GitDirEnv, "")
		t.Chdir(t.TempDir())
	}
	s := consentSrv4588(t, consentLive4588, nil)
	if r := exec3239(t, s, outside, consentArgs("list", "--json")...); r.err != nil || !strings.Contains(nows(r.out), `"id":"c-live"`) {
		t.Fatalf("list outside a worktree: %v\n%s", r.err, r.errOut)
	}
	if r := exec3239(t, s, outside, consentArgs("withdraw", "c-live", "--yes")...); r.err != nil {
		t.Fatalf("withdraw outside a worktree: %v\n%s", r.err, r.errOut)
	}
	if !strings.Contains(strings.Join(s.ops(), ","), "WithdrawHostLaunchConsent") {
		t.Fatal("nothing was withdrawn")
	}
	agent := func(string) { outside(""); t.Setenv("AMALIT_WORKER_ID", "w1") }
	s2 := consentSrv4588(t, "", nil)
	if r := exec3239(t, s2, agent, consentArgs("list")...); r.err == nil || r.code != exitcode.Usage || len(s2.ops()) != 0 {
		t.Fatalf("an agent environment outside a worktree: code %d err %v ops %v", r.code, r.err, s2.ops())
	}
}

// The cut notes, the withdraw prompt, and every printed field of a hostile server row.
func TestConsentNotesPromptAndHostileFields4588(t *testing.T) {
	// the withdraw prompt names the permission's host and App
	r := exec3239(t, consentSrv4588(t, consentLive4588, nil), nil, consentArgs("withdraw", "c-live", "--yes")...)
	if r.err != nil || !strings.Contains(r.errOut, "host box1") || !strings.Contains(r.errOut, "ama:app:acme.com:eng") {
		t.Fatalf("withdraw prompt: %v %q", r.err, r.errOut)
	}
	// a precheck that read the cap says it may not have seen an older one
	rows := make([]string, 500)
	for i := range rows {
		rows[i] = strings.Replace(consentEnded4588, `"id":"c-old"`, fmt.Sprintf(`"id":"c-%d"`, i), 1)
	}
	full := strings.Join(rows, ",")
	r = exec3239(t, consentSrv4588(t, full, nil), nil, consentArgs("give", "boxN", "--app", "acme.com:eng", "--yes")...)
	if r.err != nil || !strings.Contains(r.errOut, "at least 500 permissions") {
		t.Fatalf("give cut note: %v %q", r.err, r.errOut)
	}
	r = exec3239(t, consentSrv4588(t, full, nil), nil, consentArgs("withdraw", "c-live", "--yes")...)
	if r.err != nil || !strings.Contains(r.errOut, "at least 500 permissions") {
		t.Fatalf("withdraw cut note: %v %q", r.err, r.errOut)
	}
	// every field the server sends is neutralised where it is printed
	evil := `{"id":"c\u001b[31m-evil","appId":"a","appUrn":"urn\u202e","hostId":"h\u001b[2Jost","givenAt":"2026\u001b[0m","withdrawnAt":"w\u202e","withdrawnReason":"r\u001b]0;x\u0007"}`
	for _, args := range [][]string{consentArgs("list"), consentArgs("withdraw", "c\u001b[31m-evil", "--yes")} {
		r := exec3239(t, consentSrv4588(t, evil, nil), nil, args...)
		if strings.ContainsAny(r.out+r.errOut, "\x1b\x07\u202e") {
			t.Fatalf("%v printed a control or bidi character: %q %q", args, r.out, r.errOut)
		}
	}
}
