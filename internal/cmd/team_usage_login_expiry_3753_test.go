package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// cli#3753: `team usage collect` reports each claude login's lapse time.
// Every login here is a fixture; the sentinels stand for the secrets a real
// .credentials.json holds and may appear nowhere outside it.

const (
	sentinelAccess  = "SENTINEL-ACCESS-TOKEN-3753"
	sentinelRefresh = "SENTINEL-REFRESH-TOKEN-3753"
	sentinelOther   = "SENTINEL-OTHER-3753"

	lapseMs  = "1798761600123" // 2027-01-01T00:00:00.123Z
	lapseRFC = "2027-01-01T00:00:00.123Z"
	accessMs = "1793480000000" // the short-lived token's expiry: never used
)

func loginJSON(expiry string) string {
	return `{"claudeAiOauth":{"accessToken":"` + sentinelAccess + `","refreshToken":"` + sentinelRefresh + `","expiresAt":` + accessMs +
		`,"refreshTokenExpiresAt":` + expiry + `,"accountUuid":"` + sentinelOther + `"},"mcpOAuth":{"x":{"accessToken":"` + sentinelOther + `"}}}`
}

type loginServer struct {
	mu      sync.Mutex
	ops     []string
	bodies  []string
	creates []map[string]any
	reports []map[string]any
	// reportErr, when set for a label, is the GraphQL error code answered.
	reportErr map[string]string
	appID     string // "" answers a memory with no App
	appErr    bool
}

