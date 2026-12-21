package cmdutil

import (
	"errors"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// timeoutImpStore holds a valid admin credential and answers the impersonation
// key as a config-lock timeout.
type timeoutImpStore struct{ impKey, host string }

func (timeoutImpStore) Name() string { return "timeout-imp" }
func (s timeoutImpStore) Get(h string) (string, error) {
	if h == s.impKey {
		return "", exitcode.Newf(exitcode.Conflict, "%w: held", config.ErrLockTimeout)
	}
	if h == s.host {
		return "admin-token", nil
	}
	return "", store.ErrNotFound
}
func (timeoutImpStore) Set(string, string) error { return nil }
func (timeoutImpStore) Delete(string) error      { return nil }

// #4158 (LOCAL N1, SECURITY F1): Token() hands on the lock timeout of the
// impersonation read. It must not run with the admin's own credential, which
// would drop a stored read-only session.
func TestTokenReturnsAnImpersonationLockTimeout4158(t *testing.T) {
	t.Setenv(store.EnvToken, "")
	const server = "https://s.example"
	f := NewFactory()
	f.ServerFlag = server
	f.TokenStoreFn = func() store.Store {
		return timeoutImpStore{impKey: auth.ImpersonationHostKey(server), host: auth.Host(server)}
	}
	tok, src, err := f.Token()
	if !errors.Is(err, config.ErrLockTimeout) || tok != "" || src != auth.SourceNone {
		t.Fatalf("Token() = %q, %v, %v; want the lock timeout and no credential", tok, src, err)
	}
}
