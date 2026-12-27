//go:build linux

package hostpoller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #4559 item 7: the relaunch loop calls the same step, so a Codex relaunch logs the skip too (a loop that stopped calling
// writeModelHook would leave a Claude relaunch's hook file unwritten, which TestPeriodicRelaunchUsesTwoSweeps... pins, and
// a Codex one silent, which this pins), and leaves the home as it is.
func TestACodexRelaunchLogsTheModelHookSkipAndLeavesTheHome4559(t *testing.T) {
	home := t.TempDir()
	f := newLoopFixtureFor2060(t, "codex", AccountProfile{Bin: "codex", CodexHome: home})
	var skips []Event
	f.p.emit = func(e Event) {
		if e.Kind == "model-hook-skipped" && e.Type == "worker.relaunch" {
			skips = append(skips, e)
		}
	}
	for i := 0; i < 2; i++ { // the first sweep observes, the second launches
		if err := f.p.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.p.Wait()
	}
	if len(f.launches) != 1 {
		t.Fatalf("launches=%d", len(f.launches))
	}
	if len(skips) != 1 || !strings.Contains(skips[0].Detail, filepath.Join(home, codexHookRel)) {
		t.Fatalf("the relaunch logs one skip that names the home's file: %+v", skips)
	}
	if _, err := os.Stat(filepath.Join(home, codexHookRel)); !os.IsNotExist(err) {
		t.Fatalf("the relaunch wrote the Codex home: %v", err)
	}
}
