package auth

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
)

// TokenSource says where the active token came from.
type TokenSource string

const (
	SourceEnv           TokenSource = "AMALIT_TOKEN"
	SourceStore         TokenSource = "store"
	SourceImpersonation TokenSource = "impersonation"
	SourceNone          TokenSource = ""
)

// Host extracts the scheme-less host from a server URL, as written. It is the
// host-identity key (host_run_platform) and the OLD token-store key.
//
// Deprecated for the token store: key credentials by TokenKey (cli#4451). The
// old key's provenance is unknowable (a scheme-less entry could have come from
// an http or an https login), so it is read for https servers only.
func Host(serverURL string) string {
	u, err := url.Parse(serverURL)
	if err != nil || u.Host == "" {
		return serverURL
	}
	return u.Host
}

// ResolveToken returns the active token for a server, preferring the
// AMALIT_TOKEN environment variable over the token store. A genuine "no
// credential" (ErrNotFound or an empty token) yields SourceNone with a nil
// error; any OTHER store error — a corrupt/truncated auth.json, a permission
// or keychain-access failure — is propagated so it fails loud instead of
// masquerading as a logged-out state (#125).
func ResolveToken(st store.Store, serverURL string) (string, TokenSource, error) {
	if env := os.Getenv(store.EnvToken); env != "" {
		return env, SourceEnv, nil
	}
	token, err := StoredToken(st, serverURL)
	if err != nil || token == "" {
		return "", SourceNone, err
	}
	return token, SourceStore, nil
}

// StoredToken reads a server's credential from the store alone (no
// AMALIT_TOKEN), trying each of TokenKeys in order. "" with a nil error means
// no credential.
func StoredToken(st store.Store, serverURL string) (string, error) {
	for _, key := range TokenKeys(serverURL) {
		token, err := st.Get(key)
		switch {
		case errors.Is(err, store.ErrNotFound), err == nil && token == "":
			continue
		case err != nil:
			return "", fmt.Errorf("reading the stored credential for %s: %w", key, err)
		default:
			return token, nil
		}
	}
	return "", nil
}

// TokenKey is the token-store key for a server: "<scheme>://<host>[:<port>]",
// the scheme and host in lower case, the port only when it is not the scheme's
// default (443 for https, 80 for http), the path ignored. The scheme is part of
// the key so a credential stored by a login to https://x is never sent to
// http://x (cli#4451). Input with no scheme or host is its own key, as Host
// treated it.
func TokenKey(serverURL string) string {
	u, err := url.Parse(serverURL)
	if err != nil || u.Host == "" || u.Scheme == "" {
		return serverURL
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// TokenKeys lists the store keys a server's credential may sit under, in the
// order to read them: the TokenKey, then, for an https server only, the old
// host-only key (Host as written) so an earlier sign-in keeps working. An
// http server, or any other scheme, never reads the old key. A read never
// rewrites or deletes it: an older CLI on the same machine may still use it.
func TokenKeys(serverURL string) []string {
	keys := []string{TokenKey(serverURL)}
	if u, err := url.Parse(serverURL); err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != "" {
		keys = append(keys, Host(serverURL))
	}
	return keys
}
