package urlsec

import (
	"net/url"
	"strings"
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
