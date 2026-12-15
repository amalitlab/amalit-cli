package delivery

// hadron-cli#3740: verify-then-wake. The acceptance rows, at the
// deliverer: one check per alarm, typed only into an empty idle input past
// the window, every held outcome recorded once and never retried, nothing
// sent to the server, and no terminal text in a record.

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

const stallWindow = 10 * time.Minute

// quietFor stamps the terminal's last output d before now.
func (h *harness) quietFor(d time.Duration) {
	h.orca.terms[0].LastOutputAt = strconv.FormatInt(h.now.Add(-d).UnixMilli(), 10)
}

func (h *harness) verifyStall(alarm string, exempt bool) StallResult {
	h.t.Helper()
	res, err := h.d.VerifyStall(context.Background(), StallCheck{AlarmEventID: alarm, Window: stallWindow, Exempt: exempt}, h.r)
	if err != nil {
		h.t.Fatalf("VerifyStall: %v", err)
	}
	return res
}

func (h *harness) wantVerdict(res StallResult, want StallVerdict, repeat bool) {
	h.t.Helper()
	if res.Verdict != want || res.Repeat != repeat {
		h.t.Fatalf("result %+v, want %s (repeat %v)", res, want, repeat)
	}
}

func (h *harness) wantStallRecord(want StallVerdict) StallRecord {
	h.t.Helper()
	rec, ok, err := h.d.StallRecords.Get(workerID, "alarm-1")
	if err != nil || !ok || rec.Verdict != string(want) {
		h.t.Fatalf("record %+v (present %v, err %v), want %s", rec, ok, err, want)
	}
	return rec
}

// The verify path talks to no server: no ack, no hold report.
func (h *harness) wantNothingReported() {
	h.t.Helper()
	if len(h.server.acks) != 0 || len(h.server.holds) != 0 {
		h.t.Fatalf("server calls: acks %+v holds %+v", h.server.acks, h.server.holds)
	}
}

func TestStallRecentActivityIsNotStalled3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(2 * time.Minute)
	h.wantVerdict(h.verifyStall("alarm-1", false), StallNotStalled, false)
	h.wantNoSend()
	rec := h.wantStallRecord(StallNotStalled)
	if rec.IdleSeconds != 120 {
		t.Fatalf("idle seconds %d, want 120", rec.IdleSeconds)
	}
	h.wantNothingReported()
}

func TestStallIdlePastTheWindowIsWokenOnce3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(20 * time.Minute)
	h.wantVerdict(h.verifyStall("alarm-1", false), StallWoken, false)
	if len(h.orca.sends) != 1 || h.orca.sends[0].text != StallWakeText || h.orca.sends[0].opts != (orcaterm.SendOptions{}) {
		t.Fatalf("sends %+v, want exactly the stall line", h.orca.sends)
	}
	if rec := h.wantStallRecord(StallWoken); rec.IdleSeconds != 1200 {
		t.Fatalf("idle seconds %d, want 1200", rec.IdleSeconds)
	}
	// A second pass over the same alarm sends nothing.
	h.wantVerdict(h.verifyStall("alarm-1", false), StallWoken, true)
	if len(h.orca.sends) != 1 {
		t.Fatalf("retyped: %+v", h.orca.sends)
	}
	h.wantNothingReported()
}

func TestStallWakeTextIsOneFixedLine3740(t *testing.T) {
	if StallWakeText != "[hadron task] Your stall alarm was checked: you look idle. Continue your task or record progress." {
		t.Fatalf("wake text %q", StallWakeText)
	}
	if strings.ContainsAny(StallWakeText, "\n\r") || len(StallWakeText) > MaxWakeRunes {
		t.Fatal("the wake is one short line")
	}
}

