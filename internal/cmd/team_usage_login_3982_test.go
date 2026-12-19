package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#3982 over hadron-server#6688: the account-login cap's refusal in
// the expiry report and in `owner set`, and `team usage login ls|rm`.

// --- the report names the refused account and carries on -----------------

func TestUsageCollectCapRefusalNamesAccountAndCarriesOn3982(t *testing.T) {
	cfg, _ := loginFixture(t,
		loginAccount{"acct-a", "claude", loginJSON(lapseMs)},
		loginAccount{"acct-b", "claude", loginJSON(lapseMs)},
		loginAccount{"acct-c", "claude", loginJSON(lapseMs)})
	srv, s := newLoginServer(t)
	s.reportErr["acct-b"] = "ACCOUNT_LOGIN_LIMIT_REACHED"
	out, errOut, err := runLoginCollect(t, srv, cfg, "--json")
	if err != nil {
		t.Fatalf("the collect's own status must stand, got %v", err)
	}
	if len(s.reports) != 3 {
		t.Fatalf("want all three tried, got %v", s.reports)
	}
	if !strings.Contains(errOut, "acct-b") || !strings.Contains(errOut, "ACCOUNT_LOGIN_LIMIT_REACHED") ||
		!strings.Contains(errOut, "200") || strings.Contains(errOut, "acct-a") || strings.Contains(errOut, "acct-c") {
		t.Errorf("stderr must name acct-b, the code and the cap, and only acct-b: %q", errOut)
	}
	var doc struct {
		Logins []map[string]any `json:"loginExpiry"`
	}
	raw := out[strings.Index(out, "{"):]
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		// the collect prints its own document; find the login list wherever it is.
		t.Fatalf("json: %v\n%s", err, out)
	}
	var refused []map[string]any
	for _, l := range doc.Logins {
		if l["status"] == "failed" {
			refused = append(refused, l)
		}
	}
	if len(refused) != 1 {
		t.Fatalf("want one refused login in --json, got %v\n%s", refused, out)
	}
	want := map[string]any{"label": "acct-b", "host": "orca-1", "family": "claude", "reason": "ACCOUNT_LOGIN_LIMIT_REACHED"}
	for k, v := range want {
		if refused[0][k] != v {
			t.Errorf("refused[%s] = %v, want %v (%v)", k, refused[0][k], v, refused[0])
		}
	}
	noSecrets(t, s, out, errOut)
}

// --- owner set at the cap -----------------------------------------------

func TestUsageOwnerSetAtTheCapShowsTheCode3982(t *testing.T) {
	_, _, _, err := runOwner3962(t,
		`{"errors":[{"message":"ACCOUNT_LOGIN_LIMIT_REACHED: this App has 200 account logins","extensions":{"code":"ACCOUNT_LOGIN_LIMIT_REACHED"}}]}`,
		args3962("set", "--worker", "Jessie")...)
	if err == nil || !strings.Contains(err.Error(), "ACCOUNT_LOGIN_LIMIT_REACHED") || !strings.Contains(err.Error(), "200 account logins") {
		t.Fatalf("want the code and the server's message, got %v", err)
	}
}

func TestUsageOwnerSetOfAnExistingLoginAtTheCapSucceeds3982(t *testing.T) {
	_, out, _, err := runOwner3962(t, ownerLogin3962("2027-01-01T00:00:00.000Z", "w1", ""), args3962("set", "--worker", "Jessie")...)
	if err != nil || !strings.Contains(out, "team-main") {
		t.Fatalf("err %v out %q", err, out)
	}
}

// --- login ls / rm -------------------------------------------------------

type loginsFake struct {
	mu    sync.Mutex
	calls []attnCall
	pages [][]string // labels per page, served in order by cursor "c<n>"
	rm    string     // answer to RemoveAccountLogin (a JSON body)
}

func loginItem(label string) string {
	return `{"label":"` + label + `","host":"orca1","family":"claude","loginExpiresAt":null,"ownerWorkerId":null,"ownerUserId":null,"warned24At":null,"warned6At":null}`
}

