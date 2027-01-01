package cmd

// hadron-cli#3781: a host that joined (`team host join`, which never prints the key) runs from --config with no
// key_file, on the one stored credential for the config's server, App and saved host. What is pinned: which key
// goes on the wire, that no other one does, and that every other case is refused before the host acts.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofrs/flock"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostcred"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller/hostyaml"
	"github.com/amalitlab/amalit-cli/v2/internal/testplatform"
)

const app3781 = "0123456789abcdef0123456789abcdef"
const other3781 = "fedcba9876543210fedcba9876543210"

type call3781 struct{ op, auth, session string }

// srv3781 answers myApp by the key that asks (apps: key -> URN; a key it does not know answers null, as a
// revoked one does) and every other host operation from the fixed answers.
func srv3781(t *testing.T, apps map[string]string) (*httptest.Server, func() []call3781) {
	t.Helper()
	var mu sync.Mutex
	var calls []call3781
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		auth := r.Header.Get("Authorization")
		mu.Lock()
		if body.OperationName != "HostRelaunchSnapshot" {
			calls = append(calls, call3781{body.OperationName, auth, r.Header.Get("X-Hadron-Session")})
		}
		mu.Unlock()
		resp := `{"errors":[{"message":"unexpected"}]}`
		switch body.OperationName {
		case "MyApp":
			resp = `{"data":{"myApp":null}}`
			if urn := apps[strings.TrimPrefix(auth, "Bearer ")]; urn != "" {
				resp = `{"data":{"myApp":{"id":"` + app3781 + `","urn":"` + urn + `","name":"eng","appType":"TEAM","description":null}}}`
			}
		case "RegisterHost", "RegisterHostWithRefused", "RegisterHostWithRef":
			resp = hostRegistrationAnswer
			if body.OperationName == "RegisterHostWithRefused" {
				resp = withEmptyRefused(resp)
			}
		case "HostStatusLeaveAlone":
			resp = `{"data":{"worker":null}}`
		case "CollectHostOperations":
			resp = `{"data":{"collectHostOperations":[]}}`
		case "HostRelaunchSnapshot":
			resp = `{"data":{"myApp":{"id":"app1"},"hostDesiredState":{"hostId":"h1","sweepMode":"OFF","workers":[]}}}`
		case "HostRegistrations":
			resp = `{"data":{"hostRegistrations":[]}}`
		default:
			t.Errorf("unexpected operation %q", body.OperationName)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []call3781 { mu.Lock(); defer mu.Unlock(); return append([]call3781{}, calls...) }
}

// config3781 writes a host file with no key_file unless extra names one.
func config3781(t *testing.T, app, extra string) string {
	t.Helper()
	dir := t.TempDir()
	cfg := "app: " + app + "\nlabel: box1\npoll_interval_seconds: 30\nworktrees_root: " + filepath.Join(dir, "trees") +
		"\nworkers:\n  iris:\n    family: claude\n    launch: [claude-worker]\n" + extra
	p := filepath.Join(dir, "host.yaml")
	if err := os.WriteFile(p, []byte(hostyaml.Supervised(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// store3781 writes the entries as `team host join` does (after testFactory, which isolates the config dir).
func store3781(t *testing.T, entries ...hostcred.Entry) {
	t.Helper()
	s, err := hostcred.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Unlock()
	for _, e := range entries {
		if err := s.Put(e); err != nil {
			t.Fatal(err)
		}
	}
}

func exec3781(t *testing.T, seed func(), f *cmdutil.Factory, out *strings.Builder, argv ...string) (string, error) {
	t.Helper()
	seed()
	root := NewRootCmd(f)
	root.SetArgs(argv)
	err := root.Execute()
	return out.String(), err
}

// with3781 runs argv after seeding the store in the factory's isolated config dir.
func with3781(t *testing.T, entries []hostcred.Entry, argv ...string) (string, error) {
	t.Helper()
	f, out := testFactory(t)
	return exec3781(t, func() { store3781(t, entries...) }, f, out, argv...)
}

func assertOnly3781(t *testing.T, calls []call3781, key string) {
	t.Helper()
	acted := 0
	for _, c := range calls {
		if c.op == "MyApp" {
			continue
		}
		acted++
		if c.auth != "Bearer "+key {
			t.Errorf("%s authenticated with %q, want the key %q", c.op, c.auth, key)
		}
		if c.session != "" {
			t.Errorf("%s carried a session %q", c.op, c.session)
		}
	}
	if acted == 0 {
		t.Errorf("no host operation was sent: %+v", calls)
	}
}

func assertRefused3781(t *testing.T, err error, out string, code int, calls []call3781, names ...string) {
	t.Helper()
	if got := exitCodeFor(err); err == nil || got != code {
		t.Fatalf("exit = %d, want %d: %v", got, code, err)
	}
	for _, n := range names {
		if !strings.Contains(err.Error(), n) {
			t.Errorf("the refusal does not name %q: %v", n, err)
		}
	}
	if s := err.Error() + out; strings.Contains(s, "hk_") {
		t.Errorf("a key is in the output: %s", s)
	}
	for _, c := range calls {
		if c.op != "MyApp" {
			t.Errorf("a refused host still sent %s as %q", c.op, c.auth)
		}
	}
}

func TestHostConfig3781RunsOnTheStoredKey(t *testing.T) {
	t.Setenv("AMALIT_HOST_KEY", "hk_env")
	for _, argv := range [][]string{{"run", "--once"}, {"status"}} {
		t.Run(argv[0], func(t *testing.T) {
			// Only run launches workers; status reads the config and the server on any OS.
			if argv[0] == "run" {
				testplatform.RequireLinux(t, hostRunNeedsLinux)
			}
			srv, calls := srv3781(t, nil)
			cfg := config3781(t, app3781, "")
			out, err := with3781(t, []hostcred.Entry{
				{Server: srv.URL, AppID: app3781, HostID: "h1", Key: "hk_stored"},
				{Server: srv.URL, AppID: other3781, HostID: "h2", Key: "hk_other"},
				{Server: "https://elsewhere.example", AppID: app3781, HostID: "h3", Key: "hk_far"},
			}, append(append([]string{"team", "host"}, argv...), "--config", cfg, "--server", srv.URL)...)
			if err != nil {
				t.Fatalf("%v: %v\n%s", argv, err, out)
			}
			assertOnly3781(t, calls(), "hk_stored")
		})
	}
}

// A config that names the App by URN, as the help's example does: the store keeps ids, so each same-server key
// says which App it is, and only the matching one is used.
func TestHostConfig3781MatchesAnAppURN(t *testing.T) {
	testplatform.RequireLinux(t, hostRunNeedsLinux)
	srv, calls := srv3781(t, map[string]string{"hk_stored": "hrn:app:acme.com:eng-team", "hk_other": "hrn:app:acme.com:ops"})
	for _, spelling := range []string{"hrn:app:acme.com:eng-team", "acme.com:eng-team"} {
		out, err := with3781(t, []hostcred.Entry{
			{Server: srv.URL, AppID: other3781, HostID: "h2", Key: "hk_other"},
			{Server: srv.URL, AppID: app3781, HostID: "h1", Key: "hk_stored"},
			{Server: "https://elsewhere.example", AppID: "11111111111111111111111111111111", HostID: "h3", Key: "hk_far"},
		}, "team", "host", "run", "--once", "--config", config3781(t, spelling, ""), "--server", srv.URL)
		if err != nil {
			t.Fatalf("%s: %v\n%s", spelling, err, out)
		}
	}
	got := calls()
	assertOnly3781(t, got, "hk_stored")
	for _, c := range got {
		if c.auth == "Bearer hk_far" {
			t.Errorf("another server's key was sent here: %s", c.op)
		}
	}
}

func TestHostConfig3781TheConfigsServerDecides(t *testing.T) {
	testplatform.RequireLinux(t, hostRunNeedsLinux)
	srv, calls := srv3781(t, nil)
	cfg := config3781(t, app3781, "server: "+srv.URL+"\n")
	out, err := with3781(t, []hostcred.Entry{{Server: srv.URL, AppID: app3781, HostID: "h1", Key: "hk_stored"}},
		"team", "host", "run", "--once", "--config", cfg, "--server", "https://elsewhere.example")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	assertOnly3781(t, calls(), "hk_stored")
}

func TestHostConfig3781RefusesWithNoMatch(t *testing.T) {
	t.Setenv("AMALIT_HOST_KEY", "hk_env")
	srv, calls := srv3781(t, map[string]string{"hk_other": "hrn:app:acme.com:ops"})
	cases := map[string]struct {
		app     string
		entries []hostcred.Entry
	}{
		"an empty store":      {app3781, nil},
		"another server only": {app3781, []hostcred.Entry{{Server: "https://elsewhere.example", AppID: app3781, HostID: "h1", Key: "hk_far"}}},
		"another App's id":    {app3781, []hostcred.Entry{{Server: srv.URL, AppID: other3781, HostID: "h2", Key: "hk_other"}}},
		"another App's URN":   {"acme.com:eng-team", []hostcred.Entry{{Server: srv.URL, AppID: other3781, HostID: "h2", Key: "hk_other"}}},
		"a revoked key":       {"acme.com:eng-team", []hostcred.Entry{{Server: srv.URL, AppID: app3781, HostID: "h1", Key: "hk_revoked"}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			before := len(calls())
			out, err := with3781(t, c.entries, "team", "host", "run", "--once", "--config", config3781(t, c.app, ""), "--server", srv.URL)
			assertRefused3781(t, err, out, exitcode.AuthRequired, calls()[before:], "key_file", "team host join")
		})
	}
}

func TestHostConfig3781RefusesSeveralMatches(t *testing.T) {
	srv, calls := srv3781(t, nil)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	// One server spelled two ways: the store's exact match keeps both.
	out, err := with3781(t, []hostcred.Entry{
		{Server: "http://localhost:" + u.Port(), AppID: app3781, HostID: "h1", Key: "hk_one"},
		{Server: "http://LOCALHOST:" + u.Port(), AppID: app3781, HostID: "h2", Key: "hk_two"},
	}, "team", "host", "run", "--once", "--config", config3781(t, app3781, ""), "--server", "http://localhost:"+u.Port())
	assertRefused3781(t, err, out, exitcode.AuthRequired, calls(), "more than one", "key_file")
}

// The saved state names the host this file has been running: another host's key would act as that other host.
func TestHostConfig3781HeldToTheSavedHost(t *testing.T) {
	testplatform.RequireLinux(t, hostRunNeedsLinux)
	for saved, wantErr := range map[string]bool{"h1": false, "h9": true} {
		t.Run(saved, func(t *testing.T) {
			srv, calls := srv3781(t, nil)
			cfg := config3781(t, app3781, "")
			if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "hadron-host-state.json"), []byte(`{"hostId":"`+saved+`"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := with3781(t, []hostcred.Entry{{Server: srv.URL, AppID: app3781, HostID: "h1", Key: "hk_stored"}},
				"team", "host", "run", "--once", "--config", cfg, "--server", srv.URL)
			if wantErr {
				assertRefused3781(t, err, out, exitcode.AuthRequired, calls(), "h9", "h1", "state")
				return
			}
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			assertOnly3781(t, calls(), "hk_stored")
		})
	}
}

func TestHostConfig3781KeyFileWins(t *testing.T) {
	testplatform.RequireLinux(t, hostRunNeedsLinux)
	srv, calls := srv3781(t, nil)
	stored := []hostcred.Entry{{Server: srv.URL, AppID: app3781, HostID: "h1", Key: "hk_stored"}}
	key := filepath.Join(t.TempDir(), "host.key")
	if err := os.WriteFile(key, []byte("hk_file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := with3781(t, stored, "team", "host", "run", "--once", "--config", config3781(t, app3781, "key_file: "+key+"\n"), "--server", srv.URL)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	assertOnly3781(t, calls(), "hk_file")

	// A key_file that cannot be read is its own refusal, never a fall back to the store.
	before := len(calls())
	out, err = with3781(t, stored, "team", "host", "run", "--once", "--config", config3781(t, app3781, "key_file: "+key+".missing\n"), "--server", srv.URL)
	assertRefused3781(t, err, out, exitcode.AuthRequired, calls()[before:], "key file")
}

// One host has one poller: `host run` with no --config locks the host's state directory, so --config on the same
// stored key takes the same lock.
func TestHostConfig3781TakesTheHostsRunLock(t *testing.T) {
	srv, calls := srv3781(t, nil)
	cfg := config3781(t, app3781, "")
	f, out := testFactory(t)
	var held *flock.Flock
	got, err := exec3781(t, func() {
		store3781(t, hostcred.Entry{Server: srv.URL, AppID: app3781, HostID: "h1", Key: "hk_stored"})
		dir, err := config.EnsureHostStateDir("h1")
		if err != nil {
			t.Fatal(err)
		}
		held = flock.New(filepath.Join(dir, "host-run.lock"))
		if ok, err := held.TryLock(); err != nil || !ok {
			t.Fatalf("lock: %v %v", ok, err)
		}
	}, f, out, "team", "host", "run", "--once", "--config", cfg, "--server", srv.URL)
	t.Cleanup(func() { _ = held.Unlock() })
	assertRefused3781(t, err, got, exitcode.Conflict, calls(), "already running")
}

// A server that cannot be asked which App a key is for is not "no matching credential": it keeps its own exit
// code. A key the server refuses is no App's key.
func TestHostConfig3781AProbeThatFails(t *testing.T) {
	for status, want := range map[int]int{http.StatusBadGateway: exitcode.Unavailable, http.StatusUnauthorized: exitcode.AuthRequired} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "refused "+r.Header.Get("Authorization"))
			}))
			t.Cleanup(srv.Close)
			out, err := with3781(t, []hostcred.Entry{{Server: srv.URL, AppID: app3781, HostID: "h1", Key: "hk_stored"}},
				"team", "host", "run", "--once", "--config", config3781(t, "acme.com:eng-team", ""), "--server", srv.URL)
			assertRefused3781(t, err, out, want, nil, "key_file")
		})
	}
}

// The same App under two spellings of one server is several, even when one of the two keys cannot be asked.
// No name is resolved: the transport answers for both spellings.
func TestHostConfig3781SeveralWhenOneKeyCannotBeAsked(t *testing.T) {
	f, out := testFactory(t)
	asked := []string{}
	f.HTTPClient = &http.Client{Transport: roundTrip3781(func(r *http.Request) (*http.Response, error) {
		auth := r.Header.Get("Authorization")
		asked = append(asked, auth)
		status, body := http.StatusOK, `{"data":{"myApp":{"id":"`+app3781+`","urn":"hrn:app:acme.com:eng-team","name":"eng","appType":"TEAM","description":null}}}`
		if auth == "Bearer hk_down" {
			status, body = http.StatusBadGateway, "bad gateway"
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	got, err := exec3781(t, func() {
		store3781(t,
			hostcred.Entry{Server: "https://hadron.example", AppID: app3781, HostID: "h1", Key: "hk_up"},
			hostcred.Entry{Server: "https://HADRON.example", AppID: app3781, HostID: "h2", Key: "hk_down"})
	}, f, out, "team", "host", "run", "--once", "--config", config3781(t, "acme.com:eng-team", ""), "--server", "https://hadron.example")
	assertRefused3781(t, err, got, exitcode.AuthRequired, nil, "more than one")
	if want := []string{"Bearer hk_up", "Bearer hk_down"}; !slices.Equal(asked, want) {
		t.Errorf("keys sent: %v, want each asked once: %v", asked, want)
	}
}

type roundTrip3781 func(*http.Request) (*http.Response, error)

func (f roundTrip3781) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The key goes to the URL it was issued at, so a file that names another scheme or path names another server.
func TestHostConfig3781AnotherSchemeOrPathIsAnotherServer(t *testing.T) {
	for _, stored := range []string{"http://hadron.example", "https://hadron.example/other", "https://hadron.example:8443", "https://hadron.example?tenant=b", "https://hadron.example?"} {
		f, out := testFactory(t)
		f.HTTPClient = &http.Client{Transport: roundTrip3781(func(r *http.Request) (*http.Response, error) {
			t.Errorf("a key was sent to %s", r.URL)
			return nil, io.EOF
		})}
		got, err := exec3781(t, func() {
			store3781(t, hostcred.Entry{Server: stored, AppID: app3781, HostID: "h1", Key: "hk_stored"})
		}, f, out, "team", "host", "run", "--once", "--config", config3781(t, app3781, "server: https://hadron.example\n"))
		assertRefused3781(t, err, got, exitcode.AuthRequired, nil, "team host join", "https://hadron.example")
	}
}

// The saved host picks among several entries for one server and App.
func TestHostConfig3781TheSavedHostPicksOne(t *testing.T) {
	testplatform.RequireLinux(t, hostRunNeedsLinux)
	for saved, key := range map[string]string{"h1": "hk_one", "h2": "hk_two", "h9": ""} {
		t.Run(saved, func(t *testing.T) {
			srv, calls := srv3781(t, nil)
			to, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			cfg := config3781(t, app3781, "")
			if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "hadron-host-state.json"), []byte(`{"hostId":"`+saved+`"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			f, out := testFactory(t)
			f.HTTPClient = &http.Client{Transport: roundTrip3781(func(r *http.Request) (*http.Response, error) {
				r = r.Clone(r.Context())
				r.URL.Scheme, r.URL.Host, r.Host = to.Scheme, to.Host, to.Host
				return http.DefaultTransport.RoundTrip(r)
			})}
			// One server spelled two ways (the host name's case), which the store keeps as two entries.
			got, err := exec3781(t, func() {
				store3781(t,
					hostcred.Entry{Server: "https://hadron.example", AppID: app3781, HostID: "h1", Key: "hk_one"},
					hostcred.Entry{Server: "https://HADRON.example/", AppID: app3781, HostID: "h2", Key: "hk_two"})
			}, f, out, "team", "host", "run", "--once", "--config", cfg, "--server", "https://hadron.example")
			if key == "" {
				assertRefused3781(t, err, got, exitcode.AuthRequired, calls(), "h9", "state")
				return
			}
			if err != nil {
				t.Fatalf("%v\n%s", err, got)
			}
			assertOnly3781(t, calls(), key)
		})
	}
}

// A key that answers with the config's URN but another App id than its entry is not that App's entry.
func TestHostConfig3781TheProbesAppIDMustBeTheEntrys(t *testing.T) {
	srv, calls := srv3781(t, map[string]string{"hk_odd": "hrn:app:acme.com:eng-team"})
	out, err := with3781(t, []hostcred.Entry{{Server: srv.URL, AppID: other3781, HostID: "h1", Key: "hk_odd"}},
		"team", "host", "run", "--once", "--config", config3781(t, "acme.com:eng-team", ""), "--server", srv.URL)
	assertRefused3781(t, err, out, exitcode.AuthRequired, calls(), "team host join")
}

// A key that answers as another App is not this App's entry, whatever a sibling of the same App id answered.
func TestHostConfig3781ARejectedSiblingIsNotChosen(t *testing.T) {
	testplatform.RequireLinux(t, hostRunNeedsLinux)
	for saved, key := range map[string]string{"": "hk_right", "h2": ""} {
		t.Run("saved="+saved, func(t *testing.T) {
			srv, calls := srv3781(t, map[string]string{"hk_right": "hrn:app:acme.com:eng-team", "hk_wrong": "hrn:app:acme.com:other"})
			to, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			cfg := config3781(t, "acme.com:eng-team", "")
			if saved != "" {
				if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "hadron-host-state.json"), []byte(`{"hostId":"`+saved+`"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			f, out := testFactory(t)
			f.HTTPClient = &http.Client{Transport: roundTrip3781(func(r *http.Request) (*http.Response, error) {
				r = r.Clone(r.Context())
				r.URL.Scheme, r.URL.Host, r.Host = to.Scheme, to.Host, to.Host
				return http.DefaultTransport.RoundTrip(r)
			})}
			got, err := exec3781(t, func() {
				store3781(t,
					hostcred.Entry{Server: "https://hadron.example", AppID: app3781, HostID: "h1", Key: "hk_right"},
					hostcred.Entry{Server: "https://HADRON.example/", AppID: app3781, HostID: "h2", Key: "hk_wrong"})
			}, f, out, "team", "host", "run", "--once", "--config", cfg, "--server", "https://hadron.example")
			used := []call3781{}
			for _, c := range calls() {
				if c.op != "MyApp" {
					used = append(used, c)
				}
			}
			if key == "" {
				assertRefused3781(t, err, got, exitcode.AuthRequired, used, "h2", "state")
				return
			}
			if err != nil {
				t.Fatalf("%v\n%s", err, got)
			}
			assertOnly3781(t, calls(), key)
		})
	}
}

// A query is part of which server it is, and is never printed: it can carry a secret.
func TestHostConfig3781TheQueryIsNotPrinted(t *testing.T) {
	const server = "https://hadron.example?token=SECRET_QUERY_3781"
	// Each case names the refusal it is about: any other error would omit the query too, and prove nothing.
	for name, tc := range map[string]struct{ stored, says string }{
		"no match":    {"https://hadron.example", "this machine stores no host credential for"},
		"no app":      {server, "is for the config's App"},
		"probe fails": {server, "which App the stored key of host h1 is for failed"},
		"several":     {server, "more than one stored credential matches"},
		"not https":   {"http://hadron.example?token=SECRET_QUERY_3781", "refusing to send the stored key of host h1"},
	} {
		t.Run(name, func(t *testing.T) {
			app, asked, stored := "acme.com:eng-team", server, tc.stored
			stored2 := []hostcred.Entry{{Server: stored, AppID: app3781, HostID: "h1", Key: "hk_stored"}}
			switch name {
			case "no app":
				app = app3781
				stored2[0].AppID = other3781
			case "several":
				app = app3781
				stored2 = append(stored2, hostcred.Entry{Server: "https://HADRON.example?token=SECRET_QUERY_3781", AppID: app3781, HostID: "h2", Key: "hk_two"})
			case "not https":
				asked = stored
			}
			f, out := testFactory(t)
			var sent atomic.Int32
			f.HTTPClient = &http.Client{Transport: roundTrip3781(func(*http.Request) (*http.Response, error) {
				sent.Add(1)
				return nil, io.EOF
			})}
			got, err := exec3781(t, func() {
				store3781(t, stored2...)
			}, f, out, "team", "host", "run", "--once", "--config", config3781(t, app, ""), "--server", asked)
			if err == nil {
				t.Fatal("ran")
			}
			if !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("want the refusal saying %q, got: %v\n%s", tc.says, err, got)
			}
			if name == "probe fails" && sent.Load() == 0 {
				t.Error("the probe never reached the transport")
			}
			if strings.Contains(err.Error()+got, "SECRET_QUERY_3781") {
				t.Errorf("the query was printed: %v\n%s", err, got)
			}
		})
	}
}