func TestStallHeldOutcomesAreRecordedOnceNeverRetried3740(t *testing.T) {
	cases := []struct {
		name  string
		setup func(h *harness)
		want  StallVerdict
	}{
		{"busy", func(h *harness) { h.orca.screens["term_j"] = []*orcaterm.Screen{screen(claudeBusy)} }, StallHeldBusy},
		{"draft", func(h *harness) {
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen([]string{"⏺ Done.", rule, "❯ half a reply", rule, claudeHint})}
		}, StallHeldDraft},
		{"own leftover", func(h *harness) {
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen([]string{"⏺ Done.", rule, "❯ " + TaskPrefix + " assigned: x", rule, claudeHint})}
		}, StallHeldDraft},
		{"unreadable screen", func(h *harness) { h.orca.screens["term_j"] = nil }, StallHeldUnknown},
		{"no terminal", func(h *harness) { h.orca.terms = nil }, StallHeldUnknown},
		{"bound to another worker", func(h *harness) { h.bound[h.tree] = "w-other" }, StallHeldUnknown},
		{"no output stamp", func(h *harness) { h.orca.terms[0].LastOutputAt = "" }, StallHeldUnknown},
		{"send not accepted", func(h *harness) { h.orca.receipts = []orcaterm.Receipt{{Accepted: false}} }, StallHeldUnconfirmed},
		{"submission not proven", func(h *harness) {
			h.orca.receipts = []orcaterm.Receipt{{Accepted: true, TurnStarted: false}}
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen(claudeIdle), screen(claudeIdle), screen([]string{rule, "❯ " + StallWakeText, rule, claudeHint})}
		}, StallHeldUnconfirmed},
		// An empty input alone does not show the line was taken (BLIND F2).
		{"accepted without a started turn, input empty", func(h *harness) {
			h.orca.receipts = []orcaterm.Receipt{{Accepted: true, TurnStarted: false}}
		}, StallHeldUnconfirmed},
		// The screen changes between the first read and the send (BLIND F1,
		// LOCAL F1): re-read at the send boundary, nothing typed.
		{"a draft appears after the first read", func(h *harness) {
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen(claudeIdle), screen([]string{"⏺ Done.", rule, "❯ half a reply", rule, claudeHint})}
		}, StallHeldDraft},
		{"a turn starts after the first read", func(h *harness) {
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen(claudeIdle), screen(claudeBusy)}
		}, StallHeldBusy},
		{"our own leftover appears after the first read", func(h *harness) {
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen(claudeIdle), screen([]string{"⏺ Done.", rule, "❯ " + TaskPrefix + " assigned: x", rule, claudeHint})}
		}, StallHeldDraft},
		// A non-finite stamp is no proof of age (BLIND F3, LOCAL F2).
		{"a NaN output stamp", func(h *harness) { h.orca.terms[0].LastOutputAt = "NaN" }, StallHeldUnknown},
		{"an infinite output stamp", func(h *harness) { h.orca.terms[0].LastOutputAt = "+Inf" }, StallHeldUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			c.setup(h)
			h.wantVerdict(h.verifyStall("alarm-1", false), c.want, false)
			sends := len(h.orca.sends)
			if c.want != StallHeldUnconfirmed && sends != 0 {
				t.Fatalf("typed on %s: %+v", c.want, h.orca.sends)
			}
			for _, s := range h.orca.sends {
				if s.text != StallWakeText || s.opts.NoEnter || s.opts.EnterOnly {
					t.Fatalf("a draft is never cleared or resent: %+v", s)
				}
			}
			h.wantStallRecord(c.want)
			// Whatever the screen shows next, the alarm is never retried.
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen(claudeIdle)}
			h.orca.receipts = nil
			h.wantVerdict(h.verifyStall("alarm-1", false), c.want, true)
			if len(h.orca.sends) != sends {
				t.Fatalf("retried: %+v", h.orca.sends)
			}
			h.wantNothingReported()
		})
	}
}

func TestStallExemptWorkerIsSkippedUnread3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	h.wantVerdict(h.verifyStall("alarm-1", true), StallSkippedExempt, false)
	h.wantNoSend()
	if n := h.orca.reads["term_j"]; n != 0 {
		t.Fatalf("an exempt worker's screen was read %d time(s)", n)
	}
	h.wantStallRecord(StallSkippedExempt)
	h.wantNothingReported()
}

