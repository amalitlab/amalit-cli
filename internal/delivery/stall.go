package delivery

// Verify-then-wake (hadron-cli#3740): a stall or dark-worker alarm for a
// worker this host holds is checked against that worker's own terminal
// before anything is typed into it. Holger, 2026-12-08, on
// hadron-server#6057: "Most stall warnings are false positives, so the CLI
// first needs to investigate and verify that the worker is actually
// stalled. Then do the wake."
//
// The alarm still reaches the owner chain unchanged (cor:agt:050:19); this
// wake goes to the stalled worker itself, in addition. It is typed only
// into an empty, idle input (cor:agt:100:05): a draft is a hold, never
// cleared and resent. Every outcome is recorded once, on this host only,
// and nothing is ever typed twice for one alarm: a held or unconfirmed
// verdict is final for that alarm. A verdict holds codes and numbers only,
// never terminal text. Nothing here posts anywhere, and a NOT_STALLED
// verdict writes nothing to the worker's state on the server (it never
// clears an UNAVAILABLE mark, cor:agt:060:07, :11; cor:agt:070:04).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// StallVerdict is one closed verdict of a verify-then-wake check.
type StallVerdict string

const (
	// StallNotStalled: idle at an empty prompt, but the terminal showed
	// output within the window. Nothing is typed.
	StallNotStalled StallVerdict = "NOT_STALLED"
	// StallWoken: idle at an empty prompt past the window; the wake line
	// was typed and its submission confirmed.
	StallWoken StallVerdict = "WOKEN"
	// StallHeldBusy: a turn is in progress (team push exit 10).
	StallHeldBusy StallVerdict = "HELD_BUSY"
	// StallHeldUnknown: the terminal or its state could not be identified
	// (team push exit 11).
	StallHeldUnknown StallVerdict = "HELD_UNKNOWN"
	// StallHeldDraft: the input holds text. It is never cleared and resent
	// (team push's exit 9 path is never used).
	StallHeldDraft StallVerdict = "HELD_DRAFT"
	// StallHeldUnconfirmed: the line may have been typed, but its
	// submission was not proven (team push exit 12). Never retyped.
	StallHeldUnconfirmed StallVerdict = "HELD_UNCONFIRMED"
	// StallSkippedExempt: the worker is in the skip set (cor:agt:080:11's
	// never-due set, a PAUSED, HALTED or LEAVE_ALONE desired state, or the
	// App's pause). Nothing is read or typed.
	StallSkippedExempt StallVerdict = "SKIPPED_EXEMPT"
)

// stallSending is the record written just before the line is sent. A
// later pass that finds it reads it as HELD_UNCONFIRMED: the send may have
// happened, and nothing is ever typed twice.
const stallSending = "SENDING"

// StallWakeText is the one fixed line a verified stall wake types. It
// carries no message content. Proposed wording (hadron-cli#3740 item 3),
// for Holger to confirm.
const StallWakeText = TaskPrefix + " Your stall alarm was checked: you look idle. Continue your task or record progress."

// ErrStallUnconfirmed marks a check that failed after its SENDING record
// was written: the line may have been typed, so the check is never retried
// (cor:agt:050:19).
var ErrStallUnconfirmed = errors.New("the stall wake may have been sent and is unconfirmed")

// StallStanding re-reads whether a worker is in the skip set. A StallCheck
// that carries one has it read again inside the delivery lock, before the
// SENDING record (hadron-cli#3951).
type StallStanding interface {
	StallExempt(ctx context.Context, workerID string) (bool, error)
}

// StallReadTimeout bounds the standing read inside the delivery lock, and the host
// poller's reads before it (hadron-cli#3971): a server call that does not answer
// must not hold the lock or the worker's chain. The check then fails with no
// record and is tried again.
const StallReadTimeout = 30 * time.Second

