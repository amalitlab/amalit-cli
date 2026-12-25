package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	authpkg "github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
)

// impToken is an unsigned impersonation JWT with the given lifetime and session id.
func impToken(t *testing.T, exp time.Duration, sid string) string {
	t.Helper()
	return unsignedJWT(t, map[string]any{"exp": time.Now().Add(exp).Unix(), "imp": map[string]string{"sid": sid}})
}

// unsignedJWT is a JWT-shaped string carrying claims, enough for the CLI's local checks.
func unsignedJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	p, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"HS256"}`)) + "." + enc(p) + "." + enc([]byte("sig"))
}

// stopServer answers StopImpersonation and records the bearer token of each call.
func stopServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var bearers []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "StopImpersonation") {
			mu.Lock()
			bearers = append(bearers, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			mu.Unlock()
		}
		_, _ = io.WriteString(w, `{"data":{"stopImpersonation":{"id":"s","endedAt":"2026-12-25T00:00:00Z"}}}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(bearers) }
}

// cli#4486 item 1: stop ends every live session the two keys hold, once each, in key
// order; an expired token gets no server call; both keys are purged either way, and
// nothing is printed to stderr.
func TestImpersonateStopEndsEachLiveSession4486(t *testing.T) {
	live1, live2 := impToken(t, time.Hour, "s1"), impToken(t, time.Hour, "s2")
	expired := impToken(t, -time.Hour, "s0")
	names := map[string]string{live1: "live1", live2: "live2", expired: "expired"}
	for name, tc := range map[string]struct {
		newTok, oldTok string
		want           []string
	}{
		"two live sessions":           {live1, live2, []string{live1, live2}},
		"new expired, old live":       {expired, live2, []string{live2}},
		"new live, old expired":       {live1, expired, []string{live1}},
		"one session under both keys": {live1, live1, []string{live1}},
		"both expired":                {expired, expired, nil},
	} {
		t.Run(name, func(t *testing.T) {
			srv, bearers := stopServer(t)
			// The keys are written out from the server URL, not derived through
			// the code under test, and checked against ImpersonationKeys once.
			newKey := srv.URL + "#impersonation"
			oldKey := strings.TrimPrefix(srv.URL, "https://") + "#impersonation"
			if got := authpkg.ImpersonationKeys(srv.URL); !slices.Equal(got, []string{newKey, oldKey}) {
				t.Fatalf("ImpersonationKeys = %q, want %q", got, []string{newKey, oldKey})
			}
			r := newStopRig(t, srv.URL, srv.Client(), map[string]string{newKey: tc.newTok, oldKey: tc.oldTok}, store.Keyring{})
			if err := runStopImpersonation(stopCmd(r.f), r.f, store.Purge); err != nil {
				t.Fatal(err)
			}
			if got := bearers(); !slices.Equal(got, tc.want) {
				t.Errorf("server stops sent with %v, want %v", label(got, names), label(tc.want, names))
			}
			for _, k := range []string{newKey, oldKey} {
				if _, err := (store.Keyring{}).Get(k); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("stop left %q behind (err %v)", k, err)
				}
			}
			if r.errOut.Len() != 0 {
				t.Errorf("stderr = %q, want nothing", r.errOut.String())
			}
		})
	}
}

// label names each token for a failure message, so a test never prints a token.
func label(tokens []string, names map[string]string) []string {
	out := []string{}
	for _, t := range tokens {
		if n, ok := names[t]; ok {
			out = append(out, n)
		} else {
			out = append(out, "?")
		}
	}
	return out
}

// pickStopTokens keeps live tokens in read order, each once, and drops expired,
// malformed and non-impersonation tokens.
func TestPickStopTokens4486(t *testing.T) {
	live1, live2 := impToken(t, time.Hour, "s1"), impToken(t, time.Hour, "s2")
	expired := impToken(t, -time.Hour, "s0")
	noImp := unsignedJWT(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "sub": "u1"})
	names := map[string]string{live1: "live1", live2: "live2", expired: "expired", noImp: "live, no imp claim", "not-a-jwt": "malformed"}
	for name, tc := range map[string]struct{ in, want []string }{
		"none":                   {nil, []string{}},
		"expired then live":      {[]string{expired, live2}, []string{live2}},
		"two live, in order":     {[]string{live2, live1}, []string{live2, live1}},
		"one session, both keys": {[]string{live1, live1}, []string{live1}},
		"malformed":              {[]string{"not-a-jwt", expired}, []string{}},
		"live but no imp claim":  {[]string{noImp, live1}, []string{live1}},
	} {
		if got := pickStopTokens(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, label(got, names), label(tc.want, names))
		}
	}
}