// A crash between the send and its verdict leaves SENDING: the next pass
// reads it as unconfirmed and types nothing.
func TestStallInterruptedSendIsNeverRetyped3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	if err := h.d.StallRecords.Put(StallRecord{WorkerID: workerID, AlarmEventID: "alarm-1", Verdict: stallSending, At: h.now}); err != nil {
		t.Fatal(err)
	}
	h.wantVerdict(h.verifyStall("alarm-1", false), StallHeldUnconfirmed, true)
	h.wantNoSend()
}

// Each alarm is its own check: a new alarm for the same worker is verified.
func TestStallANewAlarmIsCheckedAgain3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	h.wantVerdict(h.verifyStall("alarm-1", false), StallWoken, false)
	h.wantVerdict(h.verifyStall("alarm-2", false), StallWoken, false)
	if len(h.orca.sends) != 2 {
		t.Fatalf("sends %+v", h.orca.sends)
	}
}

// A record holds codes and numbers only: no screen text, no wake text.
func TestStallRecordHoldsNoTerminalText3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	h.orca.screens["term_j"] = []*orcaterm.Screen{screen([]string{"⏺ secret-output", rule, "❯ secret-draft", rule, claudeHint})}
	h.verifyStall("alarm-1", false)
	files, _ := filepath.Glob(filepath.Join(StallRecordsDir(h.state), workerID, "*.json"))
	if len(files) != 1 {
		t.Fatalf("records %v", files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if s := string(data); strings.Contains(s, "secret") || strings.Contains(s, "stall alarm was checked") {
		t.Fatalf("record carries text: %s", s)
	}
	if fi, _ := os.Stat(files[0]); fi.Mode().Perm() != 0o600 {
		t.Fatalf("record mode %v", fi.Mode().Perm())
	}
}

func TestOutputStamp3740(t *testing.T) {
	at := time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC)
	for in, ok := range map[string]bool{strconv.FormatInt(at.UnixMilli(), 10): true, "1765177200000.5": true, "": false, "soon": false, "-5": false, "0": false,
		"NaN": false, "nan": false, "Inf": false, "+Inf": false, "-Inf": false, "1e400": false, "1e15": true, "1.0000001e15": false} {
		if _, got := outputStamp(in); got != ok {
			t.Fatalf("outputStamp(%q) ok %v, want %v", in, got, ok)
		}
	}
}

// The SENDING record is on disk before the line goes out, so a process that
// dies mid-send leaves a record the next pass will not retype over.
func TestStallIsRecordedBeforeItIsSent3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	var atSend string
	h.orca.onSend = func() {
		rec, ok, err := h.d.StallRecords.Get(workerID, "alarm-1")
		if err == nil && ok {
			atSend = rec.Verdict
		}
	}
	h.wantVerdict(h.verifyStall("alarm-1", false), StallWoken, false)
	if atSend != stallSending {
		t.Fatalf("record at send time %q, want %s", atSend, stallSending)
	}
}

// The delivery lock lost after the observation: nothing is sent (LOCAL F3).
// Lost before the record, nothing is written; lost after the re-read, the
// SENDING record stands and the line is not typed.
func TestStallLockLostBeforeTheSendTypesNothing3740(t *testing.T) {
	for name, c := range map[string]struct {
		okAfter    int
		wantRecord bool
	}{
		"before the record": {0, false},
		"after the re-read": {1, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			calls := 0
			owner := func() bool { calls++; return calls <= c.okAfter }
			_, err := h.d.verifyStallLocked(context.Background(), StallCheck{AlarmEventID: "alarm-1", Window: stallWindow}, h.r, owner)
			if err == nil {
				t.Fatal("want the lost-lock error")
			}
			h.wantNoSend()
			rec, ok, gerr := h.d.StallRecords.Get(workerID, "alarm-1")
			if gerr != nil || ok != c.wantRecord || (ok && rec.Verdict != stallSending) {
				t.Fatalf("record %+v present %v err %v, want present=%v as SENDING", rec, ok, gerr, c.wantRecord)
			}
		})
	}
}

