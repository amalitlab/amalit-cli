package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// ImpersonationKey derives the store key an active impersonation token is
// filed under, from the key a normal credential uses (TokenKey, so the scheme
// is part of it: cli#4481). Store backends (keyring / file) treat the key as
// opaque, so a suffixed key keeps the impersonation token beside — not
// overwriting — the admin's own credential.
func ImpersonationKey(serverURL string) string {
	return TokenKey(serverURL) + "#impersonation"
}

// ImpersonationKeys lists the keys a server's impersonation token may sit
// under, in the order to read them, as TokenKeys does for the credential: the
// ImpersonationKey, then, for an https server only, the old scheme-less key
// an earlier CLI wrote. The rule: a token stored for https is never read for
// http, and the old key is read for https only, so an earlier https session keeps
// working while nothing reaches http (cli#4481).
func ImpersonationKeys(serverURL string) []string {
	keys := TokenKeys(serverURL)
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k + "#impersonation"
	}
	return out
}

// impJWTClaims is the subset of an impersonation JWT the CLI reads locally
// (unverified — the server re-validates the session on every request; this is
// only used to skip an already-expired stored token).
type impJWTClaims struct {
	Exp int64 `json:"exp"`
	Imp *struct {
		Sid string `json:"sid"`
		Act string `json:"act"`
		Org string `json:"org"`
	} `json:"imp"`
}

// ImpersonationTokenLive reports whether a stored token is a well-formed
// impersonation JWT whose `exp` is still in the future. A non-impersonation
// token, a malformed one, or an expired one all return false so the caller
// deletes it and falls through to the real credential.
func ImpersonationTokenLive(token string) bool {
	claims, ok := decodeImpClaims(token)
	if !ok || claims.Imp == nil || claims.Imp.Sid == "" {
		return false
	}
	return claims.Exp > 0 && time.Now().Unix() < claims.Exp
}

func decodeImpClaims(token string) (impJWTClaims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return impJWTClaims{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return impJWTClaims{}, false
	}
	var claims impJWTClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return impJWTClaims{}, false
	}
	return claims, true
}

// ResolveImpersonationToken returns the first LIVE stored impersonation token
// for the server, reading ImpersonationKeys in order, or "" if none is
// filed. A stored-but-expired token is purged from the key it was read from on a
// BEST-EFFORT basis as a side effect (across backends; purge errors are
// ignored) so `Token()` can fall through to the real credential without the
// caller re-checking. Treat the cleanup as opportunistic, not guaranteed —
// correctness rests on the liveness check, not on the delete succeeding.
//
// The one error it returns is a config-lock timeout: the read could not be made,
// so whether an impersonation is in force is unknown, and carrying on with the
// admin's own credential would drop the read-only session. Every other failure
// reads as no token, as before.
func ResolveImpersonationToken(st store.Store, serverURL string) (string, error) {
	return resolveImpersonationToken(st, serverURL, store.Purge)
}

// resolveImpersonationToken is ResolveImpersonationToken with the purge of an
// expired token's key passed in, so a test can watch it.
func resolveImpersonationToken(st store.Store, serverURL string, purgeKey func(string) (bool, error)) (string, error) {
	for _, key := range ImpersonationKeys(serverURL) {
		token, err := st.Get(key)
		if errors.Is(err, config.ErrLockTimeout) {
			return "", err
		}
		if err != nil || token == "" {
			continue
		}
		if !ImpersonationTokenLive(token) {
			// Best-effort cleanup across all backends; ignore errors — the caller
			// just proceeds with the next key or the real credential.
			_, _ = purgeKey(key)
			continue
		}
		return token, nil
	}
	return "", nil
}
