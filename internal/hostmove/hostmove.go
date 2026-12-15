// Package hostmove is the order rule of `team host move` (hadron-cli#3784): a
// worker with an open session moves to another host and resumes that same
// session there.
//
// The two halves run on two machines. Source runs on the host the worker
// leaves: it is the only place its agent can be stopped without ending the
// session, and the only place the stop can be observed. It ends by issuing a
// Receipt, which only exists once a census found no agent left. Target runs on
// the host the worker moves to and launches nothing without that receipt, so
// step 4 cannot run before step 3 (the source must stop before the target
// resumes, or two agents drive one session).
//
// Either source half holds the worker before it assigns the target, so no host
// relaunches it while the source agent may still run (hadron-cli#3826). A source
// with a host.yaml then unassigns, stops the agent and releases the hold.
//
// A source that takes its workers from the platform is refused its report once
// it is unassigned (hadron-cli#3790). There the source half never unassigns: it
// stops the agent and keeps reporting, and the target half unassigns only after
// one of those reports, and releases the hold.
//
// It adds no host operation type and never calls worker.start or worker.end
// (cor:agt:070:03, cor:agt:020:03).
package hostmove

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Kind says what sort of refusal an Error is, so the command picks its exit code.
type Kind int

const (
	// Usage: the command was run or given something wrong.
	Usage Kind = iota + 1
	// NotHere: this machine does not hold what the half needs.
	NotHere
	// Conflict: the platform or the host is not in a state the move can act on.
	Conflict
)

// Error is a refusal of this package's own.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func refuse(k Kind, msg string) error { return &Error{Kind: k, Msg: msg} }

// ReceiptVersion is the Receipt of a source that was unassigned by its own run;
// ReceiptVersionHeld of one still assigned, which the target run unassigns
// (hadron-cli#3790). A CLI that knows only the first refuses the second.
const (
	ReceiptVersion     = 1
	ReceiptVersionHeld = 2
)

// Receipt is what the source run hands the target run: which session was left
// agentless on which host. It carries ids and name tokens only.
type Receipt struct {
	Version   int    `json:"version"`
	AppID     string `json:"appId"`
	WorkerID  string `json:"workerId"`
	SessionID string `json:"sessionId"`
	From      string `json:"from"`
	To        string `json:"to"`
	StoppedAt string `json:"stoppedAt"`
	// SourceAssigned: the source is still assigned and reporting.
	SourceAssigned bool `json:"sourceAssigned,omitempty"`
}

// Move names one move.
type Move struct {
	AppID    string
	WorkerID string
	From     string
	To       string
}

// Binding is what a worktree's session binding says.
type Binding struct {
	Dir       string
	WorkerID  string
	SessionID string
}

// Session is the server's view of a worker session.
type Session struct {
	WorkerID string
	Ended    bool
	Live     bool
}

// SourceDeps is what the source half reads and does.
type SourceDeps struct {
	// Binding is the worker's worktree binding on this machine.
	Binding func(context.Context) (Binding, error)
	Session func(ctx context.Context, sessionID string) (Session, error)
	// CallerInside reports whether this very command runs under an agent in dir.
	CallerInside func(ctx context.Context, dir string) (bool, error)
	// Preflight refuses, before any write, a move that could not finish.
	Preflight func(context.Context) error
	// Confirm asks the person, once nothing is known that would refuse.
	Confirm        func(context.Context) error
	CreateWorktree func(context.Context) error
	// Assign puts the worker on the target; Unassign then takes it off the
	// source. In that order a failure between them leaves the source assigned,
	// so the same run can be made again.
	Assign   func(context.Context) error
	Unassign func(context.Context) error
	// Placed returns once the target host registers the worker after Assign,
	// with its worktree there (hadron-cli#3903). Under a server-held setup a
	// host registers only what it is assigned, and only from its next
	// check-in, so a target that did not have the worker before the run
	// can be waited for only after the assignment. A failure is undone like
	// a failed Assign. Nil, or a nil return at once, when the preflight
	// already found the worker registered there.
	Placed func(context.Context) error
	// SourceStillRuns reports whether the source host's desired state still
	// has the platform running the worker there.
	SourceStillRuns func(context.Context) (bool, error)
	// SourceReports returns once the source host has sent a new terminal
	// report for the worker. It is asked after the unassign: a host that stops
	// reporting then could never show the target that its agent is gone.
	SourceReports func(context.Context) error
	// WaitIdle returns once the source agent is proven idle, or errs.
	WaitIdle func(ctx context.Context, dir string) error
	Stop     func(ctx context.Context, dir string) error
	// Census counts the agents in dir; an incomplete read is an error.
	Census func(ctx context.Context, dir string) (int, error)
	Now    func() string
	// Rerun says how to finish a run that failed after the unassign, where the
	// source worktree can no longer be read from the assignment.
	Rerun func() string
	// Hold keeps the platform from relaunching the worker on any host; release
	// undoes only what this command set.
	Hold func(ctx context.Context, sessionID string) (release func(context.Context) error, err error)
	// UnassignTarget undoes Assign when nothing was stopped, before release.
	UnassignTarget func(context.Context) error
	// TargetWasAssigned: the target had the worker before this run. Then
	// there is nothing of this run's to undo, and the hold stays with it.
	TargetWasAssigned func() bool
	// StaysAssigned is set for a source that must stay assigned
	// (hadron-cli#3790). The hold then lasts until the target run releases it,
	// and Unassign and SourceReports are not used.
	StaysAssigned bool
	// ReleaseFailed reports a hold that could not be released after the agent
	// was stopped. The move is done, so the receipt is still issued.
	ReleaseFailed func(error)
}

