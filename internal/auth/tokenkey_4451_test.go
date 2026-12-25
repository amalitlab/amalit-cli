package auth

import (
	"errors"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
)

// mapStore is an in-memory store keyed exactly as the caller keys it.
type mapStore struct{ m map[string]string }

func newMapStore(kv ...string) *mapStore {
	s := &mapStore{m: map[string]string{}}
	for i := 0; i+1 < len(kv); i += 2 {
		s.m[kv[i]] = kv[i+1]
	}
	return s
}
func (*mapStore) Name() string { return "map" }
func (s *mapStore) Get(k string) (string, error) {
	if v, ok := s.m[k]; ok {
		return v, nil
	}
	return "", store.ErrNotFound
}
func (s *mapStore) Set(k, v string) error { s.m[k] = v; return nil }
func (s *mapStore) Delete(k string) error {
	if _, ok := s.m[k]; !ok {
		return store.ErrNotFound
	}
	delete(s.m, k)
	return nil
}

// cli#4451: the token key carries the scheme, so an https sign-in is never sent to http.
func TestTokenKeyNormalizes4451(t *testing.T) {
	same := [][]string{
		{"https://x", "https://x:443", "https://X", "HTTPS://x/", "https://x/some/path", "https://X:443/"},
		{"http://x", "http://x:80", "HTTP://X/"},
		{"https://[::1]", "https://[::1]:443"},
	}
	for _, group := range same {
		want := TokenKey(group[0])
		for _, s := range group[1:] {
			if got := TokenKey(s); got != want {
				t.Errorf("TokenKey(%q) = %q, want %q (same as %q)", s, got, want, group[0])
			}
		}
	}
	distinct := [][2]string{
		{"https://x", "http://x"},
		{"https://x", "https://x:8443"},
		{"http://x", "http://x:8080"},
		{"https://localhost", "http://localhost"},
		{"https://x", "https://y"},
		{"https://x:80", "https://x"},
		{"http://x:443", "http://x"},
	}
	for _, p := range distinct {
		if TokenKey(p[0]) == TokenKey(p[1]) {
			t.Errorf("TokenKey(%q) == TokenKey(%q) = %q, want different keys", p[0], p[1], TokenKey(p[0]))
		}
	}
	if got := TokenKey("https://X:8443/p"); got != "https://x:8443" {
		t.Errorf("TokenKey = %q, want https://x:8443", got)
	}
	if got := TokenKey("HTTP://[::1]:8080"); got != "http://[::1]:8080" {
		t.Errorf("TokenKey = %q, want http://[::1]:8080", got)
	}
	// Not a URL with a host: the input is the key, as Host did.
	if got := TokenKey("localhost:8080"); got != "localhost:8080" {
		t.Errorf("TokenKey(no scheme) = %q, want the input", got)
	}
}

// Host is unchanged: host identity keeps its old, scheme-less meaning.
func TestHostUnchanged4451(t *testing.T) {
	if got := Host("https://X:443/p"); got != "X:443" {
		t.Errorf("Host = %q, want X:443", got)
	}
}

