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

// `host status` names the families, and says which the config says and which the
// poller last launched.
func TestHostStatusNamesBothFamilies4017(t *testing.T) {
	cases := map[string]struct{ config, launched, text, json string }{
		"config": {"codex", "", "FAMILY MISMATCH: the terminal runs claude, the config says codex (relaunch it on codex, or change its configured or assigned family and relaunch it through the poller)",
			`"familyMismatch":{"terminal":"claude","config":"codex","launched":null}`},
		"last launch": {"claude", "codex", "FAMILY MISMATCH: the terminal runs claude, the poller last launched it on codex (the config says claude; relaunch it on codex, or relaunch it through the poller, changing its configured or assigned family first if that is wrong)",
			`"familyMismatch":{"terminal":"claude","config":"claude","launched":"codex"}`},
		"no configured family": {"", "codex", "the poller last launched it on codex (the config names none; relaunch",
			`"familyMismatch":{"terminal":"claude","config":"","launched":"codex"}`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := &hostpoller.Config{StateFile: filepath.Join(t.TempDir(), "state.json"), PollIntervalSeconds: 30, Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/bin/true"}}
			now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
			book := delivery.NewStatusBook(cfg.DeliveryStateDir())
			book.Observe(delivery.Event{Time: now.Add(-10 * time.Second), Worker: "andi", WorkerID: "wkr1", Kind: delivery.Held, Reason: delivery.HoldFamilyMismatch,
				TerminalFamily: "claude", ConfigFamily: c.config, LaunchedFamily: c.launched})
			if err := book.Step(now, delivery.StepRead); err != nil {
				t.Fatal(err)
			}
			d := hostDeliveryStatus(cfg, now)
			var buf strings.Builder
			writeHostDelivery(&buf, d)
			if !strings.Contains(buf.String(), c.text) {
				t.Errorf("status lacks %q: %s", c.text, buf.String())
			}
			out, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(out), c.json) {
				t.Errorf("--json lacks %s: %s", c.json, out)
			}
		})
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