func newLoginServer(t *testing.T) (*httptest.Server, *loginServer) {
	t.Helper()
	s := &loginServer{appID: "app-of-memory", reportErr: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.ops = append(s.ops, body.OperationName)
		s.bodies = append(s.bodies, string(raw))
		w.Header().Set("Content-Type", "application/json")
		switch body.OperationName {
		case "CreateObject":
			s.creates = append(s.creates, body.Variables)
			_, _ = w.Write([]byte(`{"data":{"createObject":{"id":"obj"}}}`))
		case "FindObjects":
			_, _ = w.Write([]byte(noObjects))
		case "TeamMemoryApp":
			switch {
			case s.appErr:
				_, _ = w.Write([]byte(`{"errors":[{"message":"` + sentinelOther + `","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`))
			case s.appID == "":
				_, _ = w.Write([]byte(`{"data":{"memory":{"id":"m","appId":null}}}`))
			default:
				_, _ = w.Write([]byte(`{"data":{"memory":{"id":"m","appId":"` + s.appID + `"}}}`))
			}
		case "ReportAccountLoginExpiry":
			in, _ := body.Variables["input"].(map[string]any)
			s.reports = append(s.reports, in)
			label, _ := in["label"].(string)
			if code := s.reportErr[label]; code != "" {
				_, _ = w.Write([]byte(`{"errors":[{"message":"server words ` + sentinelOther + `","extensions":{"code":"` + code + `"}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"reportAccountLoginExpiry":{"label":"x"}}}`))
		default:
			t.Errorf("unexpected operation %q", body.OperationName)
			_, _ = w.Write([]byte(`{"errors":[{"message":"unexpected"}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

// loginAccount is one configured account; creds "" writes no login file.
type loginAccount struct{ label, family, creds string }

// loginFixture lays out the accounts and returns the config and each config dir.
func loginFixture(t *testing.T, accts ...loginAccount) (string, map[string]string) {
	t.Helper()
	root := t.TempDir()
	dirs := map[string]string{}
	cfg := "memory: hrn:mem:acme.com:team\nhost: orca-1\naccounts:\n"
	for _, a := range accts {
		dir := filepath.Join(root, a.label)
		if err := os.MkdirAll(filepath.Join(dir, "hadron-usage"), 0o755); err != nil {
			t.Fatal(err)
		}
		if a.creds != "" {
			// codex keeps its login in auth.json: give it both names, so a
			// read of either would be seen.
			for _, n := range []string{".credentials.json", "auth.json"} {
				if err := os.WriteFile(filepath.Join(dir, n), []byte(a.creds), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		dirs[a.label] = dir
		cfg += "  - label: " + a.label + "\n    configDir: " + dir + "\n    family: " + a.family + "\n"
	}
	p := filepath.Join(root, "usage.yaml")
	if err := os.WriteFile(p, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return p, dirs
}

func runLoginCollect(t *testing.T, srv *httptest.Server, cfg string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	f, out := testFactory(t)
	var errBuf bytes.Buffer
	f.IOStreams.ErrOut = &errBuf
	root := NewRootCmd(f)
	root.SetErr(&errBuf)
	root.SetArgs(append([]string{"team", "usage", "collect", "--config", cfg, "--server", srv.URL}, args...))
	err = root.Execute()
	return out.String(), errBuf.String(), err
}

func noSecrets(t *testing.T, s *loginServer, texts ...string) {
	t.Helper()
	for _, txt := range append(append([]string{}, texts...), s.bodies...) {
		for _, secret := range []string{sentinelAccess, sentinelRefresh, sentinelOther, accessMs} {
			if strings.Contains(txt, secret) {
				t.Errorf("leaks %s: %s", secret, txt)
			}
		}
	}
}

func TestUsageCollectReportsTheExactClaudeLapse3753(t *testing.T) {
	for name, tc := range map[string]struct{ ms, want string }{
		"future, to the millisecond": {lapseMs, lapseRFC},
		"past, reported as read":     {"1760000000000", "2025-10-09T08:53:20.000Z"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _ := loginFixture(t, loginAccount{"acct-a", "claude", loginJSON(tc.ms)})
			srv, s := newLoginServer(t)
			out, errOut, err := runLoginCollect(t, srv, cfg, "--json")
			if err != nil {
				t.Fatal(err)
			}
			want := []map[string]any{{"appRef": "app-of-memory", "label": "acct-a", "host": "orca-1", "family": "claude", "expiresAt": tc.want}}
			if !reflect.DeepEqual(s.reports, want) {
				t.Errorf("reports:\n got %v\nwant %v", s.reports, want)
			}
			// The names are the ones on the same pass's snapshot.
			if len(s.creates) != 1 || len(s.reports) != 1 {
				t.Fatalf("want one snapshot and one report, got %d and %d", len(s.creates), len(s.reports))
			}
			rec := fieldsOf(t, s.creates[0])
			for _, k := range []string{"label", "host", "family"} {
				if rec[k] != s.reports[0][k] {
					t.Errorf("%s: snapshot %v, report %v", k, rec[k], s.reports[0][k])
				}
			}
			var dto struct {
				LoginExpiry []map[string]any `json:"loginExpiry"`
			}
			if err := json.Unmarshal([]byte(out), &dto); err != nil {
				t.Fatal(err)
			}
			if w := []map[string]any{{"label": "acct-a", "status": "reported", "expiresAt": tc.want}}; !reflect.DeepEqual(dto.LoginExpiry, w) {
				t.Errorf("loginExpiry: got %v want %v", dto.LoginExpiry, w)
			}
			noSecrets(t, s, out, errOut)
		})
	}
}

// Nothing to report: no request, no App read, and the usage records as before.
func TestUsageCollectReportsNoLoginExpiry3753(t *testing.T) {
	ended := func(s string) string {
		return strings.Replace(s, `"accessToken"`, `"loginEnded":true,"accessToken"`, 1)
	}
	endedTop := strings.Replace(loginJSON(lapseMs), `{"claudeAiOauth"`, `{"loginEnded":null,"claudeAiOauth"`, 1)
	for name, tc := range map[string]struct {
		family, creds, status string
		logged                bool
	}{
		"codex":                      {"codex", loginJSON(lapseMs), "", false},
		"glm":                        {"glm", loginJSON(lapseMs), "", false},
		"no login file":              {"claude", "", "none", false},
		"no claudeAiOauth":           {"claude", `{"mcpOAuth":{"t":"` + sentinelOther + `"}}`, "none", false},
		"loginEnded in the login":    {"claude", ended(loginJSON(lapseMs)), "none", false},
		"loginEnded beside it":       {"claude", endedTop, "none", false},
		"malformed file":             {"claude", `{"claudeAiOauth": ` + sentinelAccess, "unreadable", true},
		"no refreshTokenExpiresAt":   {"claude", `{"claudeAiOauth":{"accessToken":"` + sentinelAccess + `","expiresAt":` + accessMs + `}}`, "unreadable", true},
		"lapse is a string":          {"claude", loginJSON(`"` + sentinelOther + `"`), "unreadable", true},
		"lapse in seconds":           {"claude", loginJSON("1798761600"), "unreadable", true},
		"lapse beyond the year 2100": {"claude", loginJSON("99999999999999"), "unreadable", true},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _ := loginFixture(t, loginAccount{"acct-a", tc.family, tc.creds})
			srv, s := newLoginServer(t)
			out, errOut, err := runLoginCollect(t, srv, cfg, "--json")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(s.ops, []string{"CreateObject"}) {
				t.Errorf("want only the snapshot write, got %v", s.ops)
			}
			var dto struct {
				LoginExpiry []map[string]any `json:"loginExpiry"`
			}
			if err := json.Unmarshal([]byte(out), &dto); err != nil {
				t.Fatal(err)
			}
			want := []map[string]any{}
			if tc.status != "" {
				want = append(want, map[string]any{"label": "acct-a", "status": tc.status})
			}
			if !reflect.DeepEqual(dto.LoginExpiry, want) {
				t.Errorf("loginExpiry: got %v want %v", dto.LoginExpiry, want)
			}
			if tc.logged != strings.Contains(errOut, "acct-a: login expiry could not be read; not reported") {
				t.Errorf("stderr (logged want %v): %q", tc.logged, errOut)
			}
			noSecrets(t, s, out, errOut)
		})
	}
}

// A link or a directory where the login file should be is never followed.
func TestUsageCollectNeverFollowsALinkedLogin3753(t *testing.T) {
	cfg, dirs := loginFixture(t, loginAccount{"linked", "claude", loginJSON(lapseMs)}, loginAccount{"dir", "claude", ""})
	p := filepath.Join(dirs["linked"], ".credentials.json")
	if err := os.Rename(p, p+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p+".real", p); err != nil {
		t.Skip("no symlinks")
	}
	if err := os.Mkdir(filepath.Join(dirs["dir"], ".credentials.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv, s := newLoginServer(t)
	out, errOut, err := runLoginCollect(t, srv, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.reports) != 0 || len(s.creates) != 2 {
		t.Errorf("reports %v, %d snapshots", s.reports, len(s.creates))
	}
	for _, l := range []string{"linked", "dir"} {
		if !strings.Contains(errOut, l+": login expiry could not be read; not reported") {
			t.Errorf("%s not logged: %q", l, errOut)
		}
	}
	noSecrets(t, s, out, errOut)
}

// A refused report is logged by label and reason class; the next account is
// still reported, and the exit status and the records do not change.
func TestUsageCollectReportFailureNeverFailsTheCollect3753(t *testing.T) {
	accts := []loginAccount{{"acct-a", "claude", loginJSON(lapseMs)}, {"acct-b", "claude", loginJSON(lapseMs)}}
	cfg, _ := loginFixture(t, accts...)
	okSrv, okS := newLoginServer(t)
	if _, _, err := runLoginCollect(t, okSrv, cfg); err != nil {
		t.Fatal(err)
	}
	srv, s := newLoginServer(t)
	s.reportErr["acct-a"] = "APP_NOT_FOUND"
	out, errOut, err := runLoginCollect(t, srv, cfg, "--json")
	if err != nil {
		t.Fatalf("a refused report failed the collect: %v", err)
	}
	if len(s.reports) != 2 {
		t.Errorf("want both accounts tried, got %v", s.reports)
	}
	for i := range okS.creates {
		a, b := fieldsOf(t, okS.creates[i]), fieldsOf(t, s.creates[i])
		delete(a, "observedAt")
		delete(b, "observedAt")
		if !reflect.DeepEqual(a, b) {
			t.Errorf("record changed: %v vs %v", a, b)
		}
	}
	if !strings.Contains(errOut, "acct-a: login expiry not reported (APP_NOT_FOUND)") || strings.Contains(errOut, "acct-b") {
		t.Errorf("stderr: %q", errOut)
	}
	if !strings.Contains(out, `"reason": "APP_NOT_FOUND"`) {
		t.Errorf("json has no reason: %s", out)
	}
	noSecrets(t, s, out, errOut)
}

// A code that is not a plain server code is never printed.
func TestUsageCollectReportFailureWithoutAPlainCode3753(t *testing.T) {
	cfg, _ := loginFixture(t, loginAccount{"acct-a", "claude", loginJSON(lapseMs)})
	srv, s := newLoginServer(t)
	s.reportErr["acct-a"] = "odd " + sentinelOther
	out, errOut, err := runLoginCollect(t, srv, cfg, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut, "acct-a: login expiry not reported (request-failed)") {
		t.Errorf("stderr: %q", errOut)
	}
	noSecrets(t, s, out, errOut)
}

// A host key may not report: said once, and no further account is tried.
func TestUsageCollectHostKeyReportsNoExpiryAndSaysSo3753(t *testing.T) {
	cfg, _ := loginFixture(t, loginAccount{"acct-a", "claude", loginJSON(lapseMs)}, loginAccount{"acct-b", "claude", loginJSON(lapseMs)})
	srv, s := newLoginServer(t)
	s.reportErr["acct-a"] = "ACCOUNT_LOGIN_NOT_PERMITTED"
	out, errOut, err := runLoginCollect(t, srv, cfg, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.reports) != 1 || len(s.creates) != 2 {
		t.Errorf("%d reports, %d snapshots", len(s.reports), len(s.creates))
	}
	if strings.Count(errOut, "a host key may not report a login's expiry; none reported") != 1 {
		t.Errorf("stderr: %q", errOut)
	}
	if strings.Count(out, `"reason": "ACCOUNT_LOGIN_NOT_PERMITTED"`) != 2 {
		t.Errorf("both accounts carry the reason: %s", out)
	}
	noSecrets(t, s, out, errOut)
}

// The App is the usage memory's own; without one nothing is sent.
func TestUsageCollectNeedsTheMemorysApp3753(t *testing.T) {
	for name, tc := range map[string]struct {
		set    func(*loginServer)
		reason string
	}{
		"memory has no App": {func(s *loginServer) { s.appID = "" }, "memory-has-no-app"},
		"App read fails":    {func(s *loginServer) { s.appErr = true }, "INTERNAL_SERVER_ERROR"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _ := loginFixture(t, loginAccount{"acct-a", "claude", loginJSON(lapseMs)})
			srv, s := newLoginServer(t)
			tc.set(s)
			out, errOut, err := runLoginCollect(t, srv, cfg, "--json")
			if err != nil {
				t.Fatal(err)
			}
			if len(s.reports) != 0 || len(s.creates) != 1 {
				t.Errorf("%d reports, %d snapshots", len(s.reports), len(s.creates))
			}
			if !strings.Contains(errOut, "acct-a: login expiry not reported ("+tc.reason+")") {
				t.Errorf("stderr: %q", errOut)
			}
			noSecrets(t, s, out, errOut)
		})
	}
}

// A refused config or snapshot still records nothing, and reports nothing.
func TestUsageCollectRefusedInputReportsNoLogin3753(t *testing.T) {
	cfg, dirs := loginFixture(t, loginAccount{"acct-a", "claude", loginJSON(lapseMs)}, loginAccount{"acct-b", "claude", ""})
	if err := os.WriteFile(filepath.Join(dirs["acct-b"], "hadron-usage", "rate-limits.json"), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, s := newLoginServer(t)
	out, errOut, err := runLoginCollect(t, srv, cfg)
	if err == nil || len(s.ops) != 0 {
		t.Errorf("err %v, ops %v", err, s.ops)
	}
	noSecrets(t, s, out, errOut, err.Error())
}

func TestUsageCollectHelpAndHeaderStateTheLoginRead3753(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(out)
	root.SetArgs([]string{"team", "usage", "collect", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../accountusage/accountusage.go")
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(src), "\npackage accountusage")
	flat := func(s string) string { return strings.Join(strings.Fields(strings.ReplaceAll(s, "//", " ")), " ") }
	for what, text := range map[string]string{"help": flat(out.String()), "header": flat(header)} {
		for _, want := range []string{".credentials.json", "refreshTokenExpiresAt", "no other content", "codex"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not say %q", what, want)
			}
		}
	}
	if h := flat(out.String()); !strings.Contains(h, "A codex or glm account reports no login expiry") || !strings.Contains(h, "host key") {
		t.Errorf("help must say codex reports nothing and who may report: %s", h)
	}
}
