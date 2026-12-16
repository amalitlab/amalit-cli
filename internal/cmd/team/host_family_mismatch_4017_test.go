package team

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/delivery"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
)

// cli#4017: 15 minutes of family-mismatch holds fire the no-screen alarm. The
// local event names family-mismatch; the server report keeps no_screen.
func TestFamilyMismatchAlarmNamesItLocallyAndReportsNoScreen4017(t *testing.T) {
	d, events, calls := noScreenWiring(t, map[string][]string{
		"HealthSweepSetTerminals": {`{"data":{"setHostWorkerTerminals":{"stored":[{"id":"r1","urn":"u"}],"refused":[]}}}`},
	})
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 15; m++ {
		e := heldUnknown(t0.Add(time.Duration(m) * time.Minute))
		e.Reason = "family-mismatch"
		d.Emit(e)
	}
	var reports []deliveryCall
	for _, c := range calls() {
		if c.op == "HealthSweepSetTerminals" {
			reports = append(reports, c)
		}
	}
	if len(reports) != 1 || !strings.Contains(string(reports[0].vars["input"]), `"no_screen"`) {
		t.Fatalf("reports = %+v, want one carrying no_screen", reports)
	}
	var found []hostpoller.Event
	for _, e := range *events {
		if e.Kind == "delivery-no-screen" {
			found = append(found, e)
		}
	}
	if len(found) != 1 || found[0].Outcome != "family-mismatch" {
		t.Fatalf("no-screen events = %+v, want one with outcome family-mismatch", found)
	}
}

// The whole path: a real Deliverer hold, through the status book, names both
// families in `host status`.
func TestHostStatusNamesBothFamilies4017(t *testing.T) {
	dir := t.TempDir()
	cfg := &hostpoller.Config{StateFile: filepath.Join(dir, "state.json"), PollIntervalSeconds: 30, Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/bin/true"}}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	book := delivery.NewStatusBook(cfg.DeliveryStateDir())
	var e delivery.Event
	// Built from JSON so this test compiles before the fields exist.
	if err := json.Unmarshal([]byte(`{"Worker":"andi","WorkerID":"wkr1","Kind":"held","Reason":"family-mismatch","TerminalFamily":"claude","ConfigFamily":"codex"}`), &e); err != nil {
		t.Fatal(err)
	}
	e.Time = now.Add(-10 * time.Second)
	book.Observe(e)
	if err := book.Step(now, delivery.StepRead); err != nil {
		t.Fatal(err)
	}
	d := hostDeliveryStatus(cfg, now)
	var buf strings.Builder
	writeHostDelivery(&buf, d)
	if want := "FAMILY MISMATCH: the terminal runs claude, the config says codex"; !strings.Contains(buf.String(), want) {
		t.Errorf("status lacks %q: %s", want, buf.String())
	}
	out, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"familyMismatch":{"terminal":"claude","config":"codex"}`; !strings.Contains(string(out), want) {
		t.Errorf("--json lacks %s: %s", want, out)
	}
}

// The recorded episode stays on the status line through a family-mismatch hold.
func TestHostStatusKeepsNoScreenThroughAFamilyMismatchHold4017(t *testing.T) {
	cfg := &hostpoller.Config{StateFile: filepath.Join(t.TempDir(), "state.json"), PollIntervalSeconds: 30, Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/bin/true"}}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	since := now.Add(-20 * time.Minute)
	book := delivery.NewStatusBook(cfg.DeliveryStateDir())
	e := delivery.Event{Time: since, Worker: "andi", WorkerID: "wkr1", Kind: delivery.Held, Reason: "family-mismatch", Terminal: "term_a"}
	book.Observe(e)
	book.NoScreen(delivery.NoScreenEpisode{Worker: "andi", WorkerID: "wkr1", Terminal: "term_a", HeldSince: since, Pending: 1})
	e.Time = now
	book.Observe(e)
	if err := book.Step(now, delivery.StepRead); err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	writeHostDelivery(&buf, hostDeliveryStatus(cfg, now))
	if !strings.Contains(buf.String(), "NOTHING TYPED since") {
		t.Errorf("the episode was dropped: %s", buf.String())
	}
}
