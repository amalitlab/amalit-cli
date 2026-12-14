package urlsec

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"
)

func TestRedact(t *testing.T) {
	const qf = " (with a query or fragment)"
	cases := []struct{ name, in, want string }{
		{"plain", "https://hadron.example/api", "https://hadron.example/api"},
		{"userinfo dropped", "https://bob:hunter2@hadron.example", "https://hadron.example"},
		{"userinfo only user", "https://token@hadron.example", "https://hadron.example"},
		{"query named", "https://hadron.example/x?key=s3cret", "https://hadron.example/x" + qf},
		{"fragment named", "https://hadron.example/x#s3cret", "https://hadron.example/x" + qf},
		{"force query", "https://hadron.example/x?", "https://hadron.example/x" + qf},
		{"allowed http", "http://localhost:8080/x", "http://localhost:8080/x"},
		{"case folded", "HTTPS://Hadron.Example", "https://hadron.example"},
		{"scheme-less userinfo", "bob:hunter2@hadron.example", Unreadable},
		{"empty", "", Unreadable},
		{"no host", "/just/a/path?key=s3cret", Unreadable},
		{"bad port", "https://hadron.example:12x/?key=s3cret", Unreadable},
		{"bad escape", "https://hadron.example/%zz?key=s3cret", Unreadable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Redact(c.in)
			if got != c.want {
				t.Fatalf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
			for _, secret := range []string{"hunter2", "s3cret", "key="} {
				if strings.Contains(got, secret) {
					t.Fatalf("Redact(%q) = %q leaks %q", c.in, got, secret)
				}
			}
		})
	}
}

func TestRedactSafeCell(t *testing.T) {
	got := Redact("https://evil\u202ehost.example/x")
	if strings.ContainsRune(got, '\u202e') {
		t.Fatalf("bidi control survived: %q", got)
	}
}

func TestRedactURLNil(t *testing.T) {
	if got := RedactURL(nil); got != Unreadable {
		t.Fatalf("got %q", got)
	}
	u, _ := url.Parse("https://h.example/p?q=1")
	if got := RedactURL(u); strings.Contains(got, "q=1") {
		t.Fatalf("leaks query: %q", got)
	}
}

