package cmdutil

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// The default host is a contract: tokens are sent to it (#4193).
func TestDefaultServerIsTheAmalitAPIHost4193(t *testing.T) {
	if config.DefaultServer != "https://api-us.amalit.ai" {
		t.Fatalf("DefaultServer = %q", config.DefaultServer)
	}
}

// Either root names the platform specs corpus, whichever one the server emits,
// so the frame lint does not silently stop applying (#4193 review P1).
func TestIsPlatformSpecsMemoryAcceptsBothRoots4193(t *testing.T) {
	for _, ref := range []string{
		"ama:mem:us.amalit.ai:specs", "us.amalit.ai::specs", "us.amalit.ai:specs",
		"ama:mem:hadronmemory.com:specs", "hadronmemory.com::specs", "ama:memory:hadronmemory.com::specs",
	} {
		if !IsPlatformSpecsMemory(ref) {
			t.Errorf("%q should name the platform specs corpus", ref)
		}
	}
	for _, ref := range []string{"ama:mem:us.amalit.ai:dev", "ama:mem:micromentor.org:specs", "specs", ""} {
		if IsPlatformSpecsMemory(ref) {
			t.Errorf("%q should not name the platform specs corpus", ref)
		}
	}
}

type fixedStore map[string]string

func (fixedStore) Name() string { return "fixed" }
func (s fixedStore) Get(h string) (string, error) {
	if v, ok := s[h]; ok {
		return v, nil
	}
	return "", store.ErrNotFound
}
func (fixedStore) Set(string, string) error { return nil }
func (fixedStore) Delete(string) error      { return nil }

// A sign-in saved for the old default host is not sent to the new one; the
// error says so instead of reading as a logout (#4193 review P2).
func TestNotSignedInOnTheMovedDefaultSaysSo4193(t *testing.T) {
	t.Setenv(store.EnvToken, "")
	t.Setenv("AMALIT_SERVER", "")
	old := fixedStore{auth.TokenKey(legacyDefaultServer): "old-host-token"}

	f := NewFactory()
	f.ServerFlag = config.DefaultServer
	f.TokenStoreFn = func() store.Store { return old }
	_, err := f.GraphQLClient()
	if err == nil || !strings.Contains(err.Error(), "default server moved") || strings.Contains(err.Error(), "old-host-token") {
		t.Fatalf("want the moved-default hint and no token, got %v", err)
	}

	// No stored old credential: the plain message, no hint.
	g := NewFactory()
	g.ServerFlag = config.DefaultServer
	g.TokenStoreFn = func() store.Store { return fixedStore{} }
	if _, err := g.GraphQLClient(); err == nil || strings.Contains(err.Error(), "moved") {
		t.Fatalf("want the plain not-signed-in error, got %v", err)
	}

	// Another server: never hinted, and the old token is never offered to it.
	h := NewFactory()
	h.ServerFlag = "https://other.example"
	h.TokenStoreFn = func() store.Store { return old }
	if _, err := h.GraphQLClient(); err == nil || strings.Contains(err.Error(), "moved") {
		t.Fatalf("want the plain error on a non-default server, got %v", err)
	}
}
