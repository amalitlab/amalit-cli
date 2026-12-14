package urlsec

import (
	"context"
	"errors"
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
	// A dial failure prints its address and reason.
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
