package team

// cli#3917: the unmatched row kept by cli#3902 stays in its file. These drive
// the command's own wiring and read what really leaves it: request variables,
// printed event lines and the other state files.

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

const row3917 = "SECRET-ROW"

func TestHostRunSendsAndPrintsNoScreenText3917(t *testing.T) {
	// The row under an empty composer holds as screen-unknown; above it, the
	// idle is not proven and the line is deferred as busy.
	under := []string{"✻ Cogitated for 1m 3s", stepRule, "❯ ", stepRule, stepHint, "  SECRET-ROW under the box"}
	above := []string{"SECRET-ROW nobody classified", stepRule, "❯ ", stepRule, stepHint}
	wake := stepWakePage(time.Now().UTC())
	// The batch's busy deadline is ahead of this run, as the wake's is.
	batch := strings.NewReplacer("2026-10-19T11:58:00Z", time.Now().UTC().Add(-time.Minute).Format(time.RFC3339),
		"2026-10-19T12:08:00Z", time.Now().UTC().Add(10*time.Minute).Format(time.RFC3339)).Replace(batch1917)
	for name, c := range map[string]struct {
		screen []string
		batch  string
		wake   string
		polls  int    // four minutes apart
		want   string // an event or request that shows the path ran
	}{
		// Long enough for the no-screen report to be sent.
		"batch and wake held screen-unknown": {under, batch, wake, 6, "HealthSweepSetTerminals"},
		// Both polls are inside the busy deadline, past which it types.
		"batch and wake deferred busy": {above, batch, wake, 2, "delivery-deferred busy"},
	} {
		t.Run(name, func(t *testing.T) {
			root, stateDir := t.TempDir(), t.TempDir()
			tree := filepath.Join(root, "iris")
			if err := os.MkdirAll(filepath.Join(tree, ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tree, ".git", "hadron-team-session.json"), []byte(`{"workerId":"wkr1"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			orca := &fakeOrcaRunner{tree: tree, screen: c.screen}
			prev := orcaRunner
			orcaRunner = func(string) orcaterm.Runner { return orca.run }
			t.Cleanup(func() { orcaRunner = prev })

			bodies := map[string][]string{"HealthSweepSetTerminals": {`{"data":{"setHostWorkerTerminals":{"stored":[{"id":"r1","urn":"u"}],"refused":[]}}}`}}
			for range c.polls {
				bodies["DeliveryBatches"] = append(bodies["DeliveryBatches"], c.batch)
				bodies["DueWakes"] = append(bodies["DueWakes"], c.wake)
			}
			srv, calls := deliveryFake(t, bodies)
			now := time.Now()
			srv.now = func() time.Time { return now }
			cfg := &hostpoller.Config{StateFile: filepath.Join(stateDir, "state.json"), WorktreesRoot: root,
				Workers:  map[string]hostpoller.WorkerConfig{"Iris": {Family: "claude", Worktrees: []string{"iris"}}},
				Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/nonexistent/orca"}}

			var printed []*strings.Builder
			var printers []func(hostpoller.Event)
			for _, asJSON := range []bool{false, true} {
				io, _, _ := output.Test()
				out := &strings.Builder{}
				io.Out, io.ErrOut = output.Tracked(out), out
				printed = append(printed, out)
				printers = append(printers, hostEventPrinter(&cmdutil.Factory{IOStreams: io, JSON: asJSON}))
			}
			emit := func(e hostpoller.Event) {
				for _, p := range printers {
					p(e)
				}
			}
			p := hostpoller.New(cfg, stepRegistrar{workerID: "wkr1"}, hostpoller.ExecHost{}, &hostpoller.State{}, "", emit)
			d := wireDelivery(p, cfg, srv, emit)
			d.Now = func() time.Time { return now }
			for range c.polls {
				if err := p.Step(context.Background()); err != nil {
					t.Fatal(err)
				}
				p.Wait()
				now = now.Add(4 * time.Minute)
			}

			record := filepath.Join(stateDir, "delivery", "unrecognized.json")
			if b, err := os.ReadFile(record); err != nil || !strings.Contains(string(b), row3917) {
				t.Fatalf("no row was kept, so this shows nothing: %v %s", err, b)
			}
			var ran strings.Builder
			for _, call := range calls() {
				b, err := json.Marshal(call.vars)
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(&ran, "%s %s\n", call.op, b)
			}
			sent := ran.String()
			if strings.Contains(sent, row3917) {
				t.Errorf("screen text in a request:\n%s", sent)
			}
			for _, out := range printed {
				if strings.Contains(out.String(), row3917) {
					t.Errorf("screen text in an event line:\n%s", out)
				}
			}
			if seen := sent + printed[0].String(); !strings.Contains(seen, c.want) {
				t.Fatalf("%q never happened:\n%s", c.want, seen)
			}
			files := 0
			err := filepath.WalkDir(stateDir, func(path string, e fs.DirEntry, err error) error {
				if err != nil || e.IsDir() || path == record {
					return err
				}
				files++
				b, err := os.ReadFile(path)
				if strings.Contains(string(b), row3917) {
					t.Errorf("screen text in %s", path)
				}
				return err
			})
			if err != nil || files == 0 {
				t.Fatalf("state files read: %d, %v", files, err)
			}
		})
	}
}

const batch1917 = `{"data":{"deliveryBatches":{"batches":[{"id":"PROOF-3917","worker":{"id":"wkr1"},
 "text":"[hadron chat #5] Ada: hi","deliverAfter":"2026-10-19T11:58:00Z","busyDeadline":"2026-10-19T12:08:00Z",
 "interrupt":false,"overflow":0,"ranges":[{"channel":{"id":"ch1"},"incarnation":2,"fromSeq":4,"throughSeq":5,"seqs":[5]}]}],
 "pageInfo":{"hasNextPage":false,"endCursor":"c1"}}}}`

// `team health sweep` over a state directory that holds a record sends and
// prints none of it. The fixture itself fails on PRIVATE_SCREEN in the output.
func TestHealthSweepSendsNothingFromTheRowFile3917(t *testing.T) {
	seeded := 0
	health1181Seed = func(dir string) {
		seeded++
		if err := os.MkdirAll(filepath.Join(dir, "delivery"), 0o700); err != nil {
			t.Fatal(err)
		}
		doc := `{"workers":{"w1":{"worker":"Iris","workerId":"w1","since":"2026-10-31T02:00:00Z","row":"PRIVATE_SCREEN"}}}`
		if err := os.WriteFile(filepath.Join(dir, "delivery", "unrecognized.json"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { health1181Seed = nil })
	wire := `{"data":{"setHostWorkerTerminals":{"stored":[{"id":"w1","urn":"u"}],"refused":[]}}}`
	for _, asJSON := range []bool{false, true} {
		out, writes, sent, err := health1181RunMode(t, wire, 0, asJSON)
		if err != nil || writes != 1 || out == "" {
			t.Fatalf("sweep: %d writes, %q, %v", writes, out, err)
		}
		b, err := json.Marshal(sent)
		if err != nil || strings.Contains(string(b), "PRIVATE_SCREEN") {
			t.Fatalf("screen text in the report: %v %s", err, b)
		}
	}
	if seeded != 2 {
		t.Fatalf("seeded %d times", seeded)
	}
}
