package urlsec

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"syscall"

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
	if unreadable(u) {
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
	return err == nil && !unreadable(u) && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

// withheld stands for a cause RedactErr will not print.
const withheld = "the request failed (the cause is withheld: it can quote a URL)"

// redactedErr prints redacted text and keeps err reachable through Unwrap, so
// errors.Is and errors.As (a timeout, a cancellation, a typed refusal) still
// classify it while Error never quotes the URL.
type redactedErr struct {
	msg string
	err error
}

func (e *redactedErr) Error() string { return e.msg }
func (e *redactedErr) Unwrap() error { return e.err }

// RedactErr is err for a message: a *url.Error, which net/http wraps around a
// transport failure as `Get "<url>": cause`, prints the whole URL and may quote
// one inside the cause (a malformed redirect Location, a bad port). The result
// names the URL through Redact and prints the cause only when it is a kind that
// cannot quote one (a timeout, a cancellation, a dial or DNS failure, or an
// error the caller trusts because it built it); anything else prints as
// withheld text. A URL Redact calls unreadable gets the withheld text only,
// since its parse error can quote the password. errors.Is and errors.As still
// see the original error. An error that is not a *url.Error is returned as is.
func RedactErr(err error, raw string, trusted ...error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	named := Redact(raw)
	cause := withheld
	if named != Unreadable {
		cause = safeCause(ue.Err, trusted, requestHost(raw))
	}
	return &redactedErr{msg: named + ": " + cause, err: err}
}

func safeCause(cause error, trusted []error, host string) string {
	for _, t := range trusted {
		if errors.Is(cause, t) {
			return cause.Error()
		}
	}
	// A lookup failure arrives wrapped in a *net.OpError, and a timed-out one unwraps to a context error, so it is
	// checked before both:
	// the OpError branch below would otherwise hide that the name did not resolve.
	var de *net.DNSError
	if errors.As(cause, &de) {
		return dnsText(de, host)
	}
	// Go's dial, response-header and Client.Timeout errors match
	// context.DeadlineExceeded too, so they are named before it (cli#3883).
	if text := timeoutText(cause); text != "" {
		return text
	}
	// errors.Is matches through any wrapper, and a wrapper's text can quote a
	// URL, so these print fixed text, never cause.Error() (cli#3867).
	if errors.Is(cause, context.DeadlineExceeded) {
		return context.DeadlineExceeded.Error()
	}
	if errors.Is(cause, context.Canceled) {
		return context.Canceled.Error()
	}
	var oe *net.OpError
	if errors.As(cause, &oe) {
		return opText(oe, "network error")
	}
	return withheld
}

// opText prints a dial failure from its parts, never from OpError.Error() or
// its wrapped error's text, which could carry anything: the operation, the
// network, and the system errno when there is one, else reason. Op and Net are
// plain strings the error supplies, so only the values Go sets are printed: an
// unknown operation reads "network" and an unknown network is left out.
func opText(oe *net.OpError, reason string) string {
	label := "network"
	switch oe.Op {
	case "accept", "close", "dial", "listen", "local error", "proxyconnect", "read", "readfrom",
		"remote error", "set", "socks bind", "socks connect", "write", "writeto":
		label = oe.Op
	}
	switch oe.Net {
	case "tcp", "tcp4", "tcp6", "udp", "udp4", "udp6", "ip", "ip4", "ip6", "unix", "unixgram", "unixpacket":
		label += " " + oe.Net
	}
	var errno syscall.Errno
	if errors.As(oe.Err, &errno) {
		reason = errno.Error()
	}
	return label + ": " + reason
}

// net/http's timeout texts. Its error types are unexported, so the text is what
// names them; the message prints these constants, never the error's own text.
const (
	headerTimeout      = "net/http: timeout awaiting response headers"
	http2HeaderTimeout = "http2: timeout awaiting response headers"
	clientTimeout      = " (Client.Timeout exceeded while awaiting headers)"
)

// timeoutText names a timeout that has a text of its own, or returns "".
// Client.Timeout's message starts with whatever error it interrupted, which
// could quote a URL, so only its suffix is kept.
func timeoutText(cause error) string {
	var oe *net.OpError
	if errors.As(cause, &oe) {
		if !oe.Timeout() {
			return ""
		}
		return opText(oe, "i/o timeout")
	}
	var ne net.Error
	if !errors.As(cause, &ne) || !ne.Timeout() {
		return ""
	}
	switch text := ne.Error(); {
	case text == headerTimeout:
		return headerTimeout
	case text == http2HeaderTimeout:
		return http2HeaderTimeout
	case strings.HasSuffix(text, clientTimeout):
		return "request timed out" + clientTimeout
	}
	return ""
}

// requestHost is the lowercased host name of raw, without a port, or "".
func requestHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// dnsText prints a lookup failure from fixed phrases. The looked-up name comes
// from the resolver, not from the URL shown: a proxy setting or a redirect can
// name another host, and a malformed proxy URL can put part of its userinfo
// there (cli#3851, QA F1). The name is printed only when it is the request's own
// host, which the message names anyway; nothing from the error's text is used.
func dnsText(de *net.DNSError, host string) string {
	reason := "lookup failed"
	switch {
	case de.IsNotFound:
		reason = "no such host"
	case de.IsTimeout:
		reason = "timed out"
	case de.IsTemporary:
		reason = "temporary failure"
	}
	if host != "" && strings.EqualFold(strings.TrimSuffix(de.Name, "."), strings.TrimSuffix(host, ".")) {
		return "lookup " + host + ": " + reason
	}
	return "lookup of another host (a proxy or redirect) failed: " + reason
}

// unreadable is the one check Redact and IsPlain share (cli#3823): no host, or
// an "@" in the path, query or fragment. A password holding an unencoded "/",
// "?" or "#" ends the authority early and lands the rest, "@host" included,
// there, where it would print or be repeated. A harmless "@" in a query then
// prints the fixed text too, which is the safe side of the trade.
func unreadable(u *url.URL) bool {
	return u == nil || u.Host == "" ||
		strings.Contains(u.Path, "@") || strings.Contains(u.RawPath, "@") ||
		strings.Contains(u.RawQuery, "@") || strings.Contains(u.Fragment, "@")
}
