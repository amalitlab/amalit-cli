package hostcred

import "testing"

// cli#4451: an entry matches by scheme AND host as written. An entry stored for
// https://x is never the entry for http://x (and the reverse). Spelling is left
// exactly as it was: normalizing case or the default port here would make a file
// that holds one server spelled two ways (a valid file until now) fail to load as
// a repeated server.
func TestEntryMatchesSchemeAware4451(t *testing.T) {
	cases := []struct {
		entryServer, server string
		want                bool
	}{
		{"https://x", "https://x", true},
		{"https://x", "HTTPS://x/", true},
		{"https://x:8443", "https://x:8443", true},
		{"https://x", "https://x:8443", false},
		{"http://x", "https://x", false},
		{"https://x", "http://x", false},
		{"http://localhost", "https://localhost", false},
		{"https://localhost", "http://localhost", false},
		// Unchanged: spelling is compared as written.
		// Ralion's ruling (cli#4460, #204943): scheme case-insensitive, host exactly as written; a spelling mismatch fails closed.
		{"https://x", "https://X", false},
		{"https://X", "https://x", false},
		{"https://x", "https://x:443", false},
		{"http://x", "http://x:80", false},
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
