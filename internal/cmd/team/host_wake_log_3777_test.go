package team

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
)

// cli#3777: the host log names what each acknowledged wake's proof carried
// (ticker id and tick number k), so a tick that stays due can be told from a
// stale subscription.

const (
	logAckFailed = `{"errors":[{"message":"echo WAKE-PROOF-STEP-SECRET","extensions":{"code":"INTERNAL_SERVER_ERROR"}}],"data":null}`
	logUnchanged = `{"data":{"acknowledgeWakes":{"acknowledged":0,"unchanged":1}}}`
	logTaskOnly  = `{"kind":"TASK","ticker":null,"task":{"eventId":"ev1","chainIndex":2,"event":"ASSIGNED","id":"task1","title":"A title","handle":"AT0.1"}}`
)

// logTickReason is a TICK reason for tick 3 of a 600-second ticker.
func logTickReason(now time.Time) string {
	at := now.Add(-2 * time.Minute).Truncate(time.Second)
	return fmt.Sprintf(`{"kind":"TICK","ticker":{"id":"tk1","name":"Base tick","lastTickAt":%q,"anchorAt":%q,"cadenceSeconds":600},"task":null}`,
		at.Format(time.RFC3339), at.Add(-30*time.Minute).Format(time.RFC3339))
}

func logWakePage(now time.Time, channels string, reasons ...string) string {
	return fmt.Sprintf(`{"data":{"dueWakes":{"status":"OK","withheld":0,"dormant":[],
 "wakes":[{"proof":"WAKE-PROOF-STEP-SECRET","worker":{"id":"wkr1"},
  "deliverAfter":%q,"busyDeadline":%q,"channels":%s,"reasons":[%s]}],
 "pageInfo":{"hasNextPage":false,"endCursor":"w1"}}}}`,
		now.Add(-time.Minute).Format(time.RFC3339), now.Add(10*time.Minute).Format(time.RFC3339), channels, strings.Join(reasons, ","))
}

// wakeLogLines runs two poller steps and returns the wake's event lines.
func wakeLogLines(t *testing.T, bodies map[string][]string) []string {
	t.Helper()
	lines := []string{}
	runWakeStepLogged(t, stepIdle, bodies, func(e hostpoller.Event) {
		if !strings.HasPrefix(e.Detail, "Iris ") {
			return
		}
		line := e.Kind + ": " + e.Detail
		for _, leak := range []string{"SECRET", "Base tick", "A title"} {
			if strings.Contains(line, leak) {
				t.Errorf("log line carries %q: %s", leak, line)
			}
		}
		lines = append(lines, line)
	})
	return lines
}

func wantLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("log lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAnAcknowledgedTickWakeLogsItsTickerAndTickNumber3777(t *testing.T) {
	lines := wakeLogLines(t, map[string][]string{
		"DueWakes":         {logWakePage(time.Now().UTC(), "[]", logTickReason(time.Now().UTC())), stepNoWakes},
		"AcknowledgeWakes": {stepAcked},
	})
	wantLines(t, lines, "delivery-delivered: Iris wake:tick=1,task=0,mention=0 in term_iris, ack acknowledged: tick tk1 k=3")
}

func TestAnAcknowledgedWakeWithoutATickSaysSo3777(t *testing.T) {
	lines := wakeLogLines(t, map[string][]string{
		"DueWakes": {logWakePage(time.Now().UTC(), "[]", logTaskOnly,
			`{"kind":"STOP","ticker":null,"task":null,"stop":{"eventId":"st1","signalId":"sig1","level":"PAUSE","notice":"STOP","interrupt":false}}`), stepNoWakes},
		"AcknowledgeWakes": {stepAcked},
	})
	wantLines(t, lines, "delivery-delivered: Iris wake:tick=0,task=1,mention=0,stop=1 in term_iris, ack acknowledged: no tick, task ev1:2, stop st1")
}

// The reported line: a wake typed before, acknowledged again without typing.
func TestAReconciledWakeNamesWhatWasAlreadyTyped3777(t *testing.T) {
	now := time.Now().UTC()
	page := logWakePage(now, "[]", logTickReason(now), logTaskOnly)
	lines := wakeLogLines(t, map[string][]string{
		"DueWakes":         {page, page},
		"AcknowledgeWakes": {logAckFailed, logUnchanged},
	})
	wantLines(t, lines,
		"delivery-delivered: Iris wake:tick=1,task=1,mention=0 in term_iris, ack failed: tick tk1 k=3, task ev1:2",
		"delivery-reconciled: Iris wake:tick=1,task=1,mention=0, already typed, ack unchanged: tick tk1 k=3, task ev1:2")
}

func TestAFailedAckOnAReconcileNamesWhatItTried3777(t *testing.T) {
	now := time.Now().UTC()
	page := logWakePage(now, "[]", logTickReason(now))
	lines := wakeLogLines(t, map[string][]string{
		"DueWakes":         {page, page},
		"AcknowledgeWakes": {logAckFailed, logAckFailed},
	})
	wantLines(t, lines,
		"delivery-delivered: Iris wake:tick=1,task=0,mention=0 in term_iris, ack failed: tick tk1 k=3",
		"delivery-error: Iris wake:tick=1,task=0,mention=0, already typed, ack failed: tick tk1 k=3")
}

func TestAHeldAckNamesWhatItHolds3777(t *testing.T) {
	now := time.Now().UTC()
	page := logWakePage(now, `[{"channel":{"id":"ch1"}}]`, logTickReason(now))
	lines := wakeLogLines(t, map[string][]string{"DueWakes": {page, page}})
	wantLines(t, lines,
		"delivery-delivered: Iris wake:tick=1,task=0,mention=0 in term_iris, ack held: tick tk1 k=3",
		"delivery-deferred: Iris wake:tick=1,task=0,mention=0, already typed, ack held: tick tk1 k=3")
}

// A tick number is only said when the ticker's schedule gives it exactly.
func TestAnUnderivableTickNumberIsSaidNotGuessed3777(t *testing.T) {
	for name, ticker := range map[string]string{
		"no schedule":     `"lastTickAt":"2026-12-13T10:00:00Z"`,
		"off the cadence": `"lastTickAt":"2026-12-13T10:00:00Z","anchorAt":"2026-12-13T09:00:01Z","cadenceSeconds":600`,
		"zero cadence":    `"lastTickAt":"2026-12-13T10:00:00Z","anchorAt":"2026-12-13T09:00:00Z","cadenceSeconds":0`,
		"before anchor":   `"lastTickAt":"2026-12-13T10:00:00Z","anchorAt":"2026-12-13T11:00:00Z","cadenceSeconds":600`,
	} {
		t.Run(name, func(t *testing.T) {
			reason := `{"kind":"TICK","ticker":{"id":"tk1","name":"Base tick",` + ticker + `},"task":null}`
			lines := wakeLogLines(t, map[string][]string{
				"DueWakes":         {logWakePage(time.Now().UTC(), "[]", reason), stepNoWakes},
				"AcknowledgeWakes": {stepAcked},
			})
			wantLines(t, lines, "delivery-delivered: Iris wake:tick=1,task=0,mention=0 in term_iris, ack acknowledged: tick tk1 k=unknown (tick at 2026-12-13T10:00:00Z)")
		})
	}
}
