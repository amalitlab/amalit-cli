package auth

import (
	"errors"
	"slices"
	"testing"
)

// cli#4462 (a): a purge that fails on the new key still purges the old key, and the
// failure is returned. A loop that returns on the first error leaves the old key
// signed in, and the https fallback read would use it.
func TestLogoutPurgeContinuesPastAFailedKey4462(t *testing.T) {
	failure := errors.New("keychain: access denied")
	var tried []string
	purge := func(key string) (bool, error) {
		tried = append(tried, key)
		if key == "https://x" {
			return false, failure
		}
		return true, nil
	}
	removed, err := purgeTokenKeys([]string{"https://x", "x"}, purge)
	if !slices.Equal(tried, []string{"https://x", "x"}) {
		t.Errorf("purged %q, want both keys in order: a failure on the new key stopped the old one's purge", tried)
	}
	if !errors.Is(err, failure) {
		t.Errorf("err = %v, want the new key's failure", err)
	}
	if !removed {
		t.Error("removed = false, but the old key was purged")
	}
}

// Both keys failing reports both failures; none held reads as nothing removed.
func TestLogoutPurgeJoinsFailuresAndReportsNothingRemoved4462(t *testing.T) {
	a, b := errors.New("new key"), errors.New("old key")
	_, err := purgeTokenKeys([]string{"https://x", "x"}, func(key string) (bool, error) {
		if key == "x" {
			return false, b
		}
		return false, a
	})
	if !errors.Is(err, a) || !errors.Is(err, b) {
		t.Errorf("err = %v, want both failures", err)
	}
	removed, err := purgeTokenKeys([]string{"https://x", "x"}, func(string) (bool, error) { return false, nil })
	if removed || err != nil {
		t.Errorf("(%v, %v), want nothing removed and no error", removed, err)
	}
}