func TestResolveTokenSchemeAware4451(t *testing.T) {
	t.Setenv(store.EnvToken, "")
	resolve := func(st store.Store, server string) string {
		t.Helper()
		tok, _, err := ResolveToken(st, server)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	// A token a login to https://x stored is not used for http://x.
	st := newMapStore(TokenKey("https://x"), "tok-https")
	if got := resolve(st, "http://x"); got != "" {
		t.Errorf("https token reached http://x: %q", got)
	}
	if got := resolve(st, "http://localhost"); got != "" {
		t.Errorf("token reached http://localhost: %q", got)
	}
	if got := resolve(st, "https://X:443/"); got != "tok-https" {
		t.Errorf("https://X:443/ = %q, want tok-https", got)
	}
	// The old key (Host as written) still signs an https server in, never an http one.
	old := newMapStore("x", "tok-old")
	if got := resolve(old, "https://x"); got != "tok-old" {
		t.Errorf("old key not used for https://x: %q", got)
	}
	if got := resolve(old, "http://x"); got != "" {
		t.Errorf("old key used for http://x: %q", got)
	}
	if got := resolve(newMapStore("localhost:8080", "tok-old"), "http://localhost:8080"); got != "" {
		t.Errorf("old key used for http://localhost:8080: %q", got)
	}
	// The new key wins over the old one, and the old one is never rewritten or deleted on read.
	both := newMapStore("x", "tok-old", TokenKey("https://x"), "tok-new")
	if got := resolve(both, "https://x"); got != "tok-new" {
		t.Errorf("new key must win: %q", got)
	}
	if got := resolve(old, "https://x"); got != "tok-old" || len(old.m) != 1 || old.m["x"] != "tok-old" {
		t.Errorf("a read changed the store: %v", old.m)
	}
	// AMALIT_TOKEN still overrides everything.
	t.Setenv(store.EnvToken, "env")
	if tok, src, _ := ResolveToken(st, "http://x"); tok != "env" || src != SourceEnv {
		t.Errorf("env override = (%q, %q)", tok, src)
	}
}

func TestTokenKeysFallbackIsHTTPSOnly4451(t *testing.T) {
	if got := TokenKeys("https://X"); len(got) != 2 || got[0] != "https://x" || got[1] != "X" {
		t.Errorf("TokenKeys(https) = %v, want [https://x X]", got)
	}
	for _, s := range []string{"http://x", "HTTP://x", "ftp://x", "localhost:8080"} {
		if got := TokenKeys(s); len(got) != 1 {
			t.Errorf("TokenKeys(%q) = %v, want the new key alone", s, got)
		}
	}
}

type errStore struct {
	*mapStore
	failKey string
}

func (s errStore) Get(k string) (string, error) {
	if k == s.failKey {
		return "", errors.New("keychain: access denied")
	}
	return s.mapStore.Get(k)
}

// A store failure on any key aborts the lookup: it never reads as "signed out" and never reaches the old key.
func TestStoredTokenFailsLoudOnAStoreError4451(t *testing.T) {
	st := errStore{newMapStore("x", "tok-old"), TokenKey("https://x")}
	if tok, err := StoredToken(st, "https://x"); err == nil || tok != "" {
		t.Errorf("StoredToken = (%q, %v), want the store error and no token", tok, err)
	}
}

// An empty token under the new key is no credential, so the https fallback still answers.
func TestStoredTokenEmptyNewKeyFallsBack4451(t *testing.T) {
	st := newMapStore(TokenKey("https://x"), "", "x", "tok-old")
	if tok, err := StoredToken(st, "https://x"); err != nil || tok != "tok-old" {
		t.Errorf("StoredToken = (%q, %v), want tok-old", tok, err)
	}
	if tok, err := StoredToken(newMapStore(TokenKey("http://x"), "", "x", "tok-old"), "http://x"); err != nil || tok != "" {
		t.Errorf("an http server read the old key: (%q, %v)", tok, err)
	}
}

// Userinfo, query and fragment are not part of the key.
func TestTokenKeyIgnoresUserinfoQueryFragment4451(t *testing.T) {
	want := TokenKey("https://x")
	for _, s := range []string{"https://user:pw@x", "https://x?a=b", "https://x/#f", "https://u@X:443/p?q#f"} {
		if got := TokenKey(s); got != want {
			t.Errorf("TokenKey(%q) = %q, want %q", s, got, want)
		}
	}
}

// cli#4462 (c): an empty token under the new key passes the read on to the old key,
// and a failure there is returned, not read as "signed out".
func TestStoredTokenOldKeyFailsAfterAnEmptyNewKey4462(t *testing.T) {
	st := errStore{newMapStore(TokenKey("https://x"), ""), "x"}
	tok, err := StoredToken(st, "https://x")
	if err == nil || tok != "" {
		t.Errorf("StoredToken = (%q, %v), want the old key's store error and no token", tok, err)
	}
	if err != nil && !strings.Contains(err.Error(), "keychain: access denied") {
		t.Errorf("err = %v, want the old key's failure", err)
	}
}
