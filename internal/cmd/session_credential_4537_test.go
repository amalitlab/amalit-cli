package cmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	authpkg "github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// cli#4537: the worker session credential — kept at bind, sent by the session's commands, never shown, and the redeem step.

const (
	secret4537  = "hdr_wsc_TOPSECRETVALUE4537"
	grant4537   = "grant-SECRET-4537"
	person4537  = "hdr_user_test" // testFactory pins AMALIT_TOKEN to this
	hostID4537  = "host-4537"
	sessionBody = `{"id":"s-new","agentId":"agt1","workerId":"wkr1",
	"worker":{"id":"wkr1","name":"Iris","displayName":"Iris","role":"backend-engineer"},"userId":"u-holger","type":"DEVELOPER",
	"repo":null,"branch":null,"prNumber":null,"startedAt":"2026-08-11T10:00:00Z","endedAt":null,
	"host":"mac1","tool":"claude-code","transcriptPath":"/tmp/t.jsonl","llmModel":null`
)

type seen4537 struct{ Op, Auth string }

// recorder4537 forwards every request to a fixture server and records the operation and the Authorization header of each.
func recorder4537(t *testing.T, responses map[string]string) (*httptest.Server, func() []seen4537) {
	t.Helper()
	inner, _ := captureGraphQL(t, responses)
	var mu sync.Mutex
	var calls []seen4537
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var q struct {
			OperationName string `json:"operationName"`
		}
		_ = json.Unmarshal(body, &q)
		if r.Method == http.MethodPost {
			mu.Lock()
			calls = append(calls, seen4537{q.OperationName, r.Header.Get("Authorization")})
			mu.Unlock()
		}
		req, _ := http.NewRequest(r.Method, inner.URL+r.URL.Path, bytes.NewReader(body))
		req.Header = r.Header.Clone()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []seen4537 { mu.Lock(); defer mu.Unlock(); return append([]seen4537(nil), calls...) }
}

func bindFixtures4537(extra map[string]string) map[string]string {
	free := `{"data":{"workers":{"total":2,"items":[` + withLiveness(irisWorkerJSON, "false") + `,` + retiredWorkerJSON + `]}}}`
	m := map[string]string{
		"GetUser": `{"data":{"user":null}}`, "Workers": free, "WorkersRoster": free,
		"TeamSessionsPage": `{"data":{"sessionsPage":{"total":1,"hasMore":false,"items":[` + endedSessionJSON + `]}}}`,
		"TeamMemoryApp":    `{"data":{"memory":{"id":"m1","appId":"capp100000000000000000000"}}}`,
		"Memories":         `{"data":{"memories":{"total":0,"items":[]}}}`,
		"EndTeamSession":   `{"data":{"endSession":{"id":"s-new","endedAt":"2026-08-11T11:00:00Z"}}}`,
	}
	for k, v := range hostResponses() {
		if _, taken := m[k]; !taken {
			m[k] = v
		}
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

type run4537 struct {
	out, errOut string
	err         error
	code        int
}

// exec4537 runs the root command as main does, with the credential store and state isolated for the test.
func exec4537(t *testing.T, server string, args ...string) run4537 {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{}, args...), "--server", server))
	err := root.Execute()
	code := 0
	if err != nil {
		code = renderError(f, err)
	}
	stderr, _ := capturedText(f.IOStreams.ErrOut)
	return run4537{out: out.String(), errOut: stderr, err: err, code: code}
}

func isolate4537(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, k := range []string{sessioncred.EnvSession, sessioncred.EnvCredential, sessioncred.EnvHostID, "AMALIT_LAUNCH_GRANT", "AMALIT_TOKEN"} {
		t.Setenv(k, "")
	}
}

func assertNoSecret4537(t *testing.T, what string, texts ...string) {
	t.Helper()
	for _, s := range texts {
		for _, banned := range []string{secret4537, "TOPSECRETVALUE", grant4537} {
			if strings.Contains(s, banned) {
				t.Errorf("%s carries %q:\n%s", what, banned, s)
			}
		}
	}
}

