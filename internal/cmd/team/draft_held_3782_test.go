package team

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// cli#3782: a chat delivery held for a draft for 15 minutes is reported as a
// terminal report (locked, prompt not_empty, reason draft_held), once per
// episode; the health sweep keeps saying it while the episode lasts.

func heldDraft(at time.Time) delivery.Event {
	return delivery.Event{Time: at, Worker: "Calvin", WorkerID: "wkr1", Span: "chat:ch1", Kind: delivery.Held, Reason: delivery.HoldDraft, Terminal: "term_calvin"}
}

func terminalReports(calls []deliveryCall) []deliveryCall {
	var out []deliveryCall
	for _, c := range calls {
		if c.op == "HealthSweepSetTerminals" {
			out = append(out, c)
		}
	}
	return out
}

const storedOK = `{"data":{"setHostWorkerTerminals":{"stored":[{"id":"r1","urn":"u"}],"refused":[]}}}`

func TestDraftHeldIsReportedOncePerEpisode3782(t *testing.T) {
	d, _, calls := noScreenWiring(t, map[string][]string{"HealthSweepSetTerminals": {storedOK}})
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 14; m++ {
		d.Emit(heldDraft(t0.Add(time.Duration(m) * time.Minute)))
	}
	if n := len(terminalReports(calls())); n != 0 {
		t.Fatalf("reported %d times under the limit", n)
	}
	for m := 15; m <= 78; m++ {
		d.Emit(heldDraft(t0.Add(time.Duration(m) * time.Minute)))
	}
	reports := terminalReports(calls())
	if len(reports) != 1 {
		t.Fatalf("terminal reports = %d, want exactly one for the episode", len(reports))
	}
	in := string(reports[0].vars["input"])
	for _, want := range []string{`"locked"`, `"draft_held"`, `"not_empty"`, `"wkr1"`} {
		if !strings.Contains(in, want) {
			t.Errorf("report %s lacks %s", in, want)
		}
	}
}

func TestDraftHeldAScreenUnknownHoldIsNotADraftReport3782(t *testing.T) {
	d, _, calls := noScreenWiring(t, map[string][]string{"HealthSweepSetTerminals": {storedOK}})
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 20; m++ {
		d.Emit(heldUnknown(t0.Add(time.Duration(m) * time.Minute)))
	}
	for _, c := range terminalReports(calls()) {
		if strings.Contains(string(c.vars["input"]), "draft_held") {
			t.Fatalf("screen-unknown holds reported draft_held: %s", c.vars["input"])
		}
	}
}

func TestDraftHeldFailureIsRetriedAndLoggedAsACode3782(t *testing.T) {
	d, events, calls := noScreenWiring(t, map[string][]string{
		"HealthSweepSetTerminals": {
			`{"errors":[{"message":"UPSTREAM-SECRET-TEXT","extensions":{"code":"INTERNAL"}}]}`,
			storedOK,
		},
	})
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 25; m++ {
		d.Emit(heldDraft(t0.Add(time.Duration(m) * time.Minute)))
	}
	if n := len(terminalReports(calls())); n != 2 {
		t.Fatalf("attempts = %d, want 2 (failed at 15m, stored after the 5m backoff)", n)
	}
	var line string
	for _, e := range *events {
		if strings.Contains(e.Detail, "UPSTREAM-SECRET-TEXT") {
			t.Fatalf("upstream text in a line: %q", e.Detail)
		}
		if e.Outcome == "draft-held-report" {
			line = e.Detail
		}
	}
	if !strings.Contains(line, "draft_held") || !strings.Contains(line, "(ERROR)") {
		t.Fatalf("failure line = %q, want draft_held and a code", line)
	}
}

// A server without hadron-server#6402 refuses the value at input validation:
// that is logged as a code and retried later, never crashes delivery.
func TestDraftHeldOldServerRefusalIsACode3782(t *testing.T) {
	d, events, _ := noScreenWiring(t, map[string][]string{
		"HealthSweepSetTerminals": {`{"errors":[{"message":"Variable \"$input\" got invalid value \"draft_held\" at \"input.reports[0].reason\"; Value \"draft_held\" does not exist in \"WorkerTerminalReason\" enum.","extensions":{"code":"BAD_USER_INPUT"}}]}`},
	})
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 16; m++ {
		d.Emit(heldDraft(t0.Add(time.Duration(m) * time.Minute)))
	}
	found := false
	for _, e := range *events {
		if e.Outcome == "draft-held-report" && strings.Contains(e.Detail, "(UNSUPPORTED)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no UNSUPPORTED failure line in %+v", *events)
	}
}