// Report is the worker's one stored terminal report: whichever host sent the
// last one. Times are RFC 3339; CheckedAt is the reporting host's clock and
// ReportedAt the server's.
type Report struct {
	Host, Status, Reason, CheckedAt, ReportedAt string
}

// TargetDeps is what the target half reads and does.
type TargetDeps struct {
	// Here refuses when this machine is not registered as the target host.
	Here func(context.Context) error
	// Lock holds every other move run out of the target worktree until
	// release, and refuses when one holds it.
	Lock func(context.Context) (release func(), err error)
	// Prepare builds the launch, so one that cannot be built writes nothing.
	Prepare func(ctx context.Context, dir string) error
	Session func(ctx context.Context, sessionID string) (Session, error)
	// Assigned reports whether the App's record puts the worker on host.
	Assigned func(ctx context.Context, host string) (bool, error)
	// Worktree is the worker's worktree on this machine, and its binding if
	// one is written there (nil for none).
	Worktree func(context.Context) (dir string, bound *Binding, err error)
	Census   func(ctx context.Context, dir string) (int, error)
	// ResumeClaim writes a resume claim for a session no longer live.
	Confirm     func(context.Context) error
	ResumeClaim func(ctx context.Context, sessionID string) error
	Launch      func(ctx context.Context, dir string) error
	// Report reads the worker's stored terminal report, nil for none; Wait
	// pauses between two reads and errs when the wait is used up.
	Report func(context.Context) (*Report, error)
	Wait   func(context.Context) error
	// AwaitBinding returns once dir is bound to the session, or errs.
	AwaitBinding func(ctx context.Context, dir, sessionID string) error
	// BindingAdvice says how to clear a binding an earlier move left in dir.
	BindingAdvice func(dir string) string

	// The rest is for a receipt with SourceAssigned (hadron-cli#3790).

	// Held reports whether the worker is still held, so the source starts no
	// agent for it.
	Held func(context.Context) (bool, error)
	// SaveProof records on this machine that the source's report was accepted,
	// before the unassign that ends its reports; Proven reads it back.
	SaveProof   func(context.Context, Receipt) error
	Proven      func(context.Context, Receipt) (bool, error)
	ForgetProof func()
	// Unassign takes the worker off the source; Release then clears the hold
	// the source run set, and no other.
	Unassign func(context.Context) error
	Release  func(ctx context.Context, sessionID string) error
	// Unbind removes the binding an earlier move left in dir, if it still
	// names this worker and session.
	Unbind func(ctx context.Context, dir, sessionID string) error
}

// Result is what the target half did.
type Result struct {
	SessionID string
	Dir       string
	// Launched is false when the worktree was already bound to the session.
	Launched bool
}

// AgentPresent reports whether a terminal status shows an agent, as the
// server's AGENT_PRESENT_STATUSES does.
func AgentPresent(status string) bool {
	return status == "busy" || status == "idle" || status == "locked"
}