func TestIsPlain(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://h.example":       true,
		"http://localhost:8080/x": true,
		"https://u:p@h.example":   false,
		"https://u@h.example":     false,
		"https://h.example/?k=1":  false,
		"https://h.example/?":     false,
		"https://h.example/#frag": false,
		"bob:hunter2@h.example":   false,
		"":                        false,
	} {
		if got := IsPlain(raw); got != want {
			t.Errorf("IsPlain(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestRedactErrNamesNoURL(t *testing.T) {
	_, err := http.Get("http://u:S3CRET@127.0.0.1:1/?k=S3CRET")
	if err == nil {
		t.Skip("connection unexpectedly succeeded")
	}
	got := RedactErr(err, "http://u:S3CRET@127.0.0.1:1/?k=S3CRET").Error()
	if strings.Contains(got, "S3CRET") {
		t.Fatalf("leaks: %s", got)
	}
	if plain := errors.New("x"); RedactErr(plain, "h") != plain {
		t.Fatal("a non-URL error must pass through")
	}
}

func TestRedactUnencodedSlashPasswordPrintsFixedText(t *testing.T) {
	// "user:123/ss@host" parses with host "user:123" and the rest in the path.
	if got := Redact("https://user:123/S3CRET@host.example"); got != Unreadable || strings.Contains(got, "S3CRET") {
		t.Fatalf("got %q", got)
	}
}

func TestRedactErrKeepsClassificationAndWithholdsOtherCauses(t *testing.T) {
	inner := errors.New(`failed to parse Location header "http://u:S3CRET@h:bad/": invalid port`)
	err := &url.Error{Op: "Get", URL: "http://u:S3CRET@h.example/?k=S3CRET", Err: inner}
	got := RedactErr(err, "http://u:S3CRET@h.example/?k=S3CRET")
	if strings.Contains(got.Error(), "S3CRET") {
		t.Fatalf("leaks: %v", got)
	}
	var ue *url.Error
	if !errors.As(got, &ue) || !errors.Is(got, inner) {
		t.Fatal("the original error must stay reachable for classification")
	}
	// An unreadable URL gets the fixed text even for a safe-looking cause.
	if got := RedactErr(err, "https://user:123/S3CRET@h"); strings.Contains(got.Error(), "S3CRET") || !strings.Contains(got.Error(), withheld) {
		t.Fatalf("unreadable URL: %v", got)
	}
	// A cause the caller built is printed.
	own := errors.New("refused: our own words")
	if got := RedactErr(&url.Error{Op: "Get", URL: "http://h.example", Err: own}, "http://h.example", own); !strings.Contains(got.Error(), "our own words") {
		t.Fatalf("a trusted cause was dropped: %v", got)
	}
	// A dial failure prints its operation, network and errno.
	op := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	if got := RedactErr(&url.Error{Op: "Get", URL: "http://h.example", Err: op}, "http://h.example"); !strings.Contains(got.Error(), "connection refused") {
		t.Fatalf("a dial failure was dropped: %v", got)
	}
}

func TestIsPlainRejectsAPathHoldingAnAt(t *testing.T) {
	for _, raw := range []string{"https://user:123/S3CRET@host.example", "https://user:123/p%40ss@host.example"} {
		if IsPlain(raw) {
			t.Errorf("IsPlain(%q) = true", raw)
		}
	}
}

func TestRedactNamesNoDelimiterTrailer(t *testing.T) {
	for _, raw := range []string{
		"https://user:123?x@host.example/S3CRET", "https://user:123#S3CRET@host.example",
		"https://user:123/S3CRET@host.example", "https://user:123/p%40S3CRET@host.example",
	} {
		if got := Redact(raw); strings.Contains(got, "S3CRET") {
			t.Errorf("Redact(%q) = %q", raw, got)
		}
	}
}

func TestRedactErrDialCauseIsPrintedFromItsParts(t *testing.T) {
	op := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("proxy said http://u:S3CRET@h/")}
	got := RedactErr(&url.Error{Op: "Get", URL: "http://h.example", Err: op}, "http://h.example")
	if strings.Contains(got.Error(), "S3CRET") {
		t.Fatalf("leaks: %v", got)
	}
}

// IsPlain must be false for everything Redact calls unreadable, and an "@" in
// the path, query or fragment is unreadable (Peter's ruling 7697080410).
func TestIsPlainAgreesWithRedactOnUnreadable(t *testing.T) {
	for _, raw := range []string{
		"https://user:123/S3CRET@host.example", "https://user:123/S3CRET?tail@host.example",
		"https://user:123/S3CRET#tail@host.example", "https://host.example/?x=a@b",
		"https://host.example/#a@b", "https://user:123/p%40ss@host.example",
	} {
		if got := Redact(raw); got != Unreadable || strings.Contains(got, "S3CRET") {
			t.Errorf("Redact(%q) = %q, want the fixed text", raw, got)
		}
		if IsPlain(raw) {
			t.Errorf("IsPlain(%q) = true although Redact calls it unreadable", raw)
		}
	}
}

// SEC F2: the `named != Unreadable` guard. A cause that is otherwise printed
// (a deadline) must still be withheld when the URL itself is unreadable.
func TestRedactErrUnreadableURLWithholdsEvenASafeCause(t *testing.T) {
	err := &url.Error{Op: "Get", URL: "https://user:123/S3CRET@h", Err: context.DeadlineExceeded}
	got := RedactErr(err, "https://user:123/S3CRET@h")
	if strings.Contains(got.Error(), "S3CRET") || strings.Contains(got.Error(), "deadline") {
		t.Fatalf("a safe cause was printed for an unreadable URL: %v", got)
	}
}

// A real lookup failure reaches RedactErr as a *net.DNSError wrapped in a
// *net.OpError; the DNS branch must see it first, so the message says the name
// did not resolve (cli#3851 item 6). Synthetic URL only.
func TestRedactErrSaysAHostNameDidNotResolve(t *testing.T) {
	const raw = "http://u:S3CRET@nohost.invalid/key?X-Amz-Signature=S3CRET"
	dns := &net.DNSError{Err: "no such host", Name: "nohost.invalid", IsNotFound: true}
	op := &net.OpError{Op: "dial", Net: "tcp", Err: dns}
	got := RedactErr(&url.Error{Op: "Get", URL: raw, Err: op}, raw).Error()
	if !strings.Contains(got, "no such host") {
		t.Errorf("the lookup failure was not named: %q", got)
	}
	if strings.Contains(got, "S3CRET") || strings.Contains(got, "X-Amz-Signature") {
		t.Errorf("leaks: %q", got)
	}
	// The name is the request's own host, printed from our text, not the error's.
	if !strings.Contains(got, "lookup nohost.invalid: no such host") {
		t.Errorf("want the fixed lookup text: %q", got)
	}
	// The bare error (no OpError around it) prints the same diagnosis.
	if got := RedactErr(&url.Error{Op: "Get", URL: raw, Err: dns}, raw).Error(); !strings.Contains(got, "no such host") {
		t.Errorf("a bare DNS error was not named: %q", got)
	}
}

// The branches that print a cause fail closed: each is pinned so a change that
// widens one shows up (cli#3851 item 5).
func TestRedactErrFailClosedBranches(t *testing.T) {
	const raw = "http://u:S3CRET@h.example/?k=S3CRET"
	wrap := func(cause error, trusted ...error) string {
		return RedactErr(&url.Error{Op: "Get", URL: raw, Err: cause}, raw, trusted...).Error()
	}
	for name, cause := range map[string]error{"deadline": context.DeadlineExceeded, "canceled": context.Canceled} {
		if got := wrap(cause); !strings.Contains(got, cause.Error()) || strings.Contains(got, "S3CRET") {
			t.Errorf("%s: %q", name, got)
		}
	}
	// A trusted error matches by errors.Is, so a wrapped one prints; an
	// untrusted look-alike with the same text does not.
	trusted := errors.New("redirect refused")
	if got := wrap(fmt.Errorf("hop 3: %w", trusted), trusted); !strings.Contains(got, "redirect refused") {
		t.Errorf("a wrapped trusted cause was dropped: %q", got)
	}
	if got := wrap(errors.New("redirect refused http://u:S3CRET@h/"), trusted); strings.Contains(got, "S3CRET") || !strings.Contains(got, withheld) {
		t.Errorf("an untrusted look-alike printed: %q", got)
	}
	// An OpError with a non-errno cause prints from its parts only.
	op := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("http://u:S3CRET@h/")}
	if got := wrap(op); strings.Contains(got, "S3CRET") || !strings.Contains(got, "dial tcp: network error") {
		t.Errorf("op error: %q", got)
	}
}

