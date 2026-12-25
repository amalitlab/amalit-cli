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

	"github.com/zalando/go-keyring"

	authpkg "github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func impToken4486(t *testing.T, exp time.Duration, sid string) string {
	t.Helper()
	p, err := json.Marshal(map[string]any{"exp": time.Now().Add(exp).Unix(), "imp": map[string]string{"sid": sid}})
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"HS256"}`)) + "." + enc(p) + "." + enc([]byte("sig"))
}

// stopServer4486 answers StopImpersonation and records the bearer token of each call.
func stopServer4486(t *testing.T) (*httptest.Server, func() []string) {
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
// order; an expired token gets no server call; both keys are purged either way.
func TestImpersonateStopEndsEachLiveSession4486(t *testing.T) {
	live1, live2 := impToken4486(t, time.Hour, "s1"), impToken4486(t, time.Hour, "s2")
	expired := impToken4486(t, -time.Hour, "s0")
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
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("AMALIT_TOKEN", "")
			keyring.MockInit()
			srv, bearers := stopServer4486(t)
			newKey := authpkg.ImpersonationHostKey(srv.URL)
			oldKey := authpkg.Host(srv.URL) + "#impersonation"
			for k, v := range map[string]string{newKey: tc.newTok, oldKey: tc.oldTok} {
				if err := (store.Keyring{}).Set(k, v); err != nil {
					t.Fatal(err)
				}
			}
			streams, _, _ := output.Test()
			streams.Out, streams.ErrOut = output.Tracked(&strings.Builder{}), &strings.Builder{}
			f := cmdutil.NewFactory()
			f.IOStreams = streams
			f.ServerFlag = srv.URL
			f.HTTPClient = srv.Client()
			f.TokenStoreFn = func() store.Store { return store.Keyring{} }
			if err := impStop4481(f); err != nil {
				t.Fatal(err)
			}
			if got := bearers(); !slices.Equal(got, tc.want) {
				t.Errorf("server stops sent with %d tokens %v, want %d", len(got), got, len(tc.want))
			}
			for _, k := range []string{newKey, oldKey} {
				if _, err := (store.Keyring{}).Get(k); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("stop left %q behind (err %v)", k, err)
				}
			}
		})
	}
}

// cli#4486 item 2: a failed impersonation purge does not skip the credential keys;
// logout tries every key and returns the failure.
func TestLogoutPurgesCredentialKeysPastAFailedImpersonationPurge4486(t *testing.T) {
	f, purged := impEnv4481(t, nil, impNew4481)
	cmd := newCmdLogout(f)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err == nil {
		t.Error("logout hid the failed impersonation purge")
	}
	want := []string{impNew4481, impOld4481, "https://x4481.example", "x4481.example"}
	if !slices.Equal(*purged, want) {
		t.Errorf("logout purged %q, want %q: a failed impersonation purge skipped the credential keys", *purged, want)
	}
}

// pickStopTokens keeps live tokens in read order, each once, and drops expired,
// malformed and non-impersonation tokens.
func TestPickStopTokens4486(t *testing.T) {
	live1, live2 := impToken4486(t, time.Hour, "s1"), impToken4486(t, time.Hour, "s2")
	expired := impToken4486(t, -time.Hour, "s0")
	for name, tc := range map[string]struct{ in, want []string }{
		"none":                   {nil, []string{}},
		"expired then live":      {[]string{expired, live2}, []string{live2}},
		"two live, in order":     {[]string{live2, live1}, []string{live2, live1}},
		"one session, both keys": {[]string{live1, live1}, []string{live1}},
		"malformed":              {[]string{"not-a-jwt", expired}, []string{}},
	} {
		if got := pickStopTokens(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %d tokens, want %d", name, len(got), len(tc.want))
		}
	}
}