func newLoginsFake(t *testing.T, pages ...[]string) (*httptest.Server, *loginsFake) {
	t.Helper()
	fk := &loginsFake{pages: pages}
	total := 0
	for _, p := range pages {
		total += len(p)
	}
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
		fk.mu.Lock()
		defer fk.mu.Unlock()
		fk.calls = append(fk.calls, attnCall{Op: body.OperationName, Vars: body.Variables})
		w.Header().Set("Content-Type", "application/json")
		switch body.OperationName {
		case "AccountLogins":
			idx := 0
			if c, ok := body.Variables["after"].(string); ok {
				_, _ = fmt.Sscanf(c, "c%d", &idx)
			}
			if idx >= len(fk.pages) {
				_, _ = w.Write([]byte(`{"errors":[{"message":"bad cursor","extensions":{"code":"BAD_USER_INPUT"}}]}`))
				return
			}
			var items []string
			for _, l := range fk.pages[idx] {
				items = append(items, loginItem(l))
			}
			next := "null"
			more := idx+1 < len(fk.pages)
			if more {
				next = fmt.Sprintf(`"c%d"`, idx+1)
			}
			_, _ = fmt.Fprintf(w, `{"data":{"accountLogins":{"total":%d,"hasMore":%t,"nextCursor":%s,"items":[%s]}}}`, total, more, next, strings.Join(items, ","))
		case "RemoveAccountLogin":
			_, _ = w.Write([]byte(fk.rm))
		case "TeamAppIdentity":
			_, _ = w.Write([]byte(`{"data":{"app":null}}`))
		case "GetBoundSessionEnd":
			resp, _ := unstubbedDefault("GetBoundSessionEnd")
			_, _ = w.Write([]byte(resp))
		default:
			t.Errorf("unexpected operation %q", body.OperationName)
			_, _ = w.Write([]byte(`{"errors":[{"message":"unexpected"}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, fk
}

func runLogin3982(t *testing.T, srv *httptest.Server, argv ...string) (string, string, error) {
	t.Helper()
	writeTeamBinding(t)
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "--app", "acme.com:eng", "team", "usage", "login"}, argv...))
	err := root.Execute()
	return out.String(), f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

func (fk *loginsFake) ops(op string) []attnCall {
	var r []attnCall
	for _, c := range fk.calls {
		if c.Op == op {
			r = append(r, c)
		}
	}
	return r
}

// A login the server stores shows in the list, with the values `rm` takes.
func TestUsageLoginLsListsEveryPageInText3982(t *testing.T) {
	srv, fk := newLoginsFake(t, []string{"a-1", "a-2"}, []string{"b-1", "b-2"}, []string{"c-1"})
	out, _, err := runLogin3982(t, srv, "ls")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{"a-1", "a-2", "b-1", "b-2", "c-1"} {
		if !strings.Contains(out, l) {
			t.Errorf("missing %s:\n%s", l, out)
		}
	}
	reads := fk.ops("AccountLogins")
	if len(reads) != 3 {
		t.Fatalf("want 3 page reads, got %d", len(reads))
	}
	if reads[0].Vars["appRef"] != "hrn:app:acme.com:eng" {
		t.Errorf("appRef = %v", reads[0].Vars["appRef"])
	}
	if _, has := reads[0].Vars["first"]; has {
		t.Errorf("no --limit: first must be omitted, got %v", reads[0].Vars["first"])
	}
	if _, has := reads[0].Vars["after"]; has {
		t.Errorf("first page has no cursor, got %v", reads[0].Vars["after"])
	}
	if reads[1].Vars["after"] != "c1" || reads[2].Vars["after"] != "c2" {
		t.Errorf("cursors not followed: %v %v", reads[1].Vars["after"], reads[2].Vars["after"])
	}
}

func TestUsageLoginLsJSONIsTheWholeList3982(t *testing.T) {
	srv, _ := newLoginsFake(t, []string{"a-1"}, []string{"b-1"})
	out, _, err := runLogin3982(t, srv, "ls", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Total  int              `json:"total"`
		Logins []map[string]any `json:"logins"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err, out)
	}
	if doc.Total != 2 || len(doc.Logins) != 2 {
		t.Fatalf("doc = %+v", doc)
	}
	got := doc.Logins[1]
	for _, k := range []string{"label", "host", "family", "loginExpiresAt", "ownerWorkerId", "ownerUserId", "warned24At", "warned6At"} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing key %s in %v", k, got)
		}
	}
}