func agentAbsent(r Report) bool {
	return r.Status == "dark" && (r.Reason == "no_terminal" || r.Reason == "bare_shell" || r.Reason == "no_agent")
}

// sourceQuiet is the half of the order rule the target cannot see for itself:
// the source host must say, after this run began, that no agent runs there.
func sourceQuiet(ctx context.Context, m Move, r Receipt, d TargetDeps) error {
	stopped, err := time.Parse(time.RFC3339, r.StoppedAt)
	if err != nil {
		return refuse(Usage, "the receipt's stop time is not a time")
	}
	got, err := NextReport(ctx, m.From, d.Report, d.Wait, func(rep Report) bool {
		if AgentPresent(rep.Status) {
			return true
		}
		checked, err := time.Parse(time.RFC3339, rep.CheckedAt)
		return err == nil && agentAbsent(rep) && !checked.Before(stopped)
	})
	if err != nil {
		var none *Error
		if r.SourceAssigned && errors.As(err, &none) {
			return refuse(Conflict, "no report from the source host arrived in time, so nothing was changed: the source step reports until this run takes over, so check that it is still running, or run it again")
		}
		return err
	}
	if AgentPresent(got.Status) {
		return refuse(Conflict, "an agent runs on the source host again, so the target must not resume: run the source step again")
	}
	return nil
}

// NextReport waits for a report sent by host, stored after this call began,
// that accept takes. A report already stored says nothing about now.
func NextReport(ctx context.Context, host string, read func(context.Context) (*Report, error), wait func(context.Context) error, accept func(Report) bool) (Report, error) {
	first, err := read(ctx)
	if err != nil {
		return Report{}, err
	}
	var stored time.Time
	if first != nil {
		if stored, err = time.Parse(time.RFC3339, first.ReportedAt); err != nil {
			return Report{}, refuse(Conflict, "the worker's stored terminal report has no readable time")
		}
	}
	for {
		if err := wait(ctx); err != nil {
			return Report{}, refuse(Conflict, "no report from the source host saying what runs there arrived in time: check that its health sweep runs (`hadron team host sweep status`) and that its host.yaml still lists the worker")
		}
		r, err := read(ctx)
		if err != nil {
			return Report{}, err
		}
		if r == nil || r.Host != host {
			continue
		}
		if at, err := time.Parse(time.RFC3339, r.ReportedAt); err == nil && at.After(stored) && accept(*r) {
			return *r, nil
		}
	}
}

// Source runs steps 1 to 3 on the host the worker leaves. A move that is known
// not to finish, a busy agent among them, is refused before the first write. A
// failure after a write leaves what was done in place and issues no receipt;
// every write is safe to repeat, so the remedy is to run the command again
// (with d.Rerun's addition once the source is unassigned).
func Source(ctx context.Context, m Move, d SourceDeps) (Receipt, error) {
	var none Receipt
	b, err := d.Binding(ctx)
	if err != nil {
		return none, err
	}
	// The binding is what proves this is the host the worker leaves: a census
	// that finds no agent on some other machine would prove nothing.
	if b.WorkerID != m.WorkerID || b.SessionID == "" {
		return none, refuse(NotHere, "the worktree here is not bound to this worker's session, so this is not the host it runs on (or name its worktree)")
	}
	if err := openSession(ctx, d.Session, m, b.SessionID); err != nil {
		return none, err
	}
	inside, err := d.CallerInside(ctx, b.Dir)
	if err != nil {
		return none, err
	}
	if inside {
		return none, refuse(Usage, "this command runs inside the agent it would stop; run it from a shell outside that worktree")
	}
	for _, step := range []func(context.Context) error{d.Preflight, d.Confirm} {
		if err := step(ctx); err != nil {
			return none, err
		}
	}
	// Proven idle before anything is written, and again before the stop.
	if err := d.WaitIdle(ctx, b.Dir); err != nil {
		return none, err
	}
	if err := d.CreateWorktree(ctx); err != nil {
		return none, err
	}
	r := Receipt{Version: ReceiptVersion, AppID: m.AppID, WorkerID: m.WorkerID, SessionID: b.SessionID, From: m.From, To: m.To}
	// The hold comes before the assign: a target that kept a binding from an
	// earlier move would otherwise relaunch the worker as soon as it is
	// assigned, beside the agent still running here (hadron-cli#3826).
	release, err := d.Hold(ctx, b.SessionID)
	if err != nil {
		return none, err
	}
	if d.StaysAssigned {
		if err := holdAndStop(ctx, b, d, release); err != nil {
			return none, err
		}
		r.Version, r.SourceAssigned = ReceiptVersionHeld, true
	} else {
		if err := unassignAndStop(ctx, b, d, release); err != nil {
			return none, err
		}
	}
	r.StoppedAt = d.Now()
	return r, nil
}

