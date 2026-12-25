package cmdutil

import (
	"errors"
	"strings"
	"testing"
)

// cli#4462 (b): an empty key list gives no hint and does not panic on keys[0].
func TestSchemelessSignInHintEmptyKeys4462(t *testing.T) {
	get := func(string) (string, error) { return "tok", nil }
	if got := schemelessSignInHintFor("http://x", nil, "x", get); got != "" {
		t.Errorf("hint for no keys = %q, want none", got)
	}
	if got := schemelessSignInHintFor("http://x", []string{}, "x", get); got != "" {
		t.Errorf("hint for an empty key list = %q, want none", got)
	}
}

// The ordinary path is unchanged: http with a stored old-key sign-in hints; https,
// a scheme-less input, an empty token or a store error do not.
func TestSchemelessSignInHintOrdinaryPath4462(t *testing.T) {
	held := func(string) (string, error) { return "tok", nil }
	if got := schemelessSignInHintFor("http://x", []string{"http://x"}, "x", held); !strings.Contains(got, "a sign-in for x saved by an earlier amalit has no scheme") {
		t.Errorf("http hint = %q", got)
	}
	for name, got := range map[string]string{
		"https":       schemelessSignInHintFor("https://x", []string{"https://x", "x"}, "x", held),
		"scheme-less": schemelessSignInHintFor("x", []string{"x"}, "x", held),
		"empty token": schemelessSignInHintFor("http://x", []string{"http://x"}, "x", func(string) (string, error) { return "", nil }),
		"store error": schemelessSignInHintFor("http://x", []string{"http://x"}, "x", func(string) (string, error) { return "", errors.New("denied") }),
	} {
		if got != "" {
			t.Errorf("%s: hint = %q, want none", name, got)
		}
	}
}