// Activity that began and ended after the first listing: the idle age is
// taken again at the send boundary (LOCAL delta F1). The screen alone, idle
// and empty, would have sent the line.
func TestStallRecentActivityAtTheSendBoundaryIsNotStalled3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	reads := 0
	h.orca.onRead = func() {
		reads++
		if reads == 1 {
			h.quietFor(30 * time.Second)
		}
	}
	h.wantVerdict(h.verifyStall("alarm-1", false), StallNotStalled, false)
	h.wantNoSend()
	h.wantStallRecord(StallNotStalled)
}

// The terminal behind the worker changed between the two listings, or its
// stamp went missing: nothing typed.
func TestStallTerminalChangedAtTheSendBoundaryTypesNothing3740(t *testing.T) {
	for name, change := range map[string]func(h *harness){
		"another handle": func(h *harness) {
			h.orca.screens["term_other"] = []*orcaterm.Screen{screen(claudeIdle)}
			h.orca.terms[0].Handle = "term_other"
		},
		"terminal gone": func(h *harness) { h.orca.terms = nil },
		"stamp gone":    func(h *harness) { h.orca.terms[0].LastOutputAt = "" },
		"stamp NaN":     func(h *harness) { h.orca.terms[0].LastOutputAt = "NaN" },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			reads := 0
			h.orca.onRead = func() {
				reads++
				if reads == 1 {
					change(h)
				}
			}
			h.wantVerdict(h.verifyStall("alarm-1", false), StallHeldUnknown, false)
			h.wantNoSend()
		})
	}
}

// Activity that lands during the final screen read, after that read's own
// listing (LOCAL delta F1 at e5ca11b3): the stamp is taken from a listing made
// after the screen, so the screen and the age describe the same quiet interval.
func TestStallActivityDuringTheFinalScreenReadIsNotStalled3740(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	reads := 0
	h.orca.onRead = func() {
		reads++
		if reads == 2 { // the screen read of the send-boundary check
			h.quietFor(5 * time.Second)
		}
	}
	h.wantVerdict(h.verifyStall("alarm-1", false), StallNotStalled, false)
	h.wantNoSend()
}

// The terminal changes, or its stamp turns unusable, between the final
// screen read and the last listing: nothing typed.
func TestStallTerminalChangedAfterTheFinalScreenReadTypesNothing3740(t *testing.T) {
	for name, change := range map[string]func(h *harness){
		"terminal gone":    func(h *harness) { h.orca.terms = nil },
		"disconnected":     func(h *harness) { h.orca.terms[0].Connected = false },
		"not writable":     func(h *harness) { h.orca.terms[0].Writable = false },
		"another process":  func(h *harness) { h.orca.terms[0].IncarnationID = "other" },
		"another worktree": func(h *harness) { h.orca.terms[0].WorktreePath = "/elsewhere" },
		"another handle": func(h *harness) {
			h.orca.screens["term_other"] = []*orcaterm.Screen{screen(claudeIdle)}
			h.orca.terms[0].Handle = "term_other"
		},
		"stamp gone": func(h *harness) { h.orca.terms[0].LastOutputAt = "" },
		"stamp NaN":  func(h *harness) { h.orca.terms[0].LastOutputAt = "NaN" },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			reads := 0
			h.orca.onRead = func() {
				reads++
				if reads == 2 {
					change(h)
				}
			}
			h.wantVerdict(h.verifyStall("alarm-1", false), StallHeldUnknown, false)
			h.wantNoSend()
		})
	}
}

