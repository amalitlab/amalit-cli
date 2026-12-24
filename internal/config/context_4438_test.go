package config

import (
	"os"
	"path/filepath"
	"testing"
)

// cli#4438: the scheme is part of "the same server" for the host rule (QAAT, option 2), and a value that cannot be read
// never matches anything, not even an identical unreadable value (decision (a) of the gate).

// A context saved for https does not hand its App, memory or org to an http spelling of the same host, nor the reverse;
// a scheme-less value still reads as https, and a scheme's case does not matter.
func TestHostRuleComparesTheScheme4438(t *testing.T) {
	for _, tc := range []struct {
		saved, given string
		same         bool
	}{
		{"https://api.example.com", "http://api.example.com", false},
		{"https://api.example.com", "HTTP://api.example.com:80", false},
		{"http://api.example.com", "https://api.example.com", false},
		{"http://api.example.com", "api.example.com", false},
		{"http://api.example.com", "http://API.example.com:80/x", true},
		{"https://api.example.com", "HTTPS://api.example.com", true},
		{"https://api.example.com", "api.example.com", true},
		// a port is a port: http on 443 is not https on 443, and https on 80 is not http.
		{"https://api.example.com", "http://api.example.com:443", false},
		{"http://api.example.com", "https://api.example.com:80", false},
	} {
		c := ctxFixture(t)
		if err := c.SetContextValues("team", map[string]string{"server": tc.saved, "memory": "hrn:mem:team:m"}); err != nil {
			t.Fatal(err)
		}
		if err := reload(t).SetActiveContext("team"); err != nil {
			t.Fatal(err)
		}
		c = reload(t)
		c.SetServerOverride(tc.given)
		got := c.Memory()
		if tc.same && got != "hrn:mem:team:m" {
			t.Errorf("saved %q, --server %q: memory = %q, want the context's (same server)", tc.saved, tc.given, got)
		}
		if !tc.same && got != "" {
			t.Errorf("saved %q, --server %q: the context's memory %q followed to another server", tc.saved, tc.given, got)
		}
	}
}

// The top-level settings follow the same rule: AMALIT_SERVER naming the http spelling drops them.
func TestTopLevelSettingsDoNotCrossTheScheme4438(t *testing.T) {
	ctxFixture(t)
	writeRawConfig(t, "server = \"https://top.example\"\nmemory = \"hrn:mem:top:m\"\n[contexts.plain]\norg = \"o\"\n")
	t.Setenv(EnvContext, "plain")
	t.Setenv("AMALIT_SERVER", "https://top.example")
	if got := reload(t).Memory(); got != "hrn:mem:top:m" {
		t.Fatalf("the same https server lost the top-level memory: %q", got)
	}
	t.Setenv("AMALIT_SERVER", "http://top.example")
	if got := reload(t).Memory(); got != "" {
		t.Errorf("AMALIT_SERVER on http still received the https top-level memory %q", got)
	}
}

// Two identical values that cannot be read are not the same server: the saved settings are dropped (fails closed).
func TestTwoIdenticalUnreadableServersNeverMatch4438(t *testing.T) {
	ctxFixture(t)
	const bad = "https://bad host" // a space in the host: url.Parse refuses it
	writeRawConfig(t, "server = \""+bad+"\"\nmemory = \"hrn:mem:top:m\"\n[contexts.team]\nserver = \""+bad+"\"\nmemory = \"hrn:mem:team:m\"\n")
	t.Setenv(EnvContext, "team")
	for _, override := range []string{bad, "HTTPS://BAD HOST"} {
		c := reload(t)
		c.SetServerOverride(override)
		if got := c.Memory(); got != "" {
			t.Errorf("--server %q equal to the saved unreadable server received memory %q", override, got)
		}
	}
	for _, raw := range []string{bad, "not a url", "https://"} {
		if sameServer(raw, raw) {
			t.Errorf("sameServer(%q, itself) = true, want false (unreadable)", raw)
		}
	}
}

func TestSameServerTable4438(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"https://x.example", "x.example", true},
		{"https://x.example:443", "https://X.example/", true},
		{"http://x.example:80", "http://x.example", true},
		{"http://x.example", "https://x.example", false},
		{"https://x.example:8443", "https://x.example", false},
		{"https://[::1]:8080/x", "[::1]:8080", true},
		{"https://[::1]:8080", "https://[::1:8080]", false},
		// A default port is the default of its own scheme only (cli#4454).
		{"http://x.example:443", "http://x.example", false},
		{"https://x.example:80", "https://x.example", false},
		{"http://x.example:443", "https://x.example", false},
		{"https://x.example:80", "http://x.example", false},
		// An empty value is the empty server: it matches itself and no readable or unreadable one.
		{"", "", true},
		{"", "https://x.example", false},
		{"", "https://bad host", false},
		{"", "not a url", false},
	} {
		if got := sameServer(tc.a, tc.b); got != tc.want {
			t.Errorf("sameServer(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
		if got := sameServer(tc.b, tc.a); got != tc.want {
			t.Errorf("sameServer(%q, %q) = %v, want %v (not symmetric)", tc.b, tc.a, got, tc.want)
		}
	}
}

func writeRawConfig(t *testing.T, body string) {
	t.Helper()
	path, err := File()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// serverKey names the server a value points at (cli#4454): the empty value is the empty key and is readable; a value with no
// host is not readable; a default port is dropped only under its own scheme.
func TestServerKeyTable4454(t *testing.T) {
	for _, tc := range []struct {
		raw, key string
		ok       bool
	}{
		{"", "", true},
		{"   ", "", true},
		{"https://bad host", "", false},
		{"not a url", "", false},
		{"https://", "", false},
		{"HTTPS://X.example:443/p", "https://x.example", true},
		{"http://x.example:80", "http://x.example", true},
		{"x.example", "https://x.example", true},
		{"http://x.example:443", "http://x.example:443", true},
		{"https://x.example:80", "https://x.example:80", true},
	} {
		if key, ok := serverKey(tc.raw); key != tc.key || ok != tc.ok {
			t.Errorf("serverKey(%q) = (%q, %v), want (%q, %v)", tc.raw, key, ok, tc.key, tc.ok)
		}
	}
}

// An empty saved server never lends its settings to an effective server that cannot be read (cli#4454): the empty key must not
// match an unreadable one, for the top-level server and for a context that shares it.
func TestEmptySavedServerNeverLendsToAnUnreadableOne4454(t *testing.T) {
	ctxFixture(t)
	// An explicit empty server: without the line viper supplies the default server, which is not empty.
	writeRawConfig(t, "server = \"\"\nmemory = \"hrn:mem:top:m\"\n[contexts.team]\norg = \"o\"\n")
	t.Setenv(EnvContext, "team")
	// Positive control: with no server anywhere, an effective server that is also empty is the same (empty) server.
	if got := reload(t).Memory(); got != "hrn:mem:top:m" {
		t.Fatalf("the control config did not hold an empty server: memory = %q", got)
	}
	for _, override := range []string{"https://bad host", "not a url", "https://"} {
		c := reload(t)
		c.SetServerOverride(override)
		if got := c.Memory(); got != "" {
			t.Errorf("--server %q (unreadable) received the top-level memory %q of a config with no server", override, got)
		}
		if got := c.Org(); got != "" {
			t.Errorf("--server %q (unreadable) received the context's org %q of a context with no server", override, got)
		}
	}
}
