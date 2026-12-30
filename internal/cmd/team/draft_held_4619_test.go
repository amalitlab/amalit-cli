package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// cli#4619 item 1: a draft-hold store that cannot be written is one host event
// naming the path, never a draft's text, and delivery goes on.
func TestDraftHoldStoreWriteFailureIsOneHostEvent4619(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a 0500 directory")
	}
	s, _ := deliveryFake(t, map[string][]string{"HealthSweepSetTerminals": {storedOK}})
	dir := t.TempDir()
	cfg := &hostpoller.Config{StateFile: filepath.Join(dir, "state.json"), Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/bin/true"}}
	var events []hostpoller.Event
	p := hostpoller.New(cfg, nil, nil, &hostpoller.State{}, "", func(hostpoller.Event) {})
	d := wireDelivery(p, cfg, s, func(e hostpoller.Event) { events = append(events, e) })
	if err := os.Chmod(cfg.DeliveryStateDir(), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfg.DeliveryStateDir(), 0o700) })
	t0 := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 16; m++ {
		e := heldDraft(t0.Add(time.Duration(m) * time.Minute))
		e.Span = "chat:SECRET-DRAFT-TEXT"
		d.Emit(e)
	}
	n := 0
	for _, e := range events {
		if e.Outcome == "draft-hold-store" {
			n++
			if !strings.Contains(e.Detail, cfg.DeliveryStateDir()) || strings.Contains(e.Detail, "SECRET") {
				t.Fatalf("event detail %q must name the path and no draft text", e.Detail)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d store-write events in a run of failing writes, want 1: %+v", n, events)
	}
}

// cli#4619 item 8: the roster shows every reason the schema knows by name, the
// four #9215 names included, and only a value outside the schema as "?".
func TestTerminalLabelNamesEveryKnownReason4619(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	at := now.Add(-time.Minute).Format(time.RFC3339)
	for _, name := range []string{"bare_shell", "guardrail_triggered", "menu_or_question", "model_at_capacity", "no_agent", "no_terminal", "no_turn_for_due_ticker", "rate_limited", "shed_staged_not_relaunched", "token_budget_exhausted", "unrecognized", "no_screen", "multiple_terminals", "plan_mode", "draft_held", "account_mismatch", "login_required", "permission_prompt", "trust_folder"} {
		r := name
		if got := terminalLabel(&workerTerminalDTO{Status: "locked", Reason: &r, CheckedAt: at}, now); got != "locked ("+name+", 1m)" {
			t.Errorf("%s renders %q", name, got)
		}
	}
	for _, r := range gen.AllWorkerTerminalReason {
		name := string(r)
		if got := terminalLabel(&workerTerminalDTO{Status: "locked", Reason: &name, CheckedAt: at}, now); strings.Contains(got, "?") {
			t.Errorf("schema reason %s renders %q", name, got)
		}
	}
	other := "from_a_newer_server"
	if got := terminalLabel(&workerTerminalDTO{Status: "locked", Reason: &other, CheckedAt: at}, now); got != "locked (?, 1m)" {
		t.Errorf("an unknown reason renders %q", got)
	}
}

// cli#4619: the store, a log line and a report carry codes and times only.
func TestDraftHoldStoreHoldsNoDraftText4619(t *testing.T) {
	dir := t.TempDir()
	s := &delivery.DraftHolds{Dir: dir}
	e := heldDraft(time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC))
	e.Span = "chat:SECRET-DRAFT-TEXT"
	s.Observe(e)
	raw, err := os.ReadFile(filepath.Join(dir, "draft-holds.json"))
	if err != nil || strings.Contains(string(raw), "SECRET") {
		t.Fatalf("store %q err %v", raw, err)
	}
	ev := draftHeldEvent(delivery.HoldEpisode{Worker: "Calvin", WorkerID: "wkr1", Terminal: "term_calvin", Pending: 1}, e.Time)
	if strings.Contains(ev.Detail, "SECRET") {
		t.Fatalf("event: %q", ev.Detail)
	}
}

// A host whose registered set reads empty (config not loaded yet, or keyed
// differently) must not have its live episodes pruned as "removed workers".
func TestDraftHoldPruneKeepsEpisodesWhenNoWorkerIsRegistered4619(t *testing.T) {
	s, _ := deliveryFake(t, map[string][]string{"HealthSweepSetTerminals": {storedOK}})
	dir := t.TempDir()
	cfg := &hostpoller.Config{StateFile: filepath.Join(dir, "state.json"), Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/bin/true"}}
	p := hostpoller.New(cfg, nil, nil, &hostpoller.State{}, "", func(hostpoller.Event) {})
	d := wireDelivery(p, cfg, s, func(hostpoller.Event) {})
	t0 := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 16; m++ {
		d.Emit(heldDraft(t0.Add(time.Duration(m) * time.Minute)))
	}
	other := heldDraft(t0.Add(80 * time.Minute)) // past the hourly prune
	other.Worker, other.WorkerID = "Other", "wkr2"
	d.Emit(other)
	if !(&delivery.DraftHolds{Dir: cfg.DeliveryStateDir()}).Open("wkr1", t0.Add(16*time.Minute)) {
		t.Fatal("the prune dropped a live episode because no worker was registered")
	}
}