// ErrTargetRemoved and ErrNoAssignmentLeft are Assign's answers when the
// target's assignment from before this run has since been removed: the first
// with the source still assigned, the second when that is not confirmed.
var (
	ErrTargetRemoved    = errors.New("the target's assignment was removed while this run was under way")
	ErrNoAssignmentLeft = errors.New("the target's assignment was removed while this run was under way, and the source has no assignment confirmed")
)

// unassignAndStop moves the assignment of a held source and stops its agent,
// then releases the hold: with the source unassigned and its agent gone nothing
// is left to hold back. A failure after the assign keeps the hold, because the
// agent may still run and the target is assigned.
func unassignAndStop(ctx context.Context, b Binding, d SourceDeps, release func(context.Context) error) error {
	if err := assignPlaced(ctx, d); err != nil {
		return undoAssign(ctx, d, release, err)
	}
	if err := d.Unassign(ctx); err != nil {
		return err
	}
	if err := stopSource(ctx, b.Dir, d); err != nil {
		if d.Rerun != nil {
			err = fmt.Errorf("%w; %s", err, d.Rerun())
		}
		return err
	}
	// The run's own context may have ended since the stop.
	if err := release(context.WithoutCancel(ctx)); err != nil {
		d.ReleaseFailed(err)
	}
	return nil
}

// assignPlaced assigns the target and waits until it has taken the worker up.
func assignPlaced(ctx context.Context, d SourceDeps) error {
	if err := d.Assign(ctx); err != nil {
		return err
	}
	if d.Placed == nil {
		return nil
	}
	return d.Placed(ctx)
}

// undoAssign takes the target's assignment off again and releases the hold,
// for a run that has changed nothing else: with the agent untouched both would
// only strand the worker. In that order, for the reason the hold came first.
func undoAssign(ctx context.Context, d SourceDeps, release func(context.Context) error, cause error) error {
	// With the worker back to the source alone, nothing else can relaunch it,
	// so the hold has nothing to hold back.
	if errors.Is(cause, ErrTargetRemoved) {
		return errors.Join(cause, release(context.WithoutCancel(ctx)))
	}
	// With neither, only the hold keeps the next assignment from launching a
	// second agent beside one that may still run on the source.
	if errors.Is(cause, ErrNoAssignmentLeft) {
		return cause
	}
	if d.TargetWasAssigned != nil && d.TargetWasAssigned() {
		return errors.Join(cause, refuse(Conflict, "the target had the worker before this run, so its assignment and the hold were left"))
	}
	// The run's own context may be what ended it.
	undo := context.WithoutCancel(ctx)
	if err := d.UnassignTarget(undo); err != nil {
		return errors.Join(cause, err, refuse(Conflict, "the target's assignment could not be removed, so the worker stays marked leave-alone and neither host relaunches it: run this again"))
	}
	return errors.Join(cause, release(undo))
}

// holdAndStop assigns the target and stops the agent on a held source that
// stays assigned. A failure before the stop is undone; after it the assignment
// and the hold both stay.
func holdAndStop(ctx context.Context, b Binding, d SourceDeps, release func(context.Context) error) error {
	untouched := func() error {
		if err := assignPlaced(ctx, d); err != nil {
			return err
		}
		runs, err := d.SourceStillRuns(ctx)
		if err != nil {
			return err
		}
		if runs {
			return refuse(Conflict, "the platform still has the source host running this worker despite the hold, so its relaunch could bring the agent back; nothing was stopped")
		}
		return d.WaitIdle(ctx, b.Dir)
	}
	if err := untouched(); err != nil {
		return undoAssign(ctx, d, release, err)
	}
	return stopAndCensus(ctx, b.Dir, d)
}