// A context error that a wrapper decorates matches by errors.Is, but the
// wrapper's text can quote a URL; the message prints fixed text, not
// cause.Error() (cli#3867). errors.Is still sees the original.
func TestRedactErrContextCauseWrappedPrintsFixedText(t *testing.T) {
	const raw = "http://h.example/p"
	for name, tc := range map[string]struct {
		base error
		want string
	}{
		"deadline": {context.DeadlineExceeded, "context deadline exceeded"},
		"canceled": {context.Canceled, "context canceled"},
	} {
		wrapped := fmt.Errorf("fetch http://u:S3CRET@h.example/?k=S3CRET: %w", tc.base)
		err := RedactErr(&url.Error{Op: "Get", URL: raw, Err: wrapped}, raw)
		got := err.Error()
		if strings.Contains(got, "S3CRET") || strings.Contains(got, "fetch") {
			t.Errorf("%s: wrapper text printed: %q", name, got)
		}
		if !strings.HasSuffix(got, ": "+tc.want) {
			t.Errorf("%s: want fixed text %q at the end, got %q", name, tc.want, got)
		}
		if !errors.Is(err, tc.base) {
			t.Errorf("%s: classification lost", name)
		}
	}
	// The trusted branch still prints the caller's own error text.
	trusted := errors.New("redirect refused")
	err := RedactErr(&url.Error{Op: "Get", URL: raw, Err: fmt.Errorf("hop 3: %w", trusted)}, raw, trusted)
	if !strings.Contains(err.Error(), "hop 3: redirect refused") {
		t.Errorf("trusted branch changed: %q", err.Error())
	}
}

