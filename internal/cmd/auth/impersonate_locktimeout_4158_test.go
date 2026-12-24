package auth

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

type lockTimeoutStore struct{}

func (lockTimeoutStore) Name() string { return "lock-timeout" }
func (lockTimeoutStore) Get(string) (string, error) {
	return "", exitcode.Newf(exitcode.Conflict, "%w: held", config.ErrLockTimeout)
}
func (lockTimeoutStore) Set(string, string) error { return nil }
func (lockTimeoutStore) Delete(string) error      { return nil }

// #4158: starting an impersonation hands on a lock timeout from the "already
// impersonating?" read instead of reading it as "no", which would stack a
// session on one that may exist.
func TestStartImpersonationReturnsALockTimeout4158(t *testing.T) {
	t.Setenv(store.EnvToken, "")
	f := cmdutil.NewFactory()
	f.ServerFlag = "https://s.example"
	f.TokenStoreFn = func() store.Store { return lockTimeoutStore{} }
	err := runStartImpersonation(&cobra.Command{}, f, "alice@acme.com", "hrn:org:acme.com", "", true)
	if !errors.Is(err, config.ErrLockTimeout) {
		t.Fatalf("err = %v; want the lock timeout", err)
	}
}