// stopSource stops the unassigned source agent and proves it gone.
func stopSource(ctx context.Context, dir string, d SourceDeps) error {
	// The unassign is what keeps the source from bringing the agent back, so it
	// is read back before anything is stopped.
	runs, err := d.SourceStillRuns(ctx)
	if err != nil {
		return err
	}
	if runs {
		return refuse(Conflict, "the platform still has the source host running this worker after the unassign, so its relaunch could bring the agent back; nothing was stopped")
	}
	if err := d.SourceReports(ctx); err != nil {
		return fmt.Errorf("%w; nothing was stopped", err)
	}
	if err := d.WaitIdle(ctx, dir); err != nil {
		return err
	}
	return stopAndCensus(ctx, dir, d)
}

// stopAndCensus stops the source agent, which the caller has just proven idle.
func stopAndCensus(ctx context.Context, dir string, d SourceDeps) error {
	stopErr := d.Stop(ctx, dir)
	// The census decides, not the stop's own report.
	n, err := d.Census(ctx, dir)
	if err != nil {
		return errors.Join(stopErr, err)
	}
	if n != 0 {
		return errors.Join(stopErr, refuse(Conflict, "an agent still runs in the source worktree, so the target must not resume"))
	}
	return nil
}

// stillEmpty refuses a target worktree that gained a binding or an agent. stale
// is the binding an earlier move left, already known to be there.
func stillEmpty(ctx context.Context, d TargetDeps, stale *Binding) error {
	dir, bound, err := d.Worktree(ctx)
	if err != nil {
		return err
	}
	n, err := d.Census(ctx, dir)
	if err != nil {
		return err
	}
	left := bound != nil && stale != nil && bound.WorkerID == stale.WorkerID && bound.SessionID == stale.SessionID
	if (bound != nil && !left) || n != 0 {
		return refuse(Conflict, "a binding or an agent appeared in the target worktree while this run waited, so nothing was launched: run this again")
	}
	return nil
}