func TestUsageLoginLsEmptyIsAnEmptyList3982(t *testing.T) {
	srv, _ := newLoginsFake(t, []string{})
	out, _, err := runLogin3982(t, srv, "ls", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"logins": []`) {
		t.Errorf("want [] not null: %s", out)
	}
}

// --limit is the page size; it is sent as given and pages are still followed.
func TestUsageLoginLsLimitIsThePageSize3982(t *testing.T) {
	srv, fk := newLoginsFake(t, []string{"a-1"}, []string{"b-1"})
	if _, _, err := runLogin3982(t, srv, "ls", "--limit", "50"); err != nil {
		t.Fatal(err)
	}
	if got := fk.ops("AccountLogins")[0].Vars["first"]; got != float64(50) {
		t.Errorf("first = %v", got)
	}
	_, _, err := runLogin3982(t, srv, "ls", "--limit", "201")
	if err == nil || exitcode.FromError(err) != exitcode.Usage {
		t.Errorf("--limit over 200 must be refused as usage, got %v", err)
	}
}

func TestUsageLoginRmSendsExactlyTheNamedLogin3982(t *testing.T) {
	srv, fk := newLoginsFake(t)
	fk.rm = `{"data":{"removeAccountLogin":` + loginItem("team-main") + `}}`
	out, _, err := runLogin3982(t, srv, "rm", "team-main", "--host", "orca1", "--family", "claude", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	rm := fk.ops("RemoveAccountLogin")
	if len(rm) != 1 {
		t.Fatalf("calls %+v", fk.calls)
	}
	want := map[string]any{"appRef": "hrn:app:acme.com:eng", "label": "team-main", "host": "orca1", "family": "claude"}
	if !reflect.DeepEqual(rm[0].Vars["input"], want) {
		t.Errorf("input = %#v", rm[0].Vars["input"])
	}
	// The output says it comes back, and how to stop that.
	low := strings.ToLower(out)
	if !strings.Contains(low, "comes back") || !strings.Contains(low, "usage config") {
		t.Errorf("output must warn the login returns while a host reports it:\n%s", out)
	}
}

func TestUsageLoginRmNeedsYesAndAllThreeNames3982(t *testing.T) {
	srv, fk := newLoginsFake(t)
	for name, argv := range map[string][]string{
		"no --yes":    {"rm", "team-main", "--host", "orca1", "--family", "claude"},
		"no host":     {"rm", "team-main", "--family", "claude", "--yes"},
		"no family":   {"rm", "team-main", "--host", "orca1", "--yes"},
		"blank label": {"rm", " ", "--host", "orca1", "--family", "claude", "--yes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := runLogin3982(t, srv, argv...)
			if err == nil || exitcode.FromError(err) != exitcode.Usage {
				t.Fatalf("want a usage refusal, got %v", err)
			}
			if n := len(fk.ops("RemoveAccountLogin")); n != 0 {
				t.Fatalf("a request was sent")
			}
		})
	}
}

func TestUsageLoginRmShowsTheServersRefusals3982(t *testing.T) {
	for _, code := range []string{"ACCOUNT_LOGIN_NOT_FOUND", "HOST_ASSIGNMENT_NOT_PERMITTED", "APP_NOT_FOUND"} {
		t.Run(code, func(t *testing.T) {
			srv, fk := newLoginsFake(t)
			fk.rm = `{"errors":[{"message":"` + code + `: refused","extensions":{"code":"` + code + `"}}]}`
			_, _, err := runLogin3982(t, srv, "rm", "team-main", "--host", "orca1", "--family", "claude", "--yes")
			if err == nil || !strings.Contains(err.Error(), code) {
				t.Fatalf("want %s in the error, got %v", code, err)
			}
		})
	}
}

func TestUsageLoginHelpStatesWhoAndTheComesBack3982(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "usage", "login", "rm", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	h := strings.Join(strings.Fields(strings.ToLower(out.String())), " ")
	for _, want := range []string{"comes back", "usage config", "manages the app"} {
		if !strings.Contains(h, want) {
			t.Errorf("rm help lacks %q:\n%s", want, h)
		}
	}
}
