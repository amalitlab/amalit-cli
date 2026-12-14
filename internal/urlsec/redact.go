package urlsec

import (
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
