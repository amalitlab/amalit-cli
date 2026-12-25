package auth

import (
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

// unreadableKeyStore is the mock keychain with one key whose read fails.
type unreadableKeyStore struct {
	store.Keyring
	bad string
}

func (s unreadableKeyStore) Get(k string) (string, error) {
	if k == s.bad {
		return "", errors.New("keychain: item unreadable")
	}
	return s.Keyring.Get(k)
}

// stopRig is a Factory on server over a mock keychain holding seed, with stderr
// captured and a purge that records each key and fails on the keys in fail.
type stopRig struct {
	f      *cmdutil.Factory
	errOut *strings.Builder
	purged []string
	fail   map[string]bool
}

func newStopRig(t *testing.T, server string, client *http.Client, seed map[string]string, st store.Store) *stopRig {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_TOKEN", "")
	t.Setenv("AMALIT_ALLOW_HTTP", "")
	keyring.MockInit()
	for k, v := range seed {
		if err := (store.Keyring{}).Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	r := &stopRig{errOut: &strings.Builder{}, fail: map[string]bool{}}
	streams, _, _ := output.Test()
	streams.Out, streams.ErrOut = output.Tracked(&strings.Builder{}), r.errOut
	r.f = cmdutil.NewFactory()
	r.f.IOStreams = streams
	r.f.ServerFlag = server
	r.f.HTTPClient = client
	r.f.TokenStoreFn = func() store.Store { return st }
	return r
}

func (r *stopRig) purge(key string) (bool, error) {
	r.purged = append(r.purged, key)
	if r.fail[key] {
		return false, errors.New("purge failed: " + key)
	}
	return true, nil
}

// failingStopServer answers StopImpersonation, failing the first call when failFirst
// is set, and records the bearer token of each call.
func failingStopServer(t *testing.T, failFirst bool) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var bearers []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "StopImpersonation") {
			_, _ = io.WriteString(w, `{"data":{}}`)
			return
		}
		mu.Lock()
		bearers = append(bearers, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		first := len(bearers) == 1
		mu.Unlock()
		if failFirst && first {
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"stopImpersonation":{"id":"s","endedAt":"2026-12-25T00:00:00Z"}}}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(bearers) }
}

// cli#4488 item 1 (the gate's build condition): when the second key cannot be read,
// stop still stops and purges the session the first key holds, then returns the read
// error, so the command exits non-zero without leaving that session running.
func TestImpersonateStopEndsTheReadableSessionWhenAKeyIsUnreadable4488(t *testing.T) {
	srv, bearers := failingStopServer(t, false)
	newKey := srv.URL + "#impersonation"
	oldKey := strings.TrimPrefix(srv.URL, "https://") + "#impersonation"
	if got := authpkg.ImpersonationKeys(srv.URL); !slices.Equal(got, []string{newKey, oldKey}) {
		t.Fatalf("test keys %q do not match ImpersonationKeys %q", []string{newKey, oldKey}, got)
	}
	live := impToken(t, time.Hour, "s1")
	r := newStopRig(t, srv.URL, srv.Client(), map[string]string{newKey: live}, unreadableKeyStore{bad: oldKey})
	err := runStopImpersonation(stopCmd(r.f), r.f, r.purge)
	if err == nil || !strings.Contains(err.Error(), "keychain: item unreadable") {
		t.Errorf("err = %v, want the unreadable key's error", err)
	}
	if got := bearers(); !slices.Equal(got, []string{live}) {
		t.Errorf("server stops: %d sent, want 1, with the readable key's token", len(got))
	}
	if !slices.Equal(r.purged, []string{newKey, oldKey}) {
		t.Errorf("purged %q, want both keys %q", r.purged, []string{newKey, oldKey})
	}
}

// Every key unreadable: nothing to stop, and the read error is returned, never
// "no active session".
func TestImpersonateStopReportsAnUnreadableStore4488(t *testing.T) {
	r := newStopRig(t, "https://x4488.example", nil, nil, unreadableKeyStore{bad: "https://x4488.example#impersonation"})
	err := runStopImpersonation(stopCmd(r.f), r.f, r.purge)
	if err == nil || !strings.Contains(err.Error(), "keychain: item unreadable") {
		t.Errorf("err = %v, want the read error", err)
	}
	if strings.Contains(r.errOut.String(), "No active impersonation session") {
		t.Error("an unreadable store was reported as no active session")
	}
}