func dirText4537(t *testing.T, dir string) string {
	t.Helper()
	var sb strings.Builder
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() && !strings.Contains(p, "session-credentials") {
			b, _ := os.ReadFile(p)
			sb.Write(b)
		}
		return nil
	})
	return sb.String()
}

type bound4537 struct {
	run    run4537
	server string
	calls  func() []seen4537
	dir    string
}

func bind4537(t *testing.T, accepted bool, args ...string) bound4537 {
	t.Helper()
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	dir := teamGitDir(t)
	acc := "false"
	if accepted {
		acc = "true"
	}
	srv, calls := recorder4537(t, bindFixtures4537(map[string]string{
		"StartTeamSession": `{"data":{"startSession":` + sessionBody + `,"credential":"` + secret4537 + `","credentialAccepted":` + acc + `}}}`,
	}))
	argv := append([]string{"team", "session", "start", "--as", "Iris", "--tool", "claude-code", "-m", "acme.com::eng-team"}, args...)
	r := exec4537(t, srv.URL, argv...)
	if r.err != nil {
		t.Fatalf("bind: %v\n%s", r.err, r.errOut)
	}
	return bound4537{run: r, server: srv.URL, calls: calls, dir: dir}
}

// The bind keeps the credential, in the store only: the stdout (--json or not), stderr and the worktree binding never carry it,
// and the file is the user's alone.
func TestBindKeepsTheCredentialAndShowsItNowhere4537(t *testing.T) {
	for _, js := range []bool{false, true} {
		args := []string{}
		if js {
			args = append(args, "--json")
		}
		b := bind4537(t, true, args...)
		r, calls, dir := b.run, b.calls(), b.dir
		assertNoSecret4537(t, "stdout", r.out)
		assertNoSecret4537(t, "stderr", r.errOut)
		assertNoSecret4537(t, "the worktree binding", dirText4537(t, dir))
		if !strings.Contains(r.errOut, "runs on its own credential") {
			t.Errorf("the mode must be stated on stderr:\n%s", r.errOut)
		}
		for _, c := range calls {
			if strings.Contains(c.Auth, "hdr_wsc_") {
				t.Errorf("the bind itself must run as its holder, %s sent %q", c.Op, c.Auth)
			}
		}
		st, err := sessioncred.Default()
		if err != nil {
			t.Fatal(err)
		}
		srv := strings.TrimSuffix(strings.TrimSpace(os.Getenv("XDG_STATE_HOME")), "/")
		_ = srv
		found := 0
		_ = filepath.Walk(st.Dir, func(p string, info os.FileInfo, err error) error {
			if err == nil && info.Mode().IsRegular() {
				found++
				if info.Mode().Perm()&0o077 != 0 {
					t.Errorf("record %s is %v: it must be the user's alone", p, info.Mode().Perm())
				}
				b, _ := os.ReadFile(p)
				if !strings.Contains(string(b), secret4537) || !strings.Contains(string(b), `"accepted":true`) {
					t.Errorf("record lacks the credential or the accepted flag: %s", b)
				}
			}
			return nil
		})
		if found != 1 {
			t.Errorf("want one kept record, found %d", found)
		}
	}
}

