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
		if err := run(t, map[string]string{auth.Host(a.URL): "tok-A"}, "--context", "a", "memory", "ls"); err != nil {
			t.Fatal(err)
		}
		if got := a.seen(); len(got) == 0 || got[0] != "Bearer tok-A" {
			t.Errorf("server A saw %v, want its own token", got)
		}
	})
	t.Run("another context's server never sees it", func(t *testing.T) {
		a, b := setup(t)
		_ = run(t, map[string]string{auth.Host(a.URL): "tok-A"}, "--context", "b", "memory", "ls")
		for _, h := range b.seen() {
			if strings.Contains(h, "tok-A") {
				t.Errorf("server B was sent server A's token: %q", h)
			}
		}
		if len(a.seen()) != 0 {
			t.Errorf("server A was contacted by a command that selected context b: %v", a.seen())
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
		_ = run(t, map[string]string{auth.Host(a.URL): "tok-A"}, "--context", "a", "memory", "ls")
		for _, h := range b.seen() {
			if strings.Contains(h, "tok-A") {
				t.Errorf("after context a moved to server B, B was sent A's token: %q", h)
			}
		}
	})
	t.Run("--server beats the context's server, and the token follows the server that is used", func(t *testing.T) {
		a, b := setup(t)
		tokens := map[string]string{auth.Host(a.URL): "tok-A", auth.Host(b.URL): "tok-B"}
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
