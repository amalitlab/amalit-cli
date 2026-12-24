package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// amalit-cli#4439 (QAAS, Holger 2026-12-24: forbid): no server-less context holds settings. The sequence that used to
// work, add a server-only context, unset its server, add an org, is now refused at its last step, and the file is
// untouched by the refusal.
func TestContextAddOrgToAServerlessContextIsRefused4439(t *testing.T) {
	testFactory(t)
	if _, _, err := run4385(t, "context", "add", "t", "--server", "https://example.com"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run4385(t, "context", "unset", "t", "server"); err != nil {
		t.Fatalf("unset of the server of a server-only context must stay allowed: %v", err)
	}
	cfgFile := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "amalit", "config.toml")
	before, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = run4385(t, "context", "add", "t", "--org", "o1")
	if err == nil || exitCodeFor(err) != 2 {
		t.Fatalf("add --org to a server-less context: err = %v (exit %d), want a usage refusal", err, exitCodeFor(err))
	}
	if got := contextValue4383(t, "t", "org"); got != "" {
		t.Errorf("the refused write left org = %q", got)
	}
	if after, _ := os.ReadFile(cfgFile); string(after) != string(before) {
		t.Errorf("the refusal changed config.toml:\n%s\n--- was ---\n%s", after, before)
	}
	// Giving the server in the same write is the way out.
	if _, _, err := run4385(t, "context", "add", "t", "--server", "https://example.com", "--org", "o1"); err != nil {
		t.Errorf("add --server --org to a server-less context was refused: %v", err)
	}
	if got := contextValue4383(t, "t", "org"); got != "o1" {
		t.Errorf("org = %q, want o1", got)
	}
}