// StallCheck is one alarm to verify against one worker this host holds.
type StallCheck struct {
	// ReadTimeout bounds the standing read inside the lock; zero is StallReadTimeout.
	ReadTimeout time.Duration
	// Standing, when set, is read again inside the lock (see StallStanding).
	Standing StallStanding
	// AlarmEventID is the alarm's event id: the record's key, so one
	// alarm is verified once however many wakes carry it.
	AlarmEventID string
	// Window is the App's hostAlarmWindowSeconds: a worker is stalled only
	// when its terminal has shown no output for longer.
	Window time.Duration
	// Exempt: the worker is in the skip set. Read by the caller.
	Exempt bool
}

// StallRecord is the host-side record of one verdict: codes and numbers
// only.
type StallRecord struct {
	WorkerID     string `json:"workerId"`
	AlarmEventID string `json:"alarmEventId"`
	Verdict      string `json:"verdict"`
	// IdleSeconds is how long the terminal had shown no output, when known.
	IdleSeconds int64     `json:"idleSeconds,omitempty"`
	At          time.Time `json:"at"`
}

// StallResult is what one check did. Repeat is set when the alarm had a
// record already: nothing was read or typed this time.
type StallResult struct {
	Verdict StallVerdict
	Repeat  bool
	// Terminal is the handle checked, "" when none was found.
	Terminal string
}

// StallRecords is the verdict store: one 0600 file per alarm under a 0700
// directory per worker, written by atomic rename, never sent anywhere.
type StallRecords struct {
	Dir string
}

// StallRecordsDir is where a host keeps its verdicts.
func StallRecordsDir(stateDir string) string {
	return filepath.Join(stateDir, "delivery", "stalls")
}

// Get is the record for an alarm, if any.
func (s *StallRecords) Get(workerID, alarmEventID string) (StallRecord, bool, error) {
	var rec StallRecord
	if err := checkWorkerID(workerID); err != nil {
		return rec, false, err
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, workerID, wakeRecordName(alarmEventID)))
	if errors.Is(err, fs.ErrNotExist) {
		return rec, false, nil
	}
	if err != nil {
		return rec, false, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, false, err
	}
	return rec, true, nil
}

// Put writes a record, replacing one for the same alarm.
func (s *StallRecords) Put(rec StallRecord) error {
	if err := checkWorkerID(rec.WorkerID); err != nil {
		return err
	}
	if rec.AlarmEventID == "" {
		return errors.New("a stall record needs its alarm event id")
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.Dir, rec.WorkerID), wakeRecordName(rec.AlarmEventID), data)
}

