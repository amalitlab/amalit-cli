package hostpoller

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/delivery"
	"github.com/hadron-memory/hadron-cli/internal/hostfacts"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#4017: each remedy `host status` prints for a family-mismatch must clear
// the hold. These apply it and deliver again, through the poller's own
// recipient, launch record and all.

type remedyOrca struct {
	tree, family string
}

func (o *remedyOrca) List(context.Context) ([]orcaterm.Terminal, error) {
	return []orcaterm.Terminal{{Handle: "term", WorktreePath: o.tree, AgentIdentity: &o.family, Connected: true, Writable: true, IncarnationID: "pid-" + o.family}}, nil
}

func (o *remedyOrca) ReadScreen(context.Context, string) *orcaterm.Screen {
	if o.family == "codex" {
		return &orcaterm.Screen{Source: "screen", Tail: []string{"  Worked for 33s • 16:32", "› Ask Codex to do anything", "  GPT-6-Sol high · ~/w · y", "  ? for shortcuts"}}
	}
	rule := "────────────────────────────────────────"
	return &orcaterm.Screen{Source: "screen", Tail: []string{"⏺ Done.", "✻ Cogitated for 1m 3s", rule, "❯ ", rule, "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}}
}

func (o *remedyOrca) Send(context.Context, string, string, orcaterm.SendOptions) orcaterm.Receipt {
	return orcaterm.Receipt{Accepted: true, TurnStarted: true}
}

type remedyServer struct{}

func (remedyServer) Ack(context.Context, string, []delivery.Through) (delivery.AckResult, error) {
	return delivery.Acked, nil
}
func (remedyServer) Hold(context.Context, string, string, string) error {
	return delivery.ErrHoldUnavailable
}

func TestEveryPrintedRemedyClearsAFamilyMismatch4017(t *testing.T) {
	// The assigned account's tool is the configured family; record is what the
	// poller last launched ("" for no launch).
	type world struct {
		fx   *platformFixture3237
		orca *remedyOrca
	}
	assign := func(t *testing.T, w world, tool string) {
		if tool == "claude" {
			tool = "claude-code"
		}
		w.fx.account("work", hostfacts.Entry{Family: "claude", AgentTool: tool})
		step(t, w.fx.p)
	}
	launch := func(t *testing.T, w world, tool string) {
		if err := w.fx.p.state.recordAgent("id-w-iris", "hadron-cli/iris", 7, "", tool); err != nil {
			t.Fatal(err)
		}
		w.orca.family = tool
	}
	relaunchOnExpected := func(expected string) func(*testing.T, world) {
		return func(_ *testing.T, w world) { w.orca.family = expected }
	}
	changeFamilyAndRelaunch := func(t *testing.T, w world) {
		assign(t, w, "claude")
		launch(t, w, "claude")
	}
	cases := map[string]struct {
		configured, record, terminal string
		fromLaunch                   bool // the hold is against the last launch, not the config
		remedies                     map[string]func(*testing.T, world)
	}{
		"no launch record": {"codex", "", "claude", false, map[string]func(*testing.T, world){
			"relaunch on the configured family":                 relaunchOnExpected("codex"),
			"change the family and relaunch through the poller": changeFamilyAndRelaunch,
		}},
		"record equals the config": {"codex", "codex", "claude", false, map[string]func(*testing.T, world){
			"relaunch on the recorded family":                   relaunchOnExpected("codex"),
			"change the family and relaunch through the poller": changeFamilyAndRelaunch,
		}},
		"record differs from the config": {"claude", "codex", "claude", true, map[string]func(*testing.T, world){
			"relaunch on the recorded family": relaunchOnExpected("codex"),
			"relaunch through the poller":     func(t *testing.T, w world) { launch(t, w, "claude") },
		}},
	}
	for name, c := range cases {
		for remedy, apply := range c.remedies {
			t.Run(name+"/"+remedy, func(t *testing.T) {
				w := world{fx: newPlatform3237(t, iris3237()), orca: &remedyOrca{family: c.terminal}}
				w.fx.tree("r1", "/orca/hadron-cli/iris")
				assign(t, w, c.configured)
				if c.record != "" {
					if err := w.fx.p.state.recordAgent("id-w-iris", "hadron-cli/iris", 7, "", c.record); err != nil {
						t.Fatal(err)
					}
				}
				w.orca.tree = t.TempDir()
				if err := os.Mkdir(filepath.Join(w.orca.tree, ".git"), 0o755); err != nil {
					t.Fatal(err)
				}
				d := delivery.New(remedyServer{}, w.orca, t.TempDir())
				d.Bound = func(string) string { return "id-w-iris" }
				now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
				d.Now = func() time.Time { return now }
				// Which case this is: the record overrides the config only when they differ.
				if r, ok := w.fx.p.recipient("id-w-iris"); !ok || r.TUIFromLaunch != c.fromLaunch {
					t.Fatalf("recipient %+v, %v, want TUIFromLaunch %v", r, ok, c.fromLaunch)
				}
				deliver := func() delivery.Outcome {
					r, ok := w.fx.p.recipient("id-w-iris")
					if !ok {
						t.Fatal("no recipient")
					}
					r.Worktrees = []string{w.orca.tree}
					return d.Deliver(context.Background(), delivery.Batch{ID: "proof", BatchKey: "k", WorkerID: "id-w-iris",
						Ranges: []delivery.Range{{ChannelID: "ch", Incarnation: 1, FromSeq: 1, ThroughSeq: 1, Seqs: []int{1}}},
						Text:   "[hadron chat #1] Ada: dispatch", DeliverAfter: now.Add(-time.Minute), BusyDeadline: now.Add(time.Minute), ProofExpiresAt: now.Add(10 * time.Minute)}, r)
				}
				if o := deliver(); o.Reason != delivery.HoldFamilyMismatch {
					t.Fatalf("before the remedy: %+v", o)
				}
				apply(t, w)
				if o := deliver(); o.Kind != delivery.Delivered {
					t.Fatalf("after %q: %+v", remedy, o)
				}
			})
		}
	}
	// Why no remedy is "edit the config": a record equal to the old value
	// overrides the new one.
	t.Run("editing the config alone does not clear a recorded launch", func(t *testing.T) {
		fx := newPlatform3237(t, iris3237())
		w := world{fx: fx, orca: &remedyOrca{}}
		fx.tree("r1", "/orca/hadron-cli/iris")
		assign(t, w, "codex")
		if err := fx.p.state.recordAgent("id-w-iris", "hadron-cli/iris", 7, "", "codex"); err != nil {
			t.Fatal(err)
		}
		assign(t, w, "claude")
		if r, _ := fx.p.recipient("id-w-iris"); r.TUI != "codex" || !r.TUIFromLaunch {
			t.Fatalf("recipient %+v, want the record to override", r)
		}
	})
}
