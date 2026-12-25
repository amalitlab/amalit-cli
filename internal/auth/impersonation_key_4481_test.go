package auth

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// The keys are spelled out, not derived, so a change to the key shape shows here.
const (
	impKeyHTTPS = "https://x.example#impersonation" // a login over https, this CLI
	impKeyHTTP  = "http://x.example#impersonation"  // a login over http, this CLI
	impKeyOld   = "x.example#impersonation"         // any login, an earlier CLI
)

// recordPurges returns a purge that records each key and fails on failKey.
func recordPurges(failKey string) (func(string) (bool, error), *[]string) {
	var got []string
	return func(key string) (bool, error) {
		got = append(got, key)
		if key == failKey {
			return false, errors.New("keychain: access denied")
		}
		return true, nil
	}, &got
}

// cli#4481: the impersonation key carries the scheme; https also reads the old key.
func TestImpersonationKeysCarryTheScheme4481(t *testing.T) {
	for server, want := range map[string][]string{
		"https://x.example": {impKeyHTTPS, impKeyOld},
		// The new key is normalized (scheme and host lower-cased, default port
		// dropped); the old one is Host as an earlier CLI wrote it, unnormalized,
		// because that is the exact key such a CLI stored the token under.
		"https://X.example:443": {impKeyHTTPS, "X.example:443#impersonation"},
		"http://x.example":      {impKeyHTTP},
		"http://x.example:80":   {impKeyHTTP},
	} {
		if got := ImpersonationKeys(server); !slices.Equal(got, want) {
			t.Errorf("ImpersonationKeys(%q) = %q, want %q", server, got, want)
		}
	}
	if got := ImpersonationKey("https://x.example"); got != impKeyHTTPS {
		t.Errorf("ImpersonationKey = %q, want %q", got, impKeyHTTPS)
	}
	if ImpersonationKey("https://x.example") == TokenKey("https://x.example") {
		t.Error("the impersonation key collides with the credential key")
	}
}

// An impersonation over https is never read for http: neither under its new key nor
// under the old scheme-less key an earlier CLI wrote.
func TestImpersonationOverHTTPSIsNotReadForHTTP4481(t *testing.T) {
	live := makeImpToken(t, time.Now().Add(time.Hour).Unix(), true)
	for _, key := range []string{impKeyHTTPS, impKeyOld} {
		st := &mutableStore{tokens: map[string]string{key: live}}
		if got, err := ResolveImpersonationToken(st, "http://x.example"); got != "" || err != nil {
			t.Errorf("http read the token filed under %q: (%q, %v)", key, got, err)
		}
	}
}

// https reads its new key, then the old key; the new key wins when both are live.
func TestImpersonationHTTPSReadsNewThenOldKey4481(t *testing.T) {
	newTok := makeImpToken(t, time.Now().Add(time.Hour).Unix(), true)
	oldTok := makeImpToken(t, time.Now().Add(2*time.Hour).Unix(), true)
	for name, tc := range map[string]struct {
		tokens map[string]string
		want   string
	}{
		"new key":        {map[string]string{impKeyHTTPS: newTok}, newTok},
		"old key":        {map[string]string{impKeyOld: oldTok}, oldTok},
		"both, new wins": {map[string]string{impKeyHTTPS: newTok, impKeyOld: oldTok}, newTok},
	} {
		got, err := ResolveImpersonationToken(&mutableStore{tokens: tc.tokens}, "https://x.example")
		if got != tc.want || err != nil {
			t.Errorf("%s: (%q, %v), want %q", name, got, err, tc.want)
		}
	}
	got, _ := ResolveImpersonationToken(&mutableStore{tokens: map[string]string{impKeyHTTP: newTok}}, "http://x.example")
	if got != newTok {
		t.Errorf("http did not read its own key: %q", got)
	}
}

// An expired token is purged from the key it was read from, and the read goes on to
// the next key.
func TestImpersonationExpiredTokenPurgesItsOwnKey4481(t *testing.T) {
	expired := makeImpToken(t, time.Now().Add(-time.Hour).Unix(), true)
	live := makeImpToken(t, time.Now().Add(time.Hour).Unix(), true)

	purge, purged := recordPurges("")
	got, _ := resolveImpersonationToken(&mutableStore{tokens: map[string]string{impKeyOld: expired}}, "https://x.example", purge)
	if got != "" || !slices.Equal(*purged, []string{impKeyOld}) {
		t.Errorf("expired under the old key: got %q, purged %q; want none and the old key", got, *purged)
	}

	purge, purged = recordPurges("")
	got, _ = resolveImpersonationToken(&mutableStore{tokens: map[string]string{impKeyHTTPS: expired, impKeyOld: live}}, "https://x.example", purge)
	if got != live || !slices.Equal(*purged, []string{impKeyHTTPS}) {
		t.Errorf("expired under the new key: got %q, purged %q; want the old key's live token and the new key purged", got, *purged)
	}
}

// A lock timeout on the old key, after an empty new key, is still returned.
func TestImpersonationOldKeyLockTimeout4481(t *testing.T) {
	st := &lockOnKeyStore{mutableStore{tokens: map[string]string{}}, impKeyOld}
	if got, err := ResolveImpersonationToken(st, "https://x.example"); got != "" || !errors.Is(err, config.ErrLockTimeout) {
		t.Errorf("(%q, %v), want the lock timeout", got, err)
	}
}

type lockOnKeyStore struct {
	mutableStore
	key string
}

func (s *lockOnKeyStore) Get(k string) (string, error) {
	if k == s.key {
		return lockBusyStore{}.Get(k)
	}
	return s.mutableStore.Get(k)
}