// The switch is off: the credential is kept but not used, the bind says so, and every command still runs on the person's token.
func TestNotAcceptedCredentialIsKeptNotUsedAndStated4537(t *testing.T) {
	b := bind4537(t, false)
	if !strings.Contains(b.run.errOut, "bind again") || strings.Contains(b.run.errOut, "runs on its own credential") {
		t.Errorf("a not-accepted bind must say the session runs on the person's token and to bind again:\n%s", b.run.errOut)
	}
	assertNoSecret4537(t, "stderr", b.run.errOut)
	r := exec4537(t, b.server, "memory", "ls", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := lastAuth4537(b.calls(), "Memories"); got != "Bearer "+person4537 {
		t.Errorf("with the switch off a command must send the person's token, sent %q", got)
	}
	assertNoSecret4537(t, "stderr", r.errOut)
}

func lastAuth4537(calls []seen4537, op string) string {
	got := "<never sent>"
	for _, c := range calls {
		if c.Op == op {
			got = c.Auth
		}
	}
	return got
}

// An accepted credential is what a bound worktree's commands send; --as-me is the person's own act for one command; and a
// command that is refused under it says so and names the way out.
func TestAcceptedCredentialIsSentAndAsMeSendsThePersonsToken4537(t *testing.T) {
	b := bind4537(t, true)
	r := exec4537(t, b.server, "memory", "ls", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := lastAuth4537(b.calls(), "Memories"); got != "Bearer "+secret4537 {
		t.Errorf("a command in a worker session must send the session's credential, sent %q", got)
	}
	assertNoSecret4537(t, "stdout", r.out)
	assertNoSecret4537(t, "stderr", r.errOut)
	r = exec4537(t, b.server, "memory", "ls", "--json", "--as-me")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := lastAuth4537(b.calls(), "Memories"); got != "Bearer "+person4537 {
		t.Errorf("--as-me must send the person's token, sent %q", got)
	}
}

// S3: a worktree bound to worker B never sends B's credential for a process that names worker A's session.
func TestAnotherWorkersSessionNeverSendsItsCredential4537(t *testing.T) {
	b := bind4537(t, true)
	// worker A's session, kept on this host for this server (only a kept record names the worker the credential is for)
	st, err := sessioncred.Default()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(sessioncred.Record{SessionID: "s-of-worker-A", WorkerID: "wA", AppID: "appA", Server: b.server, Accepted: true, Credential: sessioncred.NewSecret("hdr_wsc_AAAAAAAAAAAAAAAA")}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(sessioncred.EnvSession, "s-of-worker-A")
	t.Setenv(sessioncred.EnvCredential, "hdr_wsc_AAAAAAAAAAAAAAAA")
	r := exec4537(t, b.server, "memory", "ls", "--json")
	if r.err == nil || exitCodeFor(r.err) != 2 {
		t.Fatalf("two sessions of different workers must be refused as a usage error, got %v", r.err)
	}
	for _, c := range b.calls() {
		if c.Op == "Memories" {
			t.Errorf("nothing may be sent when the selector is ambiguous, %s went out with %q", c.Op, c.Auth)
		}
	}
	assertNoSecret4537(t, "stderr", r.errOut)
}

// Outside any worker session nothing changes: no record, no binding, the person's token.
func TestNoWorkerSessionSendsThePersonsToken4537(t *testing.T) {
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	srv, calls := recorder4537(t, bindFixtures4537(nil))
	r := exec4537(t, srv.URL, "memory", "ls", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := lastAuth4537(calls(), "Memories"); got != "Bearer "+person4537 {
		t.Errorf("sent %q", got)
	}
	if strings.Contains(r.errOut, "note:") {
		t.Errorf("a person with no worker session must see no new line: %s", r.errOut)
	}
}

// ---- the redeem step (cli#4537 build conditions 1-6) ----

func redeemEnv4537(t *testing.T, host string) {
	t.Helper()
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	t.Setenv("AMALIT_LAUNCH_GRANT", grant4537)
	t.Setenv(sessioncred.EnvHostID, host)
	teamGitDir(t)
}

func redeemFixtures4537(redeem string) map[string]string {
	m := bindFixtures4537(map[string]string{
		"RedeemLaunchGrant": redeem,
		"StartTeamSession":  `{"data":{"startSession":` + sessionBody + `,"credential":null,"credentialAccepted":false}}}`,
	})
	m["GetTeamWorker"] = `{"data":{"worker":` + irisWorkerJSON + `}}`
	return m
}

func redeemAnswerWith4537(accepted bool) string {
	acc := "false"
	if accepted {
		acc = "true"
	}
	return `{"data":{"redeemLaunchGrant":` + sessionBody + `,"credential":"` + secret4537 + `","credentialAccepted":` + acc + `}}}`
}

func count4537(calls []seen4537, op string) (n int) {
	for _, c := range calls {
		if c.Op == op {
			n++
		}
	}
	return n
}

func redeemAnswer4537() string { return redeemAnswerWith4537(true) }

// 1 and 6: the redeem sends no Authorization header though a token is available; the host id rides with the grant; the
// credential and the grant are in no output, JSON or text.
func TestRedeemSendsNoBearerAndLeaksNothing4537(t *testing.T) {
	for _, js := range []bool{false, true} {
		redeemEnv4537(t, hostID4537)
		srv, calls := recorder4537(t, redeemFixtures4537(redeemAnswer4537()))
		args := []string{"team", "session", "start", "-m", "acme.com::eng-team"}
		if js {
			args = append(args, "--json")
		}
		r := exec4537(t, srv.URL, args...)
		if r.err != nil {
			t.Fatalf("redeem start: %v\n%s", r.err, r.errOut)
		}
		for _, c := range calls() {
			if c.Op == "RedeemLaunchGrant" && c.Auth != "" {
				t.Errorf("the redeem must carry no Authorization header at all, sent %q", c.Auth)
			}
		}
		if count4537(calls(), "RedeemLaunchGrant") != 1 || count4537(calls(), "StartTeamSession") != 0 {
			t.Errorf("want one redeem and no startSession, got %v", calls())
		}
		assertNoSecret4537(t, "stdout", r.out)
		assertNoSecret4537(t, "stderr", r.errOut)
		if strings.Contains(r.errOut, "AMALIT_LAUNCH_GRANT=") {
			t.Errorf("the grant variable must not be echoed")
		}
	}
}

// Condition 3: no host id from the host, nothing to redeem with, and the start goes as it always did (the holder's token).
func TestNoHostIDStartsWithTheHoldersToken4537(t *testing.T) {
	redeemEnv4537(t, "")
	srv, calls := recorder4537(t, redeemFixtures4537(redeemAnswer4537()))
	r := exec4537(t, srv.URL, "team", "session", "start", "-m", "acme.com::eng-team")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	if count4537(calls(), "RedeemLaunchGrant") != 0 || lastAuth4537(calls(), "StartTeamSession") != "Bearer "+person4537 {
		t.Errorf("want a plain start on the holder's token, got %v", calls())
	}
}

// Condition 4: the switch is off. The start falls back to the holder's token and says so.
func TestRedeemUnavailableFallsBackStatedNotSilent4537(t *testing.T) {
	redeemEnv4537(t, hostID4537)
	unavailable := `{"errors":[{"message":"redeem is not available","extensions":{"code":"LAUNCH_REDEEM_UNAVAILABLE"}}],"data":null}`
	srv, calls := recorder4537(t, redeemFixtures4537(unavailable))
	r := exec4537(t, srv.URL, "team", "session", "start", "-m", "acme.com::eng-team")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	if count4537(calls(), "StartTeamSession") != 1 || lastAuth4537(calls(), "StartTeamSession") != "Bearer "+person4537 {
		t.Errorf("want the fallback start on the holder's token, got %v", calls())
	}
	if !strings.Contains(r.errOut, "your own token") {
		t.Errorf("the fallback must be stated:\n%s", r.errOut)
	}
}

// Condition 4: any other refusal ends the start with its reason. The holder's token is no way around a host the holder never
// gave permission for.
func TestRedeemRefusalEndsTheStartWithNoFallback4537(t *testing.T) {
	for _, code := range []string{"NO_HOST_PERMISSION", "LAUNCH_GRANT_INVALID", "LAUNCH_REFUSED", "REDEEM_TAKES_NO_BEARER"} {
		redeemEnv4537(t, hostID4537)
		refused := `{"errors":[{"message":"refused: ` + code + `","extensions":{"code":"` + code + `"}}],"data":null}`
		srv, calls := recorder4537(t, redeemFixtures4537(refused))
		r := exec4537(t, srv.URL, "team", "session", "start", "-m", "acme.com::eng-team")
		if r.err == nil {
			t.Fatalf("%s: the start must fail", code)
		}
		if count4537(calls(), "StartTeamSession") != 0 {
			t.Errorf("%s: no fallback start may follow a refusal, got %v", code, calls())
		}
		assertNoSecret4537(t, code+" stderr", r.errOut, r.err.Error())
	}
}

// Condition 5: a lost answer is not a refusal. One redeem, no second start, no fallback, and the outcome is said unknown.
func TestRedeemLostAnswerIsUnknownAndNotRetried4537(t *testing.T) {
	redeemEnv4537(t, hostID4537)
	inner, _ := captureGraphQL(t, redeemFixtures4537(redeemAnswer4537()))
	var mu sync.Mutex
	counts := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var q struct {
			OperationName string `json:"operationName"`
		}
		_ = json.Unmarshal(body, &q)
		mu.Lock()
		counts[q.OperationName]++
		mu.Unlock()
		if q.OperationName == "RedeemLaunchGrant" {
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close() // the answer never arrives
			return
		}
		req, _ := http.NewRequest(r.Method, inner.URL+r.URL.Path, bytes.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	r := exec4537(t, srv.URL, "team", "session", "start", "-m", "acme.com::eng-team")
	if r.err == nil {
		t.Fatal("a lost answer must fail the start")
	}
	mu.Lock()
	defer mu.Unlock()
	if counts["RedeemLaunchGrant"] != 1 || counts["StartTeamSession"] != 0 {
		t.Errorf("want exactly one redeem and no start, got %v", counts)
	}
	if !strings.Contains(r.err.Error(), "may be spent") || exitCodeFor(r.err) != exitcode.Unavailable {
		t.Errorf("the outcome must be reported unknown (exit %d): %v", exitcode.Unavailable, r.err)
	}
	assertNoSecret4537(t, "the error", r.err.Error(), r.errOut)
}

// --as-me wins even where the environment names the session: the credential in the environment is never sent for the command.
func TestAsMeBeatsAnEnvironmentSession4537(t *testing.T) {
	b := bind4537(t, true)
	t.Setenv(sessioncred.EnvSession, "s-new")
	t.Setenv(sessioncred.EnvCredential, secret4537)
	r := exec4537(t, b.server, "memory", "ls", "--json", "--as-me")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := lastAuth4537(b.calls(), "Memories"); got != "Bearer "+person4537 {
		t.Errorf("--as-me must send the person's token, sent %q", got)
	}
}

// A live impersonation (an admin's deliberate read-only state) outranks the session credential: sending the worker's credential
// instead would change who acts. Dropping the precedence turns this red.
func TestImpersonationOutranksTheSessionCredential4537(t *testing.T) {
	b := bind4537(t, true)
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d,"imp":{"sid":"x","act":"a","org":"o"}}`, time.Now().Add(time.Hour).Unix())))
	imp := "e30." + payload + ".sig"
	f, _ := testFactory(t)
	t.Setenv("AMALIT_TOKEN", "")
	f.TokenStoreFn = func() store.Store { return memStore{authpkg.ImpersonationKey(b.server): imp} }
	root := NewRootCmd(f)
	root.SetArgs([]string{"memory", "ls", "--json", "--server", b.server})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := lastAuth4537(b.calls(), "Memories"); got != "Bearer "+imp {
		t.Errorf("an impersonation must outrank the session credential, sent %q", got)
	}
}

// A redeemed start renders the bind's own briefing, as a plain start does (the boundWorker prompt is not dropped).
func TestRedeemKeepsTheBoundWorkersBriefing4537(t *testing.T) {
	redeemEnv4537(t, hostID4537)
	answer := `{"data":{"redeemLaunchGrant":` + sessionBody + `,"credential":"` + secret4537 + `","credentialAccepted":true,"boundWorker":{"prompt":"BRIEFING-4537-TEXT"}}}}`
	srv, _ := recorder4537(t, redeemFixtures4537(answer))
	r := exec4537(t, srv.URL, "team", "session", "start", "--as", "Iris", "--launch-grant", grant4537, "-m", "acme.com::eng-team")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	if !strings.Contains(r.out+r.errOut, "BRIEFING-4537-TEXT") || strings.Contains(r.errOut, "may show the previous session's model") {
		t.Errorf("the redeemed bind's own briefing must be shown:\n%s\n%s", r.out, r.errOut)
	}
}

// A server that HAS the operation but rejects what was sent is a refusal, not "no redeem": no fallback to the holder's token.
func TestRedeemInputValidationErrorIsNotAFallback4537(t *testing.T) {
	redeemEnv4537(t, hostID4537)
	bad := `{"errors":[{"message":"Cannot query field \"redeemLaunchGrant\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Field \"hostId\" is not defined by type \"RedeemLaunchGrantInput\".","extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`
	srv, calls := recorder4537(t, redeemFixtures4537(bad))
	r := exec4537(t, srv.URL, "team", "session", "start", "-m", "acme.com::eng-team")
	if r.err == nil || count4537(calls(), "StartTeamSession") != 0 {
		t.Errorf("want a failed start with no fallback, got err=%v calls=%v", r.err, calls())
	}
}

// An older server reports BOTH the missing operation and the missing input type, as validation errors: still "no redeem", so the
// start falls back to the holder's token and says so.
func TestRedeemOnAnOldServerFallsBack4537(t *testing.T) {
	redeemEnv4537(t, hostID4537)
	old := `{"errors":[{"message":"Cannot query field \"redeemLaunchGrant\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Unknown type \"RedeemLaunchGrantInput\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`
	srv, calls := recorder4537(t, redeemFixtures4537(old))
	r := exec4537(t, srv.URL, "team", "session", "start", "-m", "acme.com::eng-team")
	if r.err != nil || count4537(calls(), "StartTeamSession") != 1 || !strings.Contains(r.errOut, "your own token") {
		t.Errorf("an old server must fall back, stated: err=%v calls=%v\n%s", r.err, calls(), r.errOut)
	}
}

// Ending the session drops its kept credential.
func TestSessionEndDropsTheKeptCredential4537(t *testing.T) {
	b := bind4537(t, true)
	st, err := sessioncred.Default()
	if err != nil {
		t.Fatal(err)
	}
	count := func() (n int) {
		_ = filepath.Walk(st.Dir, func(p string, info os.FileInfo, err error) error {
			if err == nil && info.Mode().IsRegular() {
				n++
			}
			return nil
		})
		return n
	}
	if count() != 1 {
		t.Fatalf("want one kept record before the end, got %d", count())
	}
	r := exec4537(t, b.server, "team", "session", "end")
	if got := count(); got != 0 {
		t.Errorf("the record must be dropped when its session ends (stdout %q stderr %q err %v)", r.out, r.errOut, r.err)
	}
}

// Only an envelope that rejects redeemLaunchGrant ITSELF is "no redeem": a rejection of just the input type (the operation
// exists, what was sent was refused) is a refusal with no fallback.
func TestRedeemInputTypeAloneIsNotAFallback4537(t *testing.T) {
	redeemEnv4537(t, hostID4537)
	only := `{"errors":[{"message":"Unknown type \"RedeemLaunchGrantInput\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`
	srv, calls := recorder4537(t, redeemFixtures4537(only))
	r := exec4537(t, srv.URL, "team", "session", "start", "-m", "acme.com::eng-team")
	if r.err == nil || count4537(calls(), "StartTeamSession") != 0 {
		t.Errorf("want a failed start with no fallback, got err=%v calls=%v", r.err, calls())
	}
}

// A host-launched agent with NO login at all (no AMALIT_TOKEN, an empty token store) still binds: the redeem needs none, and the
// rest of the bind and the commands after it run on the session's own credential. No call carries any other bearer.
func TestRedeemBindsWithNoLoginAtAll4537(t *testing.T) {
	redeemEnv4537(t, hostID4537)
	srv, calls := recorder4537(t, redeemFixtures4537(redeemAnswer4537()))
	run := func(args ...string) run4537 {
		f, out := testFactory(t)
		t.Setenv("AMALIT_TOKEN", "") // testFactory pins one; this host has none, and memStore{} holds no login
		root := NewRootCmd(f)
		root.SetArgs(append(append([]string{}, args...), "--server", srv.URL))
		err := root.Execute()
		code := 0
		if err != nil {
			code = renderError(f, err)
		}
		stderr, _ := capturedText(f.IOStreams.ErrOut)
		return run4537{out: out.String(), errOut: stderr, err: err, code: code}
	}
	r := run("team", "session", "start") // no -m: resolving a team memory is a read that needs a login
	if r.err != nil {
		t.Fatalf("a launched agent with no login must bind through the redeem: %v\n%s", r.err, r.errOut)
	}
	for _, c := range calls() {
		if c.Op == "RedeemLaunchGrant" && c.Auth != "" {
			t.Errorf("the redeem must send no bearer, sent %q", c.Auth)
		}
		if c.Op != "RedeemLaunchGrant" && c.Auth != "Bearer "+secret4537 {
			t.Errorf("%s carried a bearer that is not the session's: %q", c.Op, c.Auth)
		}
	}
	assertNoSecret4537(t, "stdout", r.out)
	assertNoSecret4537(t, "stderr", r.errOut)
	if r2 := run("memory", "ls", "--json"); r2.err != nil {
		t.Fatalf("a bound agent with no login must run its commands on the credential: %v\n%s", r2.err, r2.errOut)
	}
	if got := lastAuth4537(calls(), "Memories"); got != "Bearer "+secret4537 {
		t.Errorf("the command must send the session's credential, sent %q", got)
	}
}

// A bind runs as the person even in a worktree already bound to a session whose credential is accepted: it never sends the
// credential of the session it replaces.
func TestABindNeverRunsOnTheCredentialItReplaces4537(t *testing.T) {
	b := bind4537(t, true)
	r := exec4537(t, b.server, "team", "session", "start", "--as", "Iris", "--tool", "claude-code", "--force", "-m", "acme.com::eng-team")
	if r.err != nil {
		t.Fatalf("second bind: %v\n%s", r.err, r.errOut)
	}
	for _, c := range b.calls() {
		if strings.Contains(c.Auth, "hdr_wsc_") {
			t.Errorf("%s ran on the session credential: %q", c.Op, c.Auth)
		}
	}
}

// The redeem succeeded but the credential cannot be used and there is no login: the session is bound on the server, so the
// start says so plainly with the session id instead of failing a later call with a sign-in error. Nothing else is sent.
func TestRedeemNotAcceptedWithNoLoginNamesTheBoundSession4537(t *testing.T) {
	redeemEnv4537(t, hostID4537)
	srv, calls := recorder4537(t, redeemFixtures4537(redeemAnswerWith4537(false)))
	f, _ := testFactory(t)
	t.Setenv("AMALIT_TOKEN", "")
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--server", srv.URL})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "s-new") || !strings.Contains(err.Error(), "bound on the server") {
		t.Fatalf("want an error naming the bound session s-new, got %v", err)
	}
	if n := len(calls()); n != 1 || calls()[0].Op != "RedeemLaunchGrant" {
		t.Errorf("only the redeem may have been sent, got %v", calls())
	}
	assertNoSecret4537(t, "the error", err.Error())
}

// Using a record refreshes it, so the prune (which ages by modification time) never takes a session that is in use.
func TestUsingAKeptRecordRefreshesIt4537(t *testing.T) {
	b := bind4537(t, true)
	st, err := sessioncred.Default()
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	if err := filepath.Walk(st.Dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			files = append(files, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("want exactly one kept record, found %v", files)
	}
	file := files[0]
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	if r := exec4537(t, b.server, "memory", "ls", "--json"); r.err != nil {
		t.Fatal(r.err)
	}
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(fi.ModTime()) > time.Hour {
		t.Errorf("a record in use must be refreshed, its time is still %v", fi.ModTime())
	}
}

// --as-person (team host issue/consent, worker onboard) is the person's own act in a bound worktree: it sends the holder's token,
// never the worker's credential, which the server refuses for these acts (amalit-cli#4596 builds on this).
func TestAsPersonSendsTheHoldersTokenInABoundWorktree4537(t *testing.T) {
	b := bind4537(t, true)
	r := exec4537(t, b.server, "team", "host", "issue", "worktree.remove", "--host", "orca1", "--worker", "Jonas", "--arg", "worktree=jonas-3", "--as-person", "--app", "acme.com:team")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	if got := lastAuth4537(b.calls(), "IssueHostOperation"); got != "Bearer "+person4537 {
		t.Errorf("--as-person must send the person's token, sent %q", got)
	}
}

// Peter's ruling on BLIND F2: a server that rejects the credential fields at validation gets the same bind once more without
// them (nothing ran the first time), stated; a refusal of any other kind is not retried.
func TestBindRetriesWithoutTheCredentialFieldsOnAnOldServer4537(t *testing.T) {
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	inner, _ := captureGraphQL(t, bindFixtures4537(map[string]string{"StartTeamSession": `{"data":{"startSession":` + sessionBody + `}}}`}))
	var mu sync.Mutex
	var queries []string
	reject := `{"errors":[{"message":"Cannot query field \"credential\" on type \"Session\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"credentialAccepted\" on type \"Session\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`
	other := `{"errors":[{"message":"worker is held","extensions":{"code":"WORKER_HELD"}}],"data":null}`
	for _, mode := range []string{"validation", "other"} {
		queries = nil
		teamGitDir(t) // a fresh worktree per case: a bind from the first would name its server
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			var q struct {
				OperationName string `json:"operationName"`
				Query         string `json:"query"`
			}
			_ = json.Unmarshal(body, &q)
			if q.OperationName == "StartTeamSession" {
				mu.Lock()
				queries = append(queries, q.Query)
				mu.Unlock()
				if strings.Contains(q.Query, "credentialAccepted") {
					w.Header().Set("Content-Type", "application/json")
					if mode == "validation" {
						_, _ = w.Write([]byte(reject))
					} else {
						_, _ = w.Write([]byte(other))
					}
					return
				}
			}
			req, _ := http.NewRequest(r.Method, inner.URL+r.URL.Path, bytes.NewReader(body))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.Copy(w, resp.Body)
		}))
		t.Cleanup(srv.Close)
		r := exec4537(t, srv.URL, "team", "session", "start", "--as", "Iris", "--tool", "claude-code", "-m", "acme.com::eng-team")
		mu.Lock()
		n := len(queries)
		mu.Unlock()
		switch mode {
		case "validation":
			if r.err != nil || n != 2 || strings.Contains(queries[1], "credential") || !strings.Contains(r.errOut, "your own token") {
				t.Errorf("want one retry without the fields, stated: err=%v requests=%d\n%s", r.err, n, r.errOut)
			}
		case "other":
			if r.err == nil || n != 1 {
				t.Errorf("another refusal must not be retried: err=%v requests=%d", r.err, n)
			}
		}
	}
}
