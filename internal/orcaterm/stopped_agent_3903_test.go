package orcaterm

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	ts "github.com/hadron-memory/hadron-cli/internal/terminalstatus"
)

// hadron-cli#3903: what the health sweep makes of the tab a really stopped
// agent leaves. `team host move` closes the ones that do not read as a shell,
// so a reading that changes here changes what it closes.
func TestStoppedAgentTab3903(t *testing.T) {
	for name, want := range map[string]ts.Reason{
		"codex-terminated":         ts.BareShell,
		"claude-terminated":        ts.BareShell,
		"claude-inline-terminated": ts.Unrecognized,
		"codex-killed":             ts.Unrecognized,
		"claude-killed":            ts.Unrecognized,
	} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", "stopped-agent-3903", name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			sc := NewClient(func(context.Context, []string) Result { return Result{Stdout: string(b)} }).ReadScreen(context.Background(), "h")
			got := Classify(Terminal{Handle: "h", Connected: true, Writable: true}, sc, now)
			if got.Reason != want {
				t.Fatalf("%s/%s, want %s", got.Status, got.Reason, want)
			}
			if shown := ScreenAgentFamily(sc); (shown != "") != (want == ts.Unrecognized) {
				t.Fatalf("agent chrome %q on a screen read as %s", shown, want)
			}
		})
	}
}