// Target runs step 4 on the host the worker moves to.
func Target(ctx context.Context, m Move, r Receipt, d TargetDeps) (Result, error) {
	var none Result
	version := ReceiptVersion
	if r.SourceAssigned {
		version = ReceiptVersionHeld
	}
	if r.Version != version || r.AppID != m.AppID || r.WorkerID != m.WorkerID || r.From != m.From || r.To != m.To || r.SessionID == "" || r.StoppedAt == "" {
		return none, refuse(Usage, "the receipt is not the source run's receipt for this App, worker, --from and --to")
	}
	if err := d.Here(ctx); err != nil {
		return none, err
	}
	if err := openSession(ctx, d.Session, m, r.SessionID); err != nil {
		return none, err
	}
	// A receipt outlives its move. If the worker was since put back on the
	// source, an agent may run there again.
	back, err := d.Assigned(ctx, m.From)
	if err != nil {
		return none, err
	}
	if back && !r.SourceAssigned {
		return none, refuse(Conflict, "the worker is still assigned to the source host (or was put back): run the source step again")
	}
	here, err := d.Assigned(ctx, m.To)
	if err != nil {
		return none, err
	}
	if !here {
		return none, refuse(Conflict, "the worker is not assigned to the target host: run the source step again")
	}
	// Two runs that both saw an empty worktree would launch two agents, so
	// everything from the binding read to the new binding is one run's alone.
	release, err := d.Lock(ctx)
	if err != nil {
		return none, err
	}
	defer release()
	dir, bound, err := d.Worktree(ctx)
	if err != nil {
		return none, err
	}
	// stale is a binding of this session with no agent behind it, which a
	// move back onto a host the worker once left finds there.
	var stale *Binding
	if bound != nil {
		if bound.WorkerID != m.WorkerID || bound.SessionID != r.SessionID {
			return none, refuse(Conflict, "the target worktree is bound to another worker or session")
		}
		n, err := d.Census(ctx, dir)
		if err != nil {
			return none, err
		}
		if n != 0 {
			if r.SourceAssigned {
				if back {
					return none, refuse(Conflict, "an agent runs in the target worktree while the worker is still assigned to the source host: check both hosts before anything else")
				}
				if err := d.Release(ctx, r.SessionID); err != nil {
					return none, err
				}
				d.ForgetProof()
			}
			return Result{SessionID: r.SessionID, Dir: dir}, nil
		}
		replace := r.SourceAssigned && back
		if r.SourceAssigned && !back {
			if replace, err = d.Proven(ctx, r); err != nil {
				return none, err
			}
		}
		if !replace {
			msg := "the target worktree is bound to this session but no agent runs in it: start one there (`team host run` relaunches it in APPLY sweep mode)"
			if !r.SourceAssigned && d.BindingAdvice != nil {
				msg += d.BindingAdvice(dir)
			}
			return none, refuse(Conflict, msg)
		}
		stale = bound
	}
	n, err := d.Census(ctx, dir)
	if err != nil {
		return none, err
	}
	if n != 0 {
		return none, refuse(Conflict, "an agent already runs in the target worktree and has not bound the session")
	}
	if err := d.Prepare(ctx, dir); err != nil {
		return none, err
	}
	if err := d.Confirm(ctx); err != nil {
		return none, err
	}
	switch {
	case !r.SourceAssigned:
		if err := sourceQuiet(ctx, m, r, d); err != nil {
			return none, err
		}
		// The wait above can take minutes, and the lock holds out only other
		// move runs: something may have been started here by hand.
		if err := stillEmpty(ctx, d, nil); err != nil {
			return none, err
		}
	case back:
		if err := takeOver(ctx, m, r, d, stale); err != nil {
			return none, err
		}
	default:
		// The source can report no more, so only a proof this machine
		// accepted before the unassign will do.
		proven, err := d.Proven(ctx, r)
		if err != nil {
			return none, err
		}
		if !proven {
			return none, refuse(Conflict, "the source assignment is gone and this machine never accepted the source's report for this receipt, so it can not be shown that no agent runs there: assign the worker back to the source host and run the source step again")
		}
	}
	if r.SourceAssigned {
		// Before the release: once the worker is free, this host's poller
		// relaunches a bound worktree on its own.
		if stale != nil {
			if err := d.Unbind(ctx, dir, r.SessionID); err != nil {
				return none, err
			}
		}
		if err := d.Release(ctx, r.SessionID); err != nil {
			return none, err
		}
	}
	// Read again: a claim is only needed, and only lasts long enough, for a
	// session the server no longer counts as live.
	s, err := readOpen(ctx, d.Session, m, r.SessionID)
	if err != nil {
		return none, err
	}
	if !s.Live {
		if err := d.ResumeClaim(ctx, r.SessionID); err != nil {
			return none, err
		}
	}
	if err := d.Launch(ctx, dir); err != nil {
		return none, err
	}
	// The agent is launched from here on, so the result says so even when the
	// wait for its binding fails.
	res := Result{SessionID: r.SessionID, Dir: dir, Launched: true}
	err = d.AwaitBinding(ctx, dir, r.SessionID)
	if err == nil && r.SourceAssigned {
		d.ForgetProof()
	}
	return res, err
}

// takeOver unassigns a held source, but only after its own report, stored after
// this run began, says no agent runs there.
func takeOver(ctx context.Context, m Move, r Receipt, d TargetDeps, stale *Binding) error {
	held := func() error {
		ok, err := d.Held(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return refuse(Conflict, "the worker is no longer marked leave-alone, so the source host may relaunch it: run the source step again")
		}
		return nil
	}
	if err := held(); err != nil {
		return err
	}
	if err := sourceQuiet(ctx, m, r, d); err != nil {
		return err
	}
	if err := stillEmpty(ctx, d, stale); err != nil {
		return err
	}
	// Read again: the wait can take minutes.
	if err := held(); err != nil {
		return err
	}
	if err := d.SaveProof(ctx, r); err != nil {
		return err
	}
	return d.Unassign(ctx)
}

func openSession(ctx context.Context, read func(context.Context, string) (Session, error), m Move, id string) error {
	_, err := readOpen(ctx, read, m, id)
	return err
}

// readOpen reads a session that is still open and still this worker's.
func readOpen(ctx context.Context, read func(context.Context, string) (Session, error), m Move, id string) (Session, error) {
	s, err := read(ctx, id)
	if err != nil {
		return s, err
	}
	if s.Ended {
		return s, refuse(Conflict, "the worker's session has ended, so there is nothing to move: start the worker on the target instead")
	}
	if s.WorkerID != m.WorkerID {
		return s, refuse(Conflict, "the session in question belongs to another worker")
	}
	return s, nil
}