// A lookup error whose name or text did not come from the request URL (a
// malformed proxy URL, a redirect) prints no part of either (cli#3851, QA F1
// and SEC F1/F2).
func TestRedactErrDNSBranchPrintsOnlyFixedText(t *testing.T) {
	const raw = "http://h.example/key?k=S3CRET"
	for name, de := range map[string]*net.DNSError{
		"proxy userinfo as the name": {Err: "no such host", Name: "S3CRETpiece", IsNotFound: true},
		"text quoting a URL":         {Err: "see http://u:S3CRET@h/", Name: "h.example", IsNotFound: true},
		"name and text quoting":      {Err: "x S3CRET", Name: "u:S3CRET@h.example"},
	} {
		op := &net.OpError{Op: "dial", Net: "tcp", Err: de}
		got := RedactErr(&url.Error{Op: "Get", URL: raw, Err: op}, raw).Error()
		if strings.Contains(got, "S3CRET") {
			t.Errorf("%s: leaks: %q", name, got)
		}
	}
	// A lookup for another host still says the lookup failed.
	de := &net.DNSError{Err: "no such host", Name: "proxy.example", IsNotFound: true}
	got := RedactErr(&url.Error{Op: "Get", URL: raw, Err: de}, raw).Error()
	if !strings.Contains(got, "no such host") || strings.Contains(got, "proxy.example") {
		t.Errorf("another host: %q", got)
	}
}

// A timed-out lookup unwraps to context.DeadlineExceeded; it must still go
// through dnsText, not print the resolver's name (cli#3851, local delta F1).
func TestRedactErrTimedOutLookupPrintsOnlyFixedText(t *testing.T) {
	const raw = "http://h.example/key?k=S3CRET"
	de := &net.DNSError{Err: "i/o timeout", Name: "S3CRETproxy", IsTimeout: true, UnwrapErr: context.DeadlineExceeded}
	for name, cause := range map[string]error{"bare": de, "in an OpError": &net.OpError{Op: "dial", Net: "tcp", Err: de}} {
		got := RedactErr(&url.Error{Op: "Get", URL: raw, Err: cause}, raw).Error()
		if strings.Contains(got, "S3CRET") || !strings.Contains(got, "timed out") {
			t.Errorf("%s: %q", name, got)
		}
	}
	// A trailing dot on the request host still matches the resolver's name.
	trailing := &net.DNSError{Err: "no such host", Name: "h.example.", IsNotFound: true}
	if got := RedactErr(&url.Error{Op: "Get", URL: "http://h.example./k", Err: trailing}, "http://h.example./k").Error(); !strings.Contains(got, "lookup h.example.: no such host") {
		t.Errorf("trailing dot: %q", got)
	}
}

// The host comparison tolerates a trailing dot on either side and nothing else.
func TestRedactErrDNSHostComparison(t *testing.T) {
	for _, c := range []struct {
		urlHost, name string
		want          bool
	}{
		{"h.example.", "h.example", true}, {"h.example", "h.example.", true}, {"H.Example", "h.example", true},
		{"h.example", "other.example", false}, {"h.example", "", false},
		// A name that merely starts with, or is started by, the request host is another host (cli#3867).
		{"h.example", "h.example.evil", false}, {"h.example.evil", "h.example", false},
	} {
		raw := "http://" + c.urlHost + "/k"
		de := &net.DNSError{Err: "no such host", Name: c.name, IsNotFound: true}
		got := RedactErr(&url.Error{Op: "Get", URL: raw, Err: de}, raw).Error()
		if named := strings.Contains(got, "lookup "+strings.ToLower(c.urlHost)+":"); named != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
