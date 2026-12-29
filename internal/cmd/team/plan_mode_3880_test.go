package team

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/guardedpush"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// cli#3880: `team push` into a plan-mode session holds by name and sends no
// key, a draft included: clearing it would erase text and then send nothing.
func TestPushHoldsInPlanMode3880(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "orcaterm", "testdata", "manual-mode-3863", "plan-mode.json"))
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result struct {
			Terminal struct {
				Source string   `json:"source"`
				Tail   []string `json:"tail"`
			} `json:"terminal"`
		} `json:"result"`
	}
	if err = json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	captured := env.Result.Terminal.Tail
	// The update banner on the footer's own row (not captured in plan mode).
	banner := slices.Clone(captured)
	footer := slices.IndexFunc(banner, func(l string) bool { return strings.Contains(l, "plan mode on") })
	if footer < 0 {
		t.Fatal("the capture has no plan footer")
	}
	// Without its "· …" segments: after one, the banner is just more of it.
	banner[footer] = "  ⏸ plan mode on (shift+tab to cycle)          ✔ Update installed · /restart to apply"
	for name, c := range map[string]struct {
		tail  []string
		draft string
	}{
		"empty composer":         {captured, ""},
		"a draft":                {captured, "not yet"},
		"banner, empty composer": {banner, ""},
		"banner, a draft":        {banner, "not yet"},
	} {
		t.Run(name, func(t *testing.T) {
			screen := map[string]any{"source": env.Result.Terminal.Source, "tail": c.tail, "draft": c.draft}
			a := pushTerminal{now: time.Now, verify: func(context.Context, string, string) (string, error) { return "session", nil },
				run: func(_ context.Context, args []string) orcaterm.Result {
					if args[1] == "list" {
						return envelope(map[string]any{"terminals": []any{map[string]any{"handle": "term", "worktreePath": "/repo/iris", "agentIdentity": "claude", "connected": true, "writable": true}}})
					}
					return envelope(map[string]any{"terminal": screen})
				}}
			now := time.Unix(0, 0)
			keys := 0
			engine := guardedpush.Engine{
				Observe: a.observe,
				Now:     func() time.Time { return now },
				Sleep:   func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil },
				Clear:   func(context.Context, string) error { keys++; return nil },
				Submit:  func(context.Context, string) error { keys++; return nil },
				Locked: func(_ string, work func(func() bool) guardedpush.Result) guardedpush.Result {
					return work(func() bool { return true })
				},
			}
			r := engine.Run(context.Background(), guardedpush.Request{Sender: "Iris", Message: "hello", Attempt: "0123456789abcdef"},
				guardedpush.Options{Wait: 5 * time.Minute, DraftWait: time.Minute, Stable: 30 * time.Second, Confirm: 10 * time.Second, Poll: 5 * time.Second})
			if r.Outcome != guardedpush.HeldUnknown || r.Reason != "plan-mode" || keys != 0 {
				t.Errorf("result %+v, %d keys; want held plan-mode and none", r, keys)
			}
		})
	}
}

// The server's reason enum has plan_mode (amalit-server efd7d93236), so the
// health report sends it as itself (cli#4556), not as unrecognized.
func TestHealthReportsPlanMode4556(t *testing.T) {
	status := health3694Batch(
		health3694Row("Iris", "locked", "empty", "plan_mode"),
		health3694Row("Juno", "idle", "empty", ""),
		health3694Row("Kai", "idle", "empty", ""),
	)
	out, n, sent, err := health1181RunFixture(t, health3694Stored("w1", "w2", "w3"), 0, true, health3694Registrations, status, `{"hostId":"own"}`)
	if err != nil || n != 1 {
		t.Fatalf("err %v writes %d out %s", err, n, out)
	}
	input, _ := sent["input"].(map[string]any)
	reports, _ := input["reports"].([]any)
	if len(reports) != 3 {
		t.Fatalf("reports %v", reports)
	}
	want := []struct{ status, reason string }{{"locked", "plan_mode"}, {"idle", ""}, {"idle", ""}}
	for i, w := range want {
		row, _ := reports[i].(map[string]any)
		got, _ := row["reason"].(string)
		if row["status"] != w.status || got != w.reason {
			t.Errorf("row %d sent %v, want %s/%q", i, row, w.status, w.reason)
		}
	}
}