func TestDraftHeldDeliveryWritesTheEpisodeTheSweepReads3782(t *testing.T) {
	s, _ := deliveryFake(t, map[string][]string{"HealthSweepSetTerminals": {storedOK}})
	dir := t.TempDir()
	cfg := &hostpoller.Config{StateFile: filepath.Join(dir, "state.json"), Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/bin/true"}}
	p := hostpoller.New(cfg, nil, nil, &hostpoller.State{}, "", func(hostpoller.Event) {})
	d := wireDelivery(p, cfg, s, func(hostpoller.Event) {})
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 16; m++ {
		d.Emit(heldDraft(t0.Add(time.Duration(m) * time.Minute)))
	}
	store := &delivery.DraftHolds{Dir: cfg.DeliveryStateDir()}
	if !store.Open("wkr1", t0.Add(16*time.Minute)) {
		t.Fatal("the sweep's store does not see the open episode")
	}
	d.Emit(delivery.Event{Time: t0.Add(17 * time.Minute), Worker: "Calvin", WorkerID: "wkr1", Kind: delivery.Delivered})
	if store.Open("wkr1", t0.Add(17*time.Minute)) {
		t.Fatal("the episode is still open after the batch was delivered")
	}
}

// --- the sweep ---

func sweepDraftRun(t *testing.T, wire string, seed func(dir string, now time.Time), row string) (string, int, map[string]any, error) {
	t.Helper()
	now := time.Now().UTC()
	prev, prevClock := health1181Seed, healthNow
	t.Cleanup(func() { health1181Seed, healthNow = prev, prevClock })
	healthNow = func() time.Time { return now }
	health1181Seed = func(dir string) {
		if seed != nil {
			seed(dir, now)
		}
	}
	status := health3694Batch(row, health3694Row("Juno", "idle", "empty", ""), health3694Row("Kai", "idle", "empty", ""))
	return health1181RunFixture(t, wire, 0, true, health3694Registrations, status, `{"hostId":"own"}`)
}

func seedDraft(dir string, now time.Time, heldFor time.Duration) {
	s := &delivery.DraftHolds{Dir: dir}
	for m := heldFor; m >= 0; m -= time.Minute {
		s.Observe(delivery.Event{Time: now.Add(-m), Worker: "Iris", WorkerID: "w1", Kind: delivery.Held, Reason: delivery.HoldDraft})
	}
}

func sentReason(t *testing.T, sent map[string]any) string {
	const worker = "w1"
	t.Helper()
	input, _ := sent["input"].(map[string]any)
	reports, _ := input["reports"].([]any)
	for _, r := range reports {
		m, _ := r.(map[string]any)
		if m["worker"] == worker {
			if m["reason"] == nil {
				return ""
			}
			return m["reason"].(string)
		}
	}
	t.Fatalf("no report for %s in %v", worker, sent)
	return ""
}

var draftRow = health3694Row("Iris", "locked", "not_empty", "unrecognized")

func TestSweepReportsDraftHeldWhileTheEpisodeLasts3782(t *testing.T) {
	_, _, sent, err := sweepDraftRun(t, health3694Stored("w1", "w2", "w3"), func(d string, n time.Time) { seedDraft(d, n, 20*time.Minute) }, draftRow)
	if err != nil {
		t.Fatal(err)
	}
	if got := sentReason(t, sent); got != "draft_held" {
		t.Fatalf("reason = %q, want draft_held after a later sweep", got)
	}
}

func TestSweepUnderTheLimitReadsUnrecognized3782(t *testing.T) {
	_, _, sent, err := sweepDraftRun(t, health3694Stored("w1", "w2", "w3"), func(d string, n time.Time) { seedDraft(d, n, 10*time.Minute) }, draftRow)
	if err != nil {
		t.Fatal(err)
	}
	if got := sentReason(t, sent); got != "unrecognized" {
		t.Fatalf("reason = %q, want unrecognized under 15 minutes", got)
	}
}

func TestSweepWithNoEpisodeReadsAsTheClassifierSays3782(t *testing.T) {
	_, _, sent, err := sweepDraftRun(t, health3694Stored("w1", "w2", "w3"), nil, draftRow)
	if err != nil {
		t.Fatal(err)
	}
	if got := sentReason(t, sent); got != "unrecognized" {
		t.Fatalf("reason = %q, want unrecognized with no episode", got)
	}
}

func TestSweepClearedDraftNoLongerReadsDraftHeld3782(t *testing.T) {
	seed := func(d string, n time.Time) {
		seedDraft(d, n, 20*time.Minute)
		(&delivery.DraftHolds{Dir: d}).Observe(delivery.Event{Time: n, WorkerID: "w1", Kind: delivery.Delivered})
	}
	_, _, sent, err := sweepDraftRun(t, health3694Stored("w1", "w2", "w3"), seed, draftRow)
	if err != nil {
		t.Fatal(err)
	}
	if got := sentReason(t, sent); got != "unrecognized" {
		t.Fatalf("reason = %q after the draft cleared", got)
	}
}

// Only a composer the classifier says holds a draft is rewritten: a menu, an
// empty prompt or a busy worker with an open episode is left as classified.
func TestSweepOnlyRewritesALockedDraftRow3782(t *testing.T) {
	for _, row := range []string{
		health3694Row("Iris", "locked", "menu", "menu_or_question"),
		health3694Row("Iris", "locked", "unknown", "no_screen"),
		health3694Row("Iris", "locked", "unknown", "unrecognized"), // not a draft prompt
		health3694Row("Iris", "busy", "empty", ""),
	} {
		_, _, sent, err := sweepDraftRun(t, health3694Stored("w1", "w2", "w3"), func(d string, n time.Time) { seedDraft(d, n, 20*time.Minute) }, row)
		if err != nil {
			t.Fatal(err)
		}
		if got := sentReason(t, sent); got == "draft_held" {
			t.Fatalf("row %s was rewritten to draft_held", row)
		}
	}
}

// A server without #6402 refuses the batch at input validation: the sweep sends
// the same reports once more with draft_held read as unrecognized, so the other
// workers' reports are not lost.
func TestSweepOldServerGetsUnrecognizedInstead3782(t *testing.T) {
	_, n, sent, err := sweepDraftRun(t, "ENUMOLD", func(d string, n time.Time) { seedDraft(d, n, 20*time.Minute) }, draftRow)
	if err != nil {
		t.Fatalf("an old server's refusal failed the sweep: %v", err)
	}
	if n != 2 {
		t.Fatalf("writes = %d, want the refused batch then one resend", n)
	}
	raw, _ := json.Marshal(sent)
	if strings.Contains(string(raw), "draft_held") {
		t.Fatalf("the resend still carries draft_held: %s", raw)
	}
	if got := sentReason(t, sent); got != "unrecognized" {
		t.Fatalf("resent reason = %q", got)
	}
}

// The unsupported-value code is draft_held's alone: a no_screen report refused
// the same concealed way keeps the ordinary code.
func TestNoScreenConcealedRefusalIsNotUnsupported3782(t *testing.T) {
	d, events, _ := noScreenWiring(t, map[string][]string{
		"HealthSweepSetTerminals": {`{"errors":[{"message":"Invalid GraphQL variable input.","extensions":{"code":"BAD_USER_INPUT"}}]}`},
	})
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 16; m++ {
		d.Emit(heldUnknown(t0.Add(time.Duration(m) * time.Minute)))
	}
	for _, e := range *events {
		if e.Outcome == "no-screen-report" && strings.Contains(e.Detail, "UNSUPPORTED") {
			t.Fatalf("a no_screen refusal read as unsupported: %q", e.Detail)
		}
	}
}

// The real server conceals which value it refused (formatGraphQLError): the
// fallback must work on that answer, not only on graphql-js's own message.
func TestSweepConcealedOldServerGetsUnrecognizedInstead3782(t *testing.T) {
	_, n, sent, err := sweepDraftRun(t, "ENUMOLD_CONCEALED", func(d string, n time.Time) { seedDraft(d, n, 20*time.Minute) }, draftRow)
	if err != nil {
		t.Fatalf("a concealed refusal failed the sweep: %v", err)
	}
	if n != 2 {
		t.Fatalf("writes = %d, want the refused batch then one resend", n)
	}
	if got := sentReason(t, sent); got != "unrecognized" {
		t.Fatalf("resent reason = %q", got)
	}
}

func TestDraftHeldConcealedRefusalIsCodedAndRetried3782(t *testing.T) {
	d, events, _ := noScreenWiring(t, map[string][]string{
		"HealthSweepSetTerminals": {`{"errors":[{"message":"Invalid GraphQL variable input.","extensions":{"code":"BAD_USER_INPUT"}}]}`},
	})
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for m := 0; m <= 16; m++ {
		d.Emit(heldDraft(t0.Add(time.Duration(m) * time.Minute)))
	}
	for _, e := range *events {
		if e.Outcome == "draft-held-report" && strings.Contains(e.Detail, "(UNSUPPORTED_OR_INVALID)") {
			return
		}
	}
	t.Fatalf("no UNSUPPORTED_OR_INVALID line in %+v", *events)
}

// An old server is asked once an hour, not on every retry and every sweep.
func TestDraftHeldRefusalIsRememberedAcrossDeliveryRetries3782(t *testing.T) {
	refusal := `{"errors":[{"message":"Invalid GraphQL variable input.","extensions":{"code":"BAD_USER_INPUT"}}]}`
	d, _, calls := noScreenWiring(t, map[string][]string{"HealthSweepSetTerminals": {refusal, refusal, refusal, refusal, refusal, refusal, refusal, refusal, refusal, refusal, refusal, refusal, refusal}})
	t0 := deliveryNow // the fake server's clock: the memo is read against it
	for m := 0; m <= 50; m++ {
		d.Emit(heldDraft(t0.Add(time.Duration(m-30) * time.Minute)))
	}
	if n := len(terminalReports(calls())); n != 1 {
		t.Fatalf("an old server was sent draft_held %d times in one hour, want 1", n)
	}
}

func TestSweepSkipsDraftHeldWhileARefusalIsRemembered3782(t *testing.T) {
	seed := func(d string, n time.Time) {
		seedDraft(d, n, 20*time.Minute)
		(&delivery.DraftHolds{Dir: d}).MarkUnsupported(n.Add(-10 * time.Minute))
	}
	_, n, sent, err := sweepDraftRun(t, health3694Stored("w1", "w2", "w3"), seed, draftRow)
	if err != nil || n != 1 {
		t.Fatalf("err %v writes %d: the sweep must send once, without draft_held", err, n)
	}
	if got := sentReason(t, sent); got != "unrecognized" {
		t.Fatalf("reason = %q", got)
	}
}

// cli#4619: a failed resend (draft_held read as unrecognized) is still the
// sweep's safe error: no server text, and the refusal is remembered.
func TestSweepFailedResendReturnsTheSafeError4619(t *testing.T) {
	_, n, _, err := sweepDraftRun(t, "ENUMOLD_RESEND_FAILS", func(d string, n time.Time) { seedDraft(d, n, 20*time.Minute) }, draftRow)
	if err == nil {
		t.Fatal("a failed resend was swallowed")
	}
	if n != 2 {
		t.Fatalf("writes = %d, want the refused batch and one resend, no more", n)
	}
	if !strings.Contains(err.Error(), "health sweep failed at") || strings.Contains(err.Error(), "SECRET-INTERNAL-DETAIL") {
		t.Fatalf("the error is not healthSafeError's: %v", err)
	}
}

// A batch that carries no draft_held has nothing to strip: a concealed refusal
// is the sweep's safe error after ONE write, and sets no refusal memo.
func TestSweepBatchWithoutDraftHeldIsNotResent4619(t *testing.T) {
	var dir string
	var at time.Time
	seed := func(d string, n time.Time) { dir, at = d, n }
	_, n, _, err := sweepDraftRun(t, "CONCEALED_ALWAYS", seed, health3694Row("Iris", "idle", "empty", ""))
	if err == nil || n != 1 {
		t.Fatalf("err %v, writes %d: want the safe error after one write", err, n)
	}
	if dir == "" || at.IsZero() {
		t.Fatal("the seed hook did not run: the check below would be vacuous")
	}
	// The control: a memo written at the sweep's clock IS seen by that check.
	(&delivery.DraftHolds{Dir: dir}).MarkUnsupported(at)
	if !(&delivery.DraftHolds{Dir: dir}).Unsupported(at) {
		t.Fatal("the check cannot see a memo")
	}
	if err := os.Remove(filepath.Join(dir, "draft-held-unsupported")); err != nil {
		t.Fatal(err)
	}
	if (&delivery.DraftHolds{Dir: dir}).Unsupported(at) {
		t.Fatal("a refusal of a batch with no draft_held was remembered as draft_held's")
	}
}
