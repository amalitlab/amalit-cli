package auth

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

const (
	impNew4481 = "https://x4481.example#impersonation"
	impOld4481 = "x4481.example#impersonation"
)

// impEnv4481 is a Factory on https://x4481.example over a mock keychain holding
// seed, with purgeKey recording each key and failing on failKey.
func impEnv4481(t *testing.T, seed map[string]string, failKey string) (*cmdutil.Factory, *[]string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_TOKEN", "")
	keyring.MockInit()
	for k, v := range seed {
		if err := (store.Keyring{}).Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	var purged []string
	prev := purgeKey
	purgeKey = func(key string) (bool, error) {
		purged = append(purged, key)
		if key == failKey {
			return false, errors.New("keychain: access denied")
		}
		return true, nil
	}
	t.Cleanup(func() { purgeKey = prev })
	streams, _, _ := output.Test()
	streams.Out, streams.ErrOut = output.Tracked(&strings.Builder{}), &strings.Builder{}
	f := cmdutil.NewFactory()
	f.IOStreams = streams
	f.ServerFlag = "https://x4481.example"
	f.TokenStoreFn = func() store.Store { return store.Keyring{} }
	return f, &purged
}

func impStop4481(f *cmdutil.Factory) error {
	cmd := newCmdImpersonate(f)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"--stop"})
	return cmd.Execute()
}

// cli#4481: stop finds a session under either key, purges both, and a failure on the
// new key does not skip the old one. The stored token here is not live, so stop
// makes no server call.
func TestImpersonateStopPurgesBothKeys4481(t *testing.T) {
	for name, seed := range map[string]map[string]string{
		"new key only": {impNew4481: "not-live"},
		"old key only": {impOld4481: "not-live"},
	} {
		f, purged := impEnv4481(t, seed, "")
		if err := impStop4481(f); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(*purged, []string{impNew4481, impOld4481}) {
			t.Errorf("%s: stop purged %q, want both keys in order", name, *purged)
		}
	}
	f, purged := impEnv4481(t, map[string]string{impNew4481: "not-live", impOld4481: "not-live"}, impNew4481)
	err := impStop4481(f)
	if err == nil || !slices.Equal(*purged, []string{impNew4481, impOld4481}) {
		t.Errorf("a failed purge of the new key: err %v, purged %q; want the error and both keys tried", err, *purged)
	}
}

// Logout purges both impersonation keys, and a failure on the new one does not skip
// the old one.
func TestLogoutPurgesBothImpersonationKeys4481(t *testing.T) {
	f, purged := impEnv4481(t, nil, impNew4481)
	cmd := newCmdLogout(f)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(nil)
	err := cmd.Execute()
	if err == nil {
		t.Error("logout hid the failed purge")
	}
	if len(*purged) < 2 || !slices.Equal((*purged)[:2], []string{impNew4481, impOld4481}) {
		t.Errorf("logout purged %q, want both impersonation keys first", *purged)
	}
}