// Whatever a screen read is, the send is judged on an activity stamp listed
// after it: output that lands during any read this check makes holds the line
// (QA and LOCAL delta at f63b031b: a third read followed the stamp it was sent
// on, so a turn or a draft seen there was typed over).
func TestStallNoScreenReadFollowsTheSendingStamp3740(t *testing.T) {
	for n := 1; n <= 4; n++ {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			reads := 0
			h.orca.onRead = func() {
				reads++
				if reads == n {
					h.quietFor(5 * time.Second)
				}
			}
			res := h.verifyStall("alarm-1", false)
			if reads >= n && (res.Verdict == StallWoken || len(h.orca.sends) != 0) {
				t.Fatalf("typed over activity during screen read %d: %+v", n, res)
			}
		})
	}
}

// Who the terminal belongs to is checked again on the last listing, not only
// its row (LOCAL delta F1 at 20720dd0): a rebound worktree, or a second agent
// in it, holds. A terminal whose screen this check never read holds too.
func TestStallRecipientChangedAtTheLastListingTypesNothing3740(t *testing.T) {
	second := func(h *harness, identity *string) {
		other := h.orca.terms[0]
		other.Handle, other.AgentIdentity = "term_two", identity
		h.orca.terms = append(append([]orcaterm.Terminal{}, h.orca.terms...), other)
		h.orca.screens["term_two"] = []*orcaterm.Screen{screen(claudeIdle)}
	}
	claude := "claude"
	for name, change := range map[string]func(h *harness){
		"the worktree is bound to another worker": func(h *harness) { h.bound[h.tree] = "w-other" },
		"a second agent appears":                  func(h *harness) { second(h, &claude) },
		"a terminal never read appears":           func(h *harness) { second(h, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			lists := 0
			h.orca.onList = func() {
				lists++
				if lists == 3 {
					change(h)
				}
			}
			h.wantVerdict(h.verifyStall("alarm-1", false), StallHeldUnknown, false)
			h.wantNoSend()
			if lists != 3 {
				t.Fatalf("listed %d times", lists)
			}
		})
	}
}

// A shell the check already read, replaced under the same handle by a new
// process before the last listing, is not judged from the screen of the old one
// (LOCAL and BLIND delta F1 at 4714bed4).
func TestStallReplacedTerminalIsNotJudgedFromItsOldScreen3740(t *testing.T) {
	claude := "claude"
	for name, change := range map[string]func(*orcaterm.Terminal){
		"another process":                  func(t *orcaterm.Terminal) { t.IncarnationID = "pid-2" },
		"an agent identity appears":        func(t *orcaterm.Terminal) { t.AgentIdentity = &claude },
		"another process and an agent too": func(t *orcaterm.Terminal) { t.IncarnationID, t.AgentIdentity = "pid-2", &claude },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			h.orca.terms = append(h.orca.terms, orcaterm.Terminal{Handle: "term_sh", WorktreePath: h.tree, Connected: true, Writable: true, IncarnationID: "pid-1"})
			h.orca.screens["term_sh"] = []*orcaterm.Screen{screen([]string{"orca$ "})}
			lists := 0
			h.orca.onList = func() {
				lists++
				if lists == 3 {
					terms := append([]orcaterm.Terminal{}, h.orca.terms...)
					change(&terms[1])
					h.orca.terms = terms
				}
			}
			h.wantVerdict(h.verifyStall("alarm-1", false), StallHeldUnknown, false)
			h.wantNoSend()
		})
	}
}

// A terminal row with no process id cannot show that it is the process whose
// screen was read, so the last pass holds (LOCAL delta F1 at 48189725), as
// `orca reset` does with the same field.
func TestStallTerminalWithoutAProcessIDHolds3740(t *testing.T) {
	for name, setup := range map[string]func(h *harness){
		"the recipient": func(h *harness) { h.orca.terms[0].IncarnationID = "" },
		"another terminal read earlier": func(h *harness) {
			h.orca.terms = append(h.orca.terms, orcaterm.Terminal{Handle: "term_sh", WorktreePath: h.tree, Connected: true, Writable: true})
			h.orca.screens["term_sh"] = []*orcaterm.Screen{screen([]string{"orca$ "})}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			setup(h)
			h.wantVerdict(h.verifyStall("alarm-1", false), StallHeldUnknown, false)
			h.wantNoSend()
		})
	}
}
