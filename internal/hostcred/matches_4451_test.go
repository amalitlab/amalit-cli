package hostcred

import "testing"

// cli#4451: an entry matches by the scheme-aware token key; an https entry also
// matches through its old, scheme-less spelling, an http entry never does.
func TestEntryMatchesSchemeAware4451(t *testing.T) {
	cases := []struct {
		entryServer, server string
		want                bool
	}{
		{"https://x", "https://x", true},
		{"https://x:443", "https://X", true},
		{"HTTPS://x/", "https://x:443", true},
		{"https://x", "https://x:8443", false},
		{"http://x:80", "http://x", true},
		{"http://x", "https://x", false},
		{"https://x", "http://x", false},
		{"http://localhost", "https://localhost", false},
		{"https://localhost", "http://localhost", false},
	}
	for _, c := range cases {
		e := Entry{Server: c.entryServer, AppID: "a1"}
		if got := e.Matches(c.server, "a1"); got != c.want {
			t.Errorf("Entry{%s}.Matches(%s) = %v, want %v", c.entryServer, c.server, got, c.want)
		}
		if e.Matches(c.server, "other") {
			t.Errorf("Entry{%s}.Matches(%s, other app) = true", c.entryServer, c.server)
		}
	}
}