// cli#4488 item 2: a failed first server stop still sends the second, warns, and
// both keys are purged.
func TestImpersonateStopFailedServerStopStillStopsTheOtherSession4488(t *testing.T) {
	srv, bearers := failingStopServer(t, true)
	newKey := srv.URL + "#impersonation"
	oldKey := strings.TrimPrefix(srv.URL, "https://") + "#impersonation"
	live1, live2 := impToken(t, time.Hour, "s1"), impToken(t, time.Hour, "s2")
	r := newStopRig(t, srv.URL, srv.Client(), map[string]string{newKey: live1, oldKey: live2}, store.Keyring{})
	if err := runStopImpersonation(stopCmd(r.f), r.f, r.purge); err != nil {
		t.Fatal(err)
	}
	if got := bearers(); !slices.Equal(got, []string{live1, live2}) {
		t.Errorf("server stops: %d sent, want 2 (the second after the first failed)", len(got))
	}
	if !strings.Contains(r.errOut.String(), "warning: server stop failed") {
		t.Errorf("no warning for the failed stop; stderr %q", r.errOut.String())
	}
	if !slices.Equal(r.purged, []string{newKey, oldKey}) {
		t.Errorf("purged %q, want both keys", r.purged)
	}
}

// A client that cannot be built (here: a token refused over plain http to a host that
// is not loopback) is warned about, not dropped silently; the key is still purged.
func TestImpersonateStopWarnsWhenTheClientCannotBeBuilt4488(t *testing.T) {
	const server = "http://x4488.example"
	key := server + "#impersonation"
	tok := impToken(t, time.Hour, "s1")
	r := newStopRig(t, server, nil, map[string]string{key: tok}, store.Keyring{})
	if err := runStopImpersonation(stopCmd(r.f), r.f, r.purge); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.errOut.String(), "warning: could not stop the session on the server") {
		t.Errorf("the client error was dropped silently; stderr %q", r.errOut.String())
	}
	if strings.Contains(r.errOut.String(), tok) {
		t.Error("the warning printed the impersonation token")
	}
	if !slices.Equal(r.purged, []string{key}) {
		t.Errorf("purged %q, want %q", r.purged, []string{key})
	}
}

// cli#4488 item 3: logout reports a failure on either side of its two purges, and
// both when both fail; every key is tried in every case.
func TestLogoutReportsEitherPurgeFailure4488(t *testing.T) {
	const server = "https://x4488.example"
	keys := []string{server + "#impersonation", "x4488.example#impersonation", server, "x4488.example"}
	for name, failing := range map[string][]string{
		"impersonation key fails": {keys[0]},
		"credential key fails":    {keys[2]},
		"both fail":               {keys[1], keys[3]},
	} {
		r := newStopRig(t, server, nil, nil, store.Keyring{})
		for _, k := range failing {
			r.fail[k] = true
		}
		err := runLogout(r.f, r.purge)
		if err == nil {
			t.Errorf("%s: logout hid the failure", name)
			continue
		}
		for _, k := range failing {
			if !strings.Contains(err.Error(), "purge failed: "+k) {
				t.Errorf("%s: error %q does not report %q", name, err, k)
			}
		}
		if !slices.Equal(r.purged, keys) {
			t.Errorf("%s: purged %q, want every key %q", name, r.purged, keys)
		}
	}
}

// An unreadable key and a failed purge are both reported: neither error hides the other.
func TestImpersonateStopReportsBothTheReadAndThePurgeError4488(t *testing.T) {
	srv, _ := failingStopServer(t, false)
	newKey := srv.URL + "#impersonation"
	oldKey := strings.TrimPrefix(srv.URL, "https://") + "#impersonation"
	r := newStopRig(t, srv.URL, srv.Client(), map[string]string{newKey: impToken(t, time.Hour, "s1")}, unreadableKeyStore{bad: oldKey})
	r.fail[newKey] = true
	err := runStopImpersonation(stopCmd(r.f), r.f, r.purge)
	if err == nil || !strings.Contains(err.Error(), "keychain: item unreadable") || !strings.Contains(err.Error(), "purge failed: "+newKey) {
		t.Errorf("err = %v, want both the read error and the purge error", err)
	}
}
