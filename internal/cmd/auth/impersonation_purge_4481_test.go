package auth

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/zalando/go-keyring"

	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

const (
	impKeyNew = "https://x4481.example#impersonation"
	impKeyOld = "x4481.example#impersonation"
)

// impEnv is a Factory on https://x4481.example over a mock keychain holding
// seed, and a purge that records each key and fails on failKey.
func impEnv(t *testing.T, seed map[string]string, failKey string) (*cmdutil.Factory, func(string) (bool, error), *[]string) {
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
	purge := func(key string) (bool, error) {
		purged = append(purged, key)
		if key == failKey {
			return false, errors.New("keychain: access denied")
		}
		return true, nil
	}
	streams, _, _ := output.Test()
	streams.Out, streams.ErrOut = output.Tracked(&strings.Builder{}), &strings.Builder{}
	f := cmdutil.NewFactory()
	f.IOStreams = streams
	f.ServerFlag = "https://x4481.example"
	f.TokenStoreFn = func() store.Store { return store.Keyring{} }
	return f, purge, &purged
}

// impStop runs impersonate --stop with the given purge.
func impStop(f *cmdutil.Factory, purge func(string) (bool, error)) error {
	cmd := newCmdImpersonate(f)
	cmd.SetContext(context.Background())
	return runStopImpersonation(cmd, f, purge)
}

// cli#4481: stop finds a session under either key, purges both, and a failure on the
// new key does not skip the old one. The stored token here is not live, so stop
// makes no server call.
func TestImpersonateStopPurgesBothKeys4481(t *testing.T) {
	for name, seed := range map[string]map[string]string{
		"new key only": {impKeyNew: "not-live"},
		"old key only": {impKeyOld: "not-live"},
	} {
		f, purge, purged := impEnv(t, seed, "")
		if err := impStop(f, purge); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(*purged, []string{impKeyNew, impKeyOld}) {
			t.Errorf("%s: stop purged %q, want both keys in order", name, *purged)
		}
	}
	f, purge, purged := impEnv(t, map[string]string{impKeyNew: "not-live", impKeyOld: "not-live"}, impKeyNew)
	err := impStop(f, purge)
	if err == nil || !slices.Equal(*purged, []string{impKeyNew, impKeyOld}) {
		t.Errorf("a failed purge of the new key: err %v, purged %q; want the error and both keys tried", err, *purged)
	}
}

// Logout purges both impersonation keys, and a failure on the new one does not skip
// the old one.
func TestLogoutPurgesBothImpersonationKeys4481(t *testing.T) {
	f, purge, purged := impEnv(t, nil, impKeyNew)
	err := runLogout(f, purge)
	if err == nil {
		t.Error("logout hid the failed purge")
	}
	if len(*purged) < 2 || !slices.Equal((*purged)[:2], []string{impKeyNew, impKeyOld}) {
		t.Errorf("logout purged %q, want both impersonation keys first", *purged)
	}
}

// stopCmd is the impersonate command with a context, for calling runStopImpersonation.
func stopCmd(f *cmdutil.Factory) *cobra.Command {
	cmd := newCmdImpersonate(f)
	cmd.SetContext(context.Background())
	return cmd
}
