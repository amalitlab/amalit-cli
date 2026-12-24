package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// cli#4383 (named contexts, #4382): the gate's conditions 1 and 3 through the real commands.

// configFile4383 parses the saved config.toml, so a test reads what is on disk and not what a loader made of it.
func configFile4383(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "amalit", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := toml.Unmarshal(raw, &m); err != nil {
		t.Fatalf("config.toml is not TOML: %v\n%s", err, raw)
	}
	return m
}

// seedContexts4383 saves two contexts, "team" and "us", each holding a marker value for every key, and makes active
// the saved one when active is not "".
func seedContexts4383(t *testing.T, active string) {
	t.Helper()
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"team", "us"} {
		for _, k := range config.ContextKeys {
			if err := c.SetContext(name, k, name+"-"+k+"-before"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if active != "" {
		if err := c.SetActiveContext(active); err != nil {
			t.Fatal(err)
		}
	}
}

func contextValue4383(t *testing.T, name, key string) string {
	t.Helper()
	ctxs, _ := configFile4383(t)["contexts"].(map[string]any)
	tbl, _ := ctxs[name].(map[string]any)
	v, _ := tbl[key].(string)
	return v
}

// Condition 3: every settings writer writes into the ACTIVE context and into nothing else: not the top level, not
// another context. Each writer is run for a set and for a clear, under the saved context, under --context (which beats
// the saved one), and with no context at all (where the top level is written as it always was).
func TestEverySettingsWriterWritesIntoTheActiveContext4383(t *testing.T) {
	writers := []struct {
		name  string
		key   string
		set   []string
		value string
		clear []string
	}{
		{"app set-active", "app", []string{"app", "set-active", "hrn:app:acme.com:eng-team"}, "ama:app:acme.com:eng-team", []string{"app", "set-active", ""}},
		{"memory set-active", "memory", []string{"memory", "set-active", "hrn:mem:acme.com:kb"}, "hrn:mem:acme.com:kb", []string{"memory", "set-active", ""}},
		{"spec use", "spec_memory", []string{"spec", "use", "hrn:mem:acme.com:specs"}, "hrn:mem:acme.com:specs", []string{"spec", "use", ""}},
		{"org use", "org", []string{"org", "use", "--no-verify", "acme.com"}, "acme.com", []string{"org", "use", ""}},
		{"scope use", "scope", []string{"scope", "use", "--no-verify", "research"}, "research", []string{"scope", "use", ""}},
		{"config set", "memory", []string{"config", "set", "memory", "hrn:mem:acme.com:viaconfig"}, "hrn:mem:acme.com:viaconfig", []string{"config", "set", "memory", ""}},
		{"config set server", "server", []string{"config", "set", "server", "https://changed.example"}, "https://changed.example", []string{"config", "set", "server", ""}},
	}
	// One config home per subtest: testFactory makes a fresh one on every call, and a second call would hide the file
	// the first command wrote. Each command still gets its own Factory, as each real invocation does.
	run := func(t *testing.T, argv ...string) {
		t.Helper()
		home := os.Getenv("XDG_CONFIG_HOME")
		f, _ := testFactory(t)
		t.Setenv("XDG_CONFIG_HOME", home) // keep the home the subtest seeded
		root := NewRootCmd(f)
		root.SetArgs(argv)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
	}
	for _, w := range writers {
		t.Run(w.name+" under the saved context", func(t *testing.T) {
			testFactory(t) // sets the temp config home
			seedContexts4383(t, "team")
			run(t, w.set...)
			if got := contextValue4383(t, "team", w.key); got != w.value {
				t.Errorf("the active context's %s = %q, want %q", w.key, got, w.value)
			}
			if got := contextValue4383(t, "us", w.key); got != "us-"+w.key+"-before" {
				t.Errorf("another context's %s changed to %q", w.key, got)
			}
			if _, ok := configFile4383(t)[w.key]; ok {
				t.Errorf("%s leaked to the top level: %v", w.name, configFile4383(t)[w.key])
			}
			if w.key == "server" {
				// A context's server cannot be cleared while it holds other settings (#4385): they belong to that server.
				// The refusal itself is pinned in internal/config; here the server must simply survive the attempt.
				home := os.Getenv("XDG_CONFIG_HOME")
				f, _ := testFactory(t)
				t.Setenv("XDG_CONFIG_HOME", home)
				root := NewRootCmd(f)
				root.SetArgs(w.clear)
				if err := root.Execute(); err == nil || exitCodeFor(err) != 2 {
					t.Errorf("clearing the server of a context with other settings: err = %v, want a usage refusal", err)
				}
				if got := contextValue4383(t, "team", w.key); got != w.value {
					t.Errorf("the refused clear changed the context's server to %q", got)
				}
				return
			}
			run(t, w.clear...)
			if got := contextValue4383(t, "team", w.key); got != "" {
				t.Errorf("clearing left the active context's %s = %q", w.key, got)
			}
			if got := contextValue4383(t, "us", w.key); got != "us-"+w.key+"-before" {
				t.Errorf("clearing changed another context's %s to %q", w.key, got)
			}
		})
		t.Run(w.name+" under --context beats the saved one", func(t *testing.T) {
			testFactory(t)
			seedContexts4383(t, "team")
			run(t, append([]string{"--context", "us"}, w.set...)...)
			if got := contextValue4383(t, "us", w.key); got != w.value {
				t.Errorf("--context us: its %s = %q, want %q", w.key, got, w.value)
			}
			if got := contextValue4383(t, "team", w.key); got != "team-"+w.key+"-before" {
				t.Errorf("the saved context's %s changed to %q", w.key, got)
			}
		})
		t.Run(w.name+" with no context writes the top level, as before", func(t *testing.T) {
			testFactory(t)
			seedContexts4383(t, "")
			run(t, w.set...)
			if got, _ := configFile4383(t)[w.key].(string); got != w.value {
				t.Errorf("top-level %s = %q, want %q", w.key, got, w.value)
			}
			for _, name := range []string{"team", "us"} {
				if got := contextValue4383(t, name, w.key); got != name+"-"+w.key+"-before" {
					t.Errorf("context %s's %s changed to %q", name, w.key, got)
				}
			}
		})
	}
}

// recordingServer4383 answers every GraphQL request with an empty memory list and records the Authorization header of
// each request that reached it.
type recordingServer4383 struct {
	*httptest.Server
	mu   sync.Mutex
	auth []string
}

func newRecordingServer4383(t *testing.T) *recordingServer4383 {
	t.Helper()
	r := &recordingServer4383{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		r.mu.Lock()
		r.auth = append(r.auth, req.Header.Get("Authorization"))
		r.mu.Unlock()
		_, _ = w.Write([]byte(`{"data":{"memories":{"total":0,"items":[]}}}`))
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *recordingServer4383) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.auth...)
}

// Condition 1: a context's server never receives the token saved for another server's host, whether the contexts
// differ, the same context's server was changed, or --server overrides it. A stored token is keyed by the server's
// host (auth.Host); the credential is never carried by the context.
func TestAContextNeverSendsAnotherHostsToken4383(t *testing.T) {
	run := func(t *testing.T, tokens map[string]string, argv ...string) error {
		home := os.Getenv("XDG_CONFIG_HOME")
		f, _ := testFactory(t)
		t.Setenv("XDG_CONFIG_HOME", home)
		t.Setenv(store.EnvToken, "")
		f.TokenStoreFn = func() store.Store { return memStore(tokens) }
		root := NewRootCmd(f)
		root.SetArgs(argv)
		return root.Execute()
	}
	setup := func(t *testing.T) (a, b *recordingServer4383) {
		testFactory(t)
		t.Setenv(store.EnvToken, "") // the stored token is the only credential
		a, b = newRecordingServer4383(t), newRecordingServer4383(t)
		c, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.SetContext("a", "server", a.URL); err != nil {
			t.Fatal(err)
		}
		if err := c.SetContext("b", "server", b.URL); err != nil {
			t.Fatal(err)
		}
		return a, b
	}
	t.Run("the context that owns the token sends it", func(t *testing.T) {
		a, _ := setup(t)
		if err := run(t, map[string]string{auth.TokenKey(a.URL): "tok-A"}, "--context", "a", "memory", "ls"); err != nil {
			t.Fatal(err)
		}
		if got := a.seen(); len(got) == 0 || got[0] != "Bearer tok-A" {
			t.Errorf("server A saw %v, want its own token", got)
		}
	})
	t.Run("another context's server sees its own token, never A's", func(t *testing.T) {
		a, b := setup(t)
		tokens := map[string]string{auth.TokenKey(a.URL): "tok-A", auth.TokenKey(b.URL): "tok-B"}
		if err := run(t, tokens, "--context", "b", "memory", "ls"); err != nil {
			t.Fatal(err)
		}
		if got := b.seen(); len(got) == 0 || got[0] != "Bearer tok-B" {
			t.Errorf("server B saw %v, want only its own token", got)
		}
		if len(a.seen()) != 0 {
			t.Errorf("server A was contacted by a command that selected context b: %v", a.seen())
		}
	})
	t.Run("a context whose server has no stored token sends nothing, not another host's token", func(t *testing.T) {
		a, b := setup(t)
		err := run(t, map[string]string{auth.TokenKey(a.URL): "tok-A"}, "--context", "b", "memory", "ls")
		if err == nil || !strings.Contains(err.Error(), "not signed in") {
			t.Fatalf("err = %v, want the not-signed-in refusal", err)
		}
		if len(a.seen())+len(b.seen()) != 0 {
			t.Errorf("a request was sent although context b's server has no token: A=%v B=%v", a.seen(), b.seen())
		}
	})
	t.Run("changing a context's server does not carry the old host's token over", func(t *testing.T) {
		a, b := setup(t)
		c, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.SetContext("a", "server", b.URL); err != nil { // context a now points at B
			t.Fatal(err)
		}
		err = run(t, map[string]string{auth.TokenKey(a.URL): "tok-A"}, "--context", "a", "memory", "ls")
		if err == nil || !strings.Contains(err.Error(), "not signed in") {
			t.Fatalf("err = %v, want the not-signed-in refusal for the new server", err)
		}
		if len(a.seen())+len(b.seen()) != 0 {
			t.Errorf("the old host's token was sent after the context moved: A=%v B=%v", a.seen(), b.seen())
		}
	})
	t.Run("--server beats the context's server, and the token follows the server that is used", func(t *testing.T) {
		a, b := setup(t)
		tokens := map[string]string{auth.TokenKey(a.URL): "tok-A", auth.TokenKey(b.URL): "tok-B"}
		if err := run(t, tokens, "--context", "a", "--server", b.URL, "memory", "ls"); err != nil {
			t.Fatal(err)
		}
		if got := b.seen(); len(got) == 0 || got[0] != "Bearer tok-B" {
			t.Errorf("server B saw %v, want its own token", got)
		}
		if len(a.seen()) != 0 {
			t.Errorf("server A was contacted although --server named B: %v", a.seen())
		}
	})
}

// SECURITY F1: an unknown context is refused (exit 2) by --context, by AMALIT_CONTEXT and by a stale saved name, and no
// request reaches any server: it never falls back to the default one.
func TestAnUnknownContextIsRefusedAndNothingIsSent4383(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv []string
		env  string
		save string
	}{
		{"--context", []string{"--context", "nope", "memory", "ls"}, "", ""},
		{"AMALIT_CONTEXT", []string{"memory", "ls"}, "nope", ""},
		{"a stale saved name", []string{"memory", "ls"}, "", "gone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := testFactory(t)
			srv := newRecordingServer4383(t)
			t.Setenv(store.EnvToken, "")
			t.Setenv(config.EnvContext, tc.env)
			c, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			if err := c.SetContext("real", "server", srv.URL); err != nil {
				t.Fatal(err)
			}
			if tc.save != "" {
				// A saved name whose context was removed by hand.
				path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "amalit", "config.toml")
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append([]byte("context = \""+tc.save+"\"\n"), raw...), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			f.TokenStoreFn = func() store.Store { return memStore{auth.TokenKey(srv.URL): "tok"} }
			root := NewRootCmd(f)
			root.SetArgs(tc.argv)
			err = root.Execute()
			if err == nil || !strings.Contains(err.Error(), "context does not exist") {
				t.Fatalf("err = %v, want the unknown-context refusal", err)
			}
			if got := exitCodeFor(err); got != 2 {
				t.Errorf("exit code = %d, want 2", got)
			}
			if len(srv.seen()) != 0 {
				t.Errorf("a request was sent although the context does not exist: %v", srv.seen())
			}
		})
	}
}

// --server on the command line names the host this command uses, so the saved settings of another host are not sent
// to it, and the ones of that host are (the Factory hands the flag to the config).
func TestServerFlagDropsTheSavedSettingsOfAnotherHost4383(t *testing.T) {
	f, _ := testFactory(t)
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetContext("team", "server", "https://team.example"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetContext("team", "memory", "hrn:mem:team:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	f.ContextFlag, f.ServerFlag = "", "https://other.example"
	cfg, err := f.Config()
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Memory(); got != "" {
		t.Errorf("--server https://other.example still received the team context's memory %q", got)
	}
	f2, _ := testFactory(t)
	c2, _ := config.Load()
	_ = c2.SetContext("team", "server", "https://team.example")
	_ = c2.SetContext("team", "memory", "hrn:mem:team:m")
	_ = c2.SetActiveContext("team")
	f2.ServerFlag = "https://team.example"
	cfg2, err := f2.Config()
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg2.Memory(); got != "hrn:mem:team:m" {
		t.Errorf("--server naming the context's own host: memory = %q", got)
	}
}