func writeAtomic(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stall-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

// VerifyStall checks r's terminal for the alarm in c and, only when the
// worker is idle at an empty prompt past the window, types StallWakeText
// once. Under the worker's delivery lock, so it never interleaves with a
// batch or wake typed into the same terminal.
func (d *Deliverer) VerifyStall(ctx context.Context, c StallCheck, r Recipient) (StallResult, error) {
	if d.StallRecords == nil {
		return StallResult{}, errors.New("no stall record store")
	}
	if c.AlarmEventID == "" {
		return StallResult{}, errors.New("a stall check needs its alarm event id")
	}
	var res StallResult
	var verr error
	err := WithWorkerLock(d.LockDir, r.WorkerID, func(stillOwner func() bool) error {
		res, verr = d.verifyStallLocked(ctx, c, r, stillOwner)
		return nil
	})
	if err != nil {
		// Locked by another delivery, or no lock: nothing read, nothing
		// recorded. The host poller tries the check again (hadron-cli#3951).
		return StallResult{}, err
	}
	if verr == nil && d.Emit != nil {
		d.Emit(Event{Time: d.Now().UTC(), Worker: r.Name, WorkerID: r.WorkerID, Span: "stall:" + c.AlarmEventID,
			Kind: stallEventKind(res), Reason: strings.ToLower(string(res.Verdict)), Terminal: res.Terminal, ResolvedBy: r.resolvedBy, Wake: true})
	}
	return res, verr
}

func stallEventKind(res StallResult) Kind {
	switch {
	case res.Repeat:
		return Skipped
	case res.Verdict == StallWoken:
		return Delivered
	case res.Verdict == StallNotStalled || res.Verdict == StallSkippedExempt:
		return Skipped
	}
	return Held
}

func (d *Deliverer) verifyStallLocked(ctx context.Context, c StallCheck, r Recipient, stillOwner func() bool) (StallResult, error) {
	prev, ok, err := d.StallRecords.Get(r.WorkerID, c.AlarmEventID)
	if err != nil {
		// Nothing can be proven untyped, so nothing is typed.
		return StallResult{}, err
	}
	if ok {
		v := StallVerdict(prev.Verdict)
		if prev.Verdict == stallSending {
			v = StallHeldUnconfirmed
		}
		return StallResult{Verdict: v, Repeat: true}, nil
	}
	record := func(v StallVerdict, idle time.Duration, terminal string) (StallResult, error) {
		rec := StallRecord{WorkerID: r.WorkerID, AlarmEventID: c.AlarmEventID, Verdict: string(v), At: d.Now().UTC()}
		if idle > 0 {
			rec.IdleSeconds = int64(idle / time.Second)
		}
		return StallResult{Verdict: v, Terminal: terminal}, d.StallRecords.Put(rec)
	}
	if c.Exempt {
		return record(StallSkippedExempt, 0, "")
	}
	if c.Window <= 0 {
		return StallResult{}, errors.New("a stall check needs the App's alarm window")
	}
	if ctx.Err() != nil {
		return StallResult{}, ctx.Err()
	}

	// Fresh evidence only: a remembered screen never decides a wake.
	var outcome Outcome
	l := line{
		text: StallWakeText,
		emit: func(o Outcome) Outcome { outcome = o; return o },
		hold: func(reason, terminal string) Outcome {
			outcome = Outcome{Kind: Held, Reason: reason, Terminal: terminal}
			return outcome
		},
	}
	term, sc, family, _, found := d.recipientTerminal(ctx, l, &r, &evidence{})
	if !found {
		return record(StallHeldUnknown, 0, outcome.Terminal)
	}
	if v, ok := stallScreenVerdict(sc, family, d.Now()); !ok {
		return record(v, 0, term.Handle)
	}
	last, ok := outputStamp(term.LastOutputAt)
	if !ok {
		// No proof of how long it has been quiet.
		return record(StallHeldUnknown, 0, term.Handle)
	}
	idle := d.Now().Sub(last)
	if idle <= c.Window {
		return record(StallNotStalled, max(idle, 0), term.Handle)
	}
	// The worker's standing is read again here, after the idle check and
	// before the SENDING record and the final screen read and listing: a
	// server call after those would reopen the gap in which a person can
	// start typing (cor:agt:100:05). A worker paused after THIS read can
	// still be woken; no order of reads closes that. A failed read types
	// nothing and records nothing, so the check can be tried again.
	if c.Standing != nil {
		bound := c.ReadTimeout
		if bound <= 0 {
			bound = StallReadTimeout
		}
		rctx, cancel := context.WithTimeout(ctx, bound)
		exempt, err := c.Standing.StallExempt(rctx, r.WorkerID)
		cancel()
		if err != nil {
			return StallResult{}, err
		}
		if exempt {
			return record(StallSkippedExempt, 0, "")
		}
	}
	if !stillOwner() || ctx.Err() != nil {
		return StallResult{}, errors.New("the delivery lock was lost before the wake was sent")
	}
	// Recorded before the send: if the process dies mid-send, the next
	// pass reads HELD_UNCONFIRMED and types nothing.
	if _, err := record(stallSending, idle, term.Handle); err != nil {
		return StallResult{}, err
	}
	// From here on a record that cannot be written leaves SENDING standing:
	// the attempt is unconfirmed and never tried again (hadron-cli#3951).
	recordSent := func(v StallVerdict, idle time.Duration, terminal string) (StallResult, error) {
		res, err := record(v, idle, terminal)
		if err != nil {
			err = fmt.Errorf("%w: %w", err, ErrStallUnconfirmed)
		}
		return res, err
	}
	// The terminal is listed and its screen read again at the send
	// boundary: the lock fences other deliveries, not a person or the agent,
	// so a draft, a new turn, or a burst of output that has already ended
	// can appear after the first read. The same terminal must still be
	// bound to the worker and hold an empty input at an idle prompt.
	ev := &evidence{seen: map[string]seenScreen{}}
	term2, sc2, family2, _, _ := d.recipientTerminal(ctx, l, &r, ev)
	// A terminal not found comes back as the zero value, which never has
	// the handle checked, so the one comparison covers both.
	// The process behind the handle must be the one first listed too: a
	// replacement between the first two listings would have the line typed
	// into a process this check never judged (hadron-cli#3951).
	if term2.Handle != term.Handle || term2.IncarnationID != term.IncarnationID {
		return recordSent(StallHeldUnknown, idle, term.Handle)
	}
	if v, ok := stallScreenVerdict(sc2, family2, d.Now()); !ok {
		return recordSent(v, idle, term.Handle)
	}
	// The activity stamp is then taken from a list made AFTER that screen
	// read, so output that ended during the read shows in it. That pass
	// reads no screen: every screen this check reads is judged, and none is
	// read after the stamp it sends on. It still runs every other recipient
	// check (binding, one agent only, a writable row) on the new list. Only
	// a change after this list is left, the one window no sequence of reads
	// closes without an atomic terminal operation. A change is a final hold;
	// the record already says nothing is typed twice.
	ev.noReads = true
	term3, _, _, _, _ := d.recipientTerminal(ctx, l, &r, ev)
	if term3.Handle != term.Handle || term3.IncarnationID != term2.IncarnationID {
		return recordSent(StallHeldUnknown, idle, term.Handle)
	}
	last3, ok3 := outputStamp(term3.LastOutputAt)
	if !ok3 {
		return recordSent(StallHeldUnknown, idle, term.Handle)
	}
	if idle3 := d.Now().Sub(last3); idle3 <= c.Window {
		return recordSent(StallNotStalled, max(idle3, 0), term.Handle)
	}
	if !stillOwner() || ctx.Err() != nil {
		// Nothing was typed, and SENDING stays: a later check reads it as
		// unconfirmed and types nothing, so this one is never retried.
		return StallResult{}, fmt.Errorf("the delivery lock was lost before the wake was sent: %w", ErrStallUnconfirmed)
	}
	fin := context.WithoutCancel(ctx)
	rc := d.Orca.Send(fin, term.Handle, StallWakeText, orcaterm.SendOptions{})
	d.forgetScreen(term.Handle)
	// Only a started turn proves the line was taken: an accepted send with
	// no turn, and an input that merely reads empty, may be a no-op, and is
	// never retried.
	if !rc.Accepted || !rc.TurnStarted {
		return recordSent(StallHeldUnconfirmed, idle, term.Handle)
	}
	return recordSent(StallWoken, idle, term.Handle)
}

// stallScreenVerdict judges one screen: ok is true only for an empty input
// at an idle prompt. Otherwise it names the hold: text in the input (a
// person's or an older line of ours) is never typed over or cleared
// (cor:agt:100:05), a turn in progress is busy, anything unreadable unknown.
func stallScreenVerdict(sc *orcaterm.Screen, family string, now time.Time) (StallVerdict, bool) {
	state, _ := orcaterm.ReadComposerAt(sc, family, now, OwnPrefixes...)
	switch state {
	case orcaterm.ComposerEmpty:
	case orcaterm.ComposerDraft, orcaterm.ComposerOwn:
		return StallHeldDraft, false
	default:
		return StallHeldUnknown, false
	}
	switch live, _ := orcaterm.IdleProofAt(sc, family, now); live {
	case orcaterm.Idle:
		return "", true
	case orcaterm.Busy:
		return StallHeldBusy, false
	}
	return StallHeldUnknown, false
}

// outputStamp reads Orca's lastOutputAt (milliseconds since the epoch, as
// its text). "" or anything else is no proof.
func outputStamp(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	ms, err := strconv.ParseFloat(s, 64)
	// NaN fails both bounds, so the test is written to pass only a finite
	// value in range: a comparison against NaN is always false.
	if err != nil || !(ms > 0 && ms <= 1e15) {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(ms)), true
}
