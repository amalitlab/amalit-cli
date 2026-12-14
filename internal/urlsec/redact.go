package urlsec

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/hadron-memory/hadron-cli/internal/output"
)

// Unreadable names a server URL that could not be parsed or has no host. A
// message never echoes such a value: a parse error can carry a bad port or an
// escape, and a scheme-less "user:password@host" parses with the user as the
// scheme (cli#3823).
const Unreadable = "(a server URL that cannot be read)"

// Redact is raw as an error message may show a server URL: scheme, host and
// path only. A query, fragment or user:password@ can carry a secret (cli#3808,
// cli#3823), so userinfo is dropped and a query or fragment is named, not
// printed. A value that does not parse, or has no host, prints as Unreadable.
func Redact(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return Unreadable
	}
	return RedactURL(u)
}

// RedactURL is Redact for an already-parsed URL (a redirect target, say).
func RedactURL(u *url.URL) string {
	if u == nil || u.Host == "" {
		return Unreadable
	}
	out := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.EscapedPath()
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		out += " (with a query or fragment)"
	}
	return output.SafeCell(out)
}

// IsPlain reports whether raw carries nothing Redact would drop: a host, and
// no userinfo, query or fragment. A command hint that repeats the URL may only
// do so when it is plain, since a redacted URL names another endpoint.
func IsPlain(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Host != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

// RedactErr is err with any *url.Error's quoted URL removed: net/http wraps a
// transport failure as `Get "<url>": cause`, which prints the whole URL. The
// cause is kept and the URL is named through Redact.
func RedactErr(err error, raw string) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", Redact(raw), ue.Err)
	}
	return err
}
