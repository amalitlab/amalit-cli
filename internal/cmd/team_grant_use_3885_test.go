package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3885 (hadron-server#6405): `hadron team grant use`. Every answer here is a
// fake: a test never records a use on a real grant.

const op3885 = "TeamRecordGrantUse"

func receipt3885(remaining, expires string) string {
	return `{"data":{"recordGrantUse":{"grantId":"g1","uses":1,"usesRemaining":` + remaining + `,"expiresAt":` + expires + `}}}`
}

func args3885(extra ...string) []string {
	return append([]string{"team", "grant", "use", "g1", "--value", "target=logs", "--value", "query-shape=a,b=c", "--detail", "read the log"}, extra...)
}

func TestGrantUse3885Receipt(t *testing.T) {
	for _, tc := range []struct{ name, remaining, expires, text, json string }{
		{"one-use", "0", `"2026-12-20T00:00:00Z"`,
			"grantId: g1\nuses: 1\nusesRemaining: 0\nexpiresAt: 2026-12-20T00:00:00Z\n",
			`{"grantId":"g1","uses":1,"usesRemaining":0,"expiresAt":"2026-12-20T00:00:00Z"}`},
		{"standing", "null", "null",
			"grantId: g1\nuses: 1\nusesRemaining: —\nexpiresAt: —\n",
			`{"grantId":"g1","uses":1,"usesRemaining":null,"expiresAt":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, out, err := runTeamTask(t, map[string]string{op3885: receipt3885(tc.remaining, tc.expires)}, args3885()...)
			if err != nil || out != tc.text {
				t.Fatalf("err %v out %q", err, out)
			}
			if len(*calls) != 1 {
				t.Fatalf("calls %v", *calls)
			}
			c := (*calls)[0]
			if c.Session == "" {
				t.Fatal("the use must be sent as the worktree's worker session")
			}
			want := `{"detail":"read the log","grantRef":"g1","values":{"query-shape":"a,b=c","target":"logs"}}`
			if got := canonicalJSON3885(t, c.RawVars); got != want {
				t.Fatalf("variables %s, want %s", got, want)
			}
			_, out, err = runTeamTask(t, map[string]string{op3885: receipt3885(tc.remaining, tc.expires)}, args3885("--json")...)
			if err != nil || canonicalJSON3885(t, []byte(out)) != canonicalJSON3885(t, []byte(tc.json)) {
				t.Fatalf("err %v json %q", err, out)
			}
		})
	}
}

func TestGrantUse3885Refusals(t *testing.T) {
	for code, want := range map[string]int{
		"BAD_USER_INPUT": exitcode.Usage, "GRANT_NOT_FOUND": exitcode.NotFound,
		"GRANT_NOT_RECORDABLE": exitcode.Conflict, "GRANT_PENDING": exitcode.Conflict,
		"GRANT_SPENT": exitcode.Conflict, "GRANT_EXPIRED": exitcode.Conflict,
		"GRANT_REVOKED": exitcode.Conflict, "GRANT_WITHDRAWN": exitcode.Conflict,
		"GRANT_HOLDER_GONE": exitcode.Conflict, "GRANT_NOT_STARTED": exitcode.Conflict,
		"GRANT_NOT_COVERING": exitcode.Forbidden,
	} {
		t.Run(code, func(t *testing.T) {
			calls, out, err := runTeamTask(t, map[string]string{op3885: gqlErrorJSON(code)}, args3885()...)
			if err == nil || exitCodeFor(err) != want || serverCode1669(err) != code {
				t.Fatalf("exit %d code %q err %v, want %d", exitCodeFor(err), serverCode1669(err), err, want)
			}
			if got := err.Error(); got != code+": refused: "+code {
				t.Fatalf("message %q", got)
			}
			if out != "" || len(*calls) != 1 {
				t.Fatalf("out %q calls %d", out, len(*calls))
			}
		})
	}
}

func TestGrantUse3885LocalRefusalsSendNothing(t *testing.T) {
	base := []string{"team", "grant", "use", "g1"}
	for name, tc := range map[string]struct {
		extra []string
		says  string
	}{
		"no equals":     {[]string{"--value", "target", "--detail", "d"}, "name=value"},
		"empty name":    {[]string{"--value", "=logs", "--detail", "d"}, "name=value"},
		"repeated name": {[]string{"--value", "target=a", "--value", "target=b", "--detail", "d"}, "twice"},
		"no detail":     {[]string{"--value", "target=a"}, "--detail is required"},
		"empty detail":  {[]string{"--value", "target=a", "--detail", ""}, "--detail is required"},
		"blank grant":   {[]string{"--detail", "d"}, "the grant id is required"},
	} {
		t.Run(name, func(t *testing.T) {
			argv := append(append([]string{}, base...), tc.extra...)
			if name == "blank grant" {
				argv[3] = " "
			}
			calls, _, err := runTeamTask(t, map[string]string{}, argv...)
			if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), tc.says) || len(*calls) != 0 {
				t.Fatalf("exit %d err %v calls %d", exitCodeFor(err), err, len(*calls))
			}
		})
	}
}

// A lost or unusable answer may have spent a one-use grant: exit 7, the grant is
// to be read first, and the call is never sent twice.
func TestGrantUse3885UnknownOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"gateway":       {502, "<html>bad gateway</html>"},
		"internal":      {200, `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`},
		"null result":   {200, `{"data":{"recordGrantUse":null}}`},
		"below field":   {200, `{"errors":[{"message":"x","path":["recordGrantUse","uses"],"extensions":{"code":"GRANT_SPENT"}}]}`},
		"cut-off reply": {200, `{"data":{"recordGr`},
		"dropped":       {0, ""}, // the request is read, then the connection closes
		"data beside":   {200, `{"data":{"recordGrantUse":{"grantId":"g1","uses":1}},"errors":[{"message":"x","extensions":{"code":"FORBIDDEN"}}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				// The root also reads the session's end; only the mutation is counted.
				if strings.Contains(string(b), op3885) {
					n.Add(1)
				}
				if tc.status == 0 && strings.Contains(string(b), op3885) {
					panic(http.ErrAbortHandler)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(max(tc.status, 200))
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			writeTeamBinding(t)
			setTeamBindingServer(t, srv.URL)
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append([]string{"--server", srv.URL}, args3885()...))
			err := root.Execute()
			if err == nil || exitCodeFor(err) != exitcode.Unavailable || out.String() != "" {
				t.Fatalf("exit %d err %v out %q", exitCodeFor(err), err, out.String())
			}
			// UX on #4089: no shared transport hint may invite a second use.
			for _, part := range []string{"retry shortly", "before retrying"} {
				if strings.Contains(err.Error(), part) {
					t.Fatalf("message invites a retry (%q): %v", part, err)
				}
			}
			for _, part := range []string{"may already be recorded", "was not retried", "Do not run this again yet", "`hadron team grant get <grant-id>` (the id you passed)", "useCount"} {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("message lacks %q: %v", part, err)
				}
			}
			if n.Load() != 1 {
				t.Fatalf("sent %d times", n.Load())
			}
		})
	}
}

func TestGrantUse3885OlderServer(t *testing.T) {
	old := `{"errors":[{"message":"Cannot query field \"recordGrantUse\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	for _, status := range []int{200, 400} {
		err := run3885AtStatus(t, status, old)
		if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "needs a newer server") {
			t.Fatalf("HTTP %d: exit %d err %v", status, exitCodeFor(err), err)
		}
	}
}

// Nothing was sent, so nothing was recorded: saying otherwise would be false.
func TestGrantUse3885NeverSent(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	writeTeamBinding(t)
	setTeamBindingServer(t, url)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", url}, args3885()...))
	err := root.Execute()
	if exitCodeFor(err) != exitcode.Unavailable || !strings.Contains(err.Error(), "no use was recorded") || strings.Contains(err.Error(), "may") {
		t.Fatalf("exit %d err %v", exitCodeFor(err), err)
	}
}

func run3885AtStatus(t *testing.T, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	writeTeamBinding(t)
	setTeamBindingServer(t, srv.URL)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, args3885()...))
	return root.Execute()
}

// Unbound, the command binds nothing: it sends without a session, says so on
// stderr, and prints the server's one answer.
func TestGrantUse3885Unbound(t *testing.T) {
	teamGitDir(t)
	srv, calls := attnServer(t, map[string]string{op3885: gqlErrorJSON("GRANT_NOT_FOUND")})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, args3885()...))
	err := root.Execute()
	if exitCodeFor(err) != exitcode.NotFound || len(*calls) != 1 || (*calls)[0].Session != "" {
		t.Fatalf("exit %d err %v calls %+v", exitCodeFor(err), err, *calls)
	}
	if got := f.IOStreams.ErrOut.(*strings.Builder).String(); !strings.Contains(got, "no worker binding") {
		t.Fatalf("stderr %q", got)
	}
}

func canonicalJSON3885(t *testing.T, raw []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("not JSON: %q", raw)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// A request the server never processed spent nothing, and a refusal that is not
// this door's keeps the ordinary mapping: neither is an unknown outcome.
func TestGrantUse3885DefiniteFailuresAreNotUnknown(t *testing.T) {
	for name, tc := range map[string]struct {
		status, want int
		body         string
	}{
		"credential refused": {401, exitcode.AuthRequired, `{"errors":[{"message":"no"}]}`},
		"forbidden":          {200, exitcode.Forbidden, `{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if b, _ := io.ReadAll(r.Body); strings.Contains(string(b), op3885) {
					n.Add(1)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			writeTeamBinding(t)
			setTeamBindingServer(t, srv.URL)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append([]string{"--server", srv.URL}, args3885()...))
			err := root.Execute()
			if exitCodeFor(err) != tc.want || strings.Contains(err.Error(), "may already") || strings.Contains(err.Error(), "FORBIDDEN:") || n.Load() != 1 {
				t.Fatalf("exit %d err %v", exitCodeFor(err), err)
			}
		})
	}
}

// A value is split at the FIRST '=' only; the rest goes unchanged.
func TestGrantUse3885ValueSplitsAtFirstEquals(t *testing.T) {
	calls, _, err := runTeamTask(t, map[string]string{op3885: receipt3885("null", "null")},
		"team", "grant", "use", "g1", "--value", "k== a=b, c= ", "--value", "empty=", "--detail", "d")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"detail":"d","grantRef":"g1","values":{"empty":"","k":"= a=b, c= "}}`
	if got := canonicalJSON3885(t, (*calls)[0].RawVars); got != want {
		t.Fatalf("variables %s, want %s", got, want)
	}
}

// An action may have no parameters: an empty object goes, and the server judges.
func TestGrantUse3885NoValues(t *testing.T) {
	calls, _, err := runTeamTask(t, map[string]string{op3885: receipt3885("null", "null")}, "team", "grant", "use", "g1", "--detail", "d")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalJSON3885(t, (*calls)[0].RawVars), `{"detail":"d","grantRef":"g1","values":{}}`; got != want {
		t.Fatalf("variables %s, want %s", got, want)
	}
}

func TestGrantUse3885OtherServerSendsNothing(t *testing.T) {
	writeTeamBinding(t)
	srv, calls := attnServer(t, map[string]string{})
	setTeamBindingServer(t, "https://other.invalid")
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, args3885()...))
	err := root.Execute()
	if exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "another server") || len(*calls) != 0 {
		t.Fatalf("exit %d err %v calls %d", exitCodeFor(err), err, len(*calls))
	}
}
