package hostpoller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// worker.end on a host that runs from the platform (hadron-cli#3948, C4 of hadron-server#5209).
//
// A platform worker's entry names no end argv and no stop_on_end (BuildPlatformConfig builds none), so the
// --config path's "no end prompt is configured" branch used to wait the full end wait and stop nothing. Two
// things replace it here, and only here: a run with --config behaves exactly as before until the epic's X2.
//
//   - The end prompt is the CLI's own fixed text, typed through internal/orcaterm into the worker's agent
//     terminal under that package's rules: only an idle terminal is typed into, a busy or locked one is
//     reported and left alone. It asks for the handoff first and then the end of the worker's own session
//     (cor:agt:020:10); the host still ends no session.
//   - The stop follows the worker's effective lifecycle (cor:agt:050:10; its own when set, else its Agent's, as the
//     row says: the host never reads the Agent for it, cli#3710). The host reads the worker's row from the
//     platform (hostDesiredState, no server companion): a SHORT_LIVED worker's process is stopped once its
//     session has ended, and a LONG_LIVED worker's, or one marked leave-alone, never. A read that fails, or
//     that has no row for the worker, is long-lived: nothing is stopped.
//
// When the session has not ended by the end of the wait, the process is stopped only if a FRESH read gives
// the reason NO_OPEN_TASK; any other reason, or a failed read, leaves it running and the report says why.
// That stop after 60 s is settled in #2057 (C2a), not ruled by the spec, which speaks only of a session that
// has ended (recorded as a doubt on cor:agt:050:10). A prompt that was not typed does not shorten the wait.

// builtinEndPrompt is what a worker.end types on a platform host: one line of plain text, the handoff first
// and then the end of the worker's own session (cor:agt:020:10).
const builtinEndPrompt = "[amalit host] The platform is ending this worker session. First write your handoff to a file: what you were doing, what is unfinished, and where it lives. Then end your own worker session with `amalit team session end --handoff-file <that file>`. Do both now, in that order, and nothing else."

// EndTerminals is the Orca terminal client the built-in end prompt types through; *orcaterm.Client is one.
type EndTerminals interface {
	List(ctx context.Context) ([]orcaterm.Terminal, error)
	ReadScreen(ctx context.Context, handle string) *orcaterm.Screen
	Send(ctx context.Context, handle, text string, o orcaterm.SendOptions) orcaterm.Receipt
}

// EnableEndPrompt gives a host that runs from the platform the terminal client its worker.end types through.
func (p *Poller) EnableEndPrompt(t EndTerminals) { p.endTerm = t }

// platformEnd reports whether this end runs the built-in path: a platform host's worker with no end argv.
func (p *Poller) platformEnd(w WorkerConfig) bool {
	return p.config().FromPlatform() && len(w.End) == 0
}

// terminalAgent is an agent launched in an Orca terminal, which knows its handle.
type terminalAgent interface {
	Terminal() (handle string, pid int, tty string)
}

// endLife is the worker's lifecycle read before the end's wait. stops is true only for a short-lived worker the
// platform does not hold (leave-alone, sweep off); note says, for the report, why a worker is not one. row and
// known carry the row read, for the prompt's session check.
type endLife struct {
	stops bool
	known bool
	row   RelaunchWorker
	note  string
}

// typeBuiltinEnd types the built-in end prompt into the worker's agent terminal. typed is true only when Orca
// accepted it; otherwise note says why not, for the report ("; the end prompt was not typed: ...").
//
// The prompt asks whoever reads it to end its own session, so it goes only to a terminal positively tied to
// THIS worker and THIS session: the worker's worktree binding names both, the terminal sits in that worktree
// and runs the worker's family, and the platform's row (when read) shows the same session open. Anything
// short of that is not typed (a refusal is the safe answer: the wait and the fresh read still follow).
func (p *Poller) typeBuiltinEnd(ctx context.Context, op Operation, ref string, w WorkerConfig, agent Agent, session string, life endLife) (typed bool, note string) {
	not := func(why string) (bool, string) { return false, "; the end prompt was not typed: " + why }
	if p.endTerm == nil {
		return not("this host has no Orca terminal client for it")
	}
	if session == "" {
		return not("this end names no session, so no terminal could be tied to it")
	}
	if !life.known {
		return not("the platform's row for the worker could not be read, so the session this end names could not be confirmed")
	}
	if life.row.SessionID != session {
		if life.row.SessionID == "" {
			return not("the session this end names has already ended")
		}
		return not("another session of the worker than the one this end names is open")
	}
	dir, why := p.endWorktreeDir(op, ref, w)
	if why != "" {
		return not(why)
	}
	if ok, why := p.endBinding(dir, op.WorkerID, session); !ok {
		return not(why)
	}
	// Orca's list ties no terminal to a worker or session, so the only terminal that can be tied to this
	// session is the one this host launched its agent in, for exactly this session. A worktree's binding and a
	// family do not identify the process behind a terminal: with no such agent nothing is typed.
	ta, ok := agent.(terminalAgent)
	if !ok || agent == nil {
		return not("no agent this host launched is running for the worker, so no terminal could be tied to its session")
	}
	p.mu.Lock()
	launched := p.agentSessions[op.WorkerID]
	p.mu.Unlock()
	if launched != session {
		return not("the session the launched agent serves is not the one this end names (or is not recorded)")
	}
	handle, _, _ := ta.Terminal()
	pick := func() (orcaterm.Terminal, string) {
		terms, err := p.endTerm.List(ctx)
		if err != nil {
			return orcaterm.Terminal{}, "Orca's terminal list is unavailable (" + p.relaunchCause(err.Error()) + ")"
		}
		for _, t := range terms {
			if handle != "" && t.Handle == handle {
				if filepath.Clean(t.WorktreePath) != filepath.Clean(dir) {
					return orcaterm.Terminal{}, "the terminal is not in the worker's worktree"
				}
				return t, ""
			}
		}
		return orcaterm.Terminal{}, "the terminal the agent was launched in is not in Orca's list"
	}
	term, why := pick()
	if why != "" {
		return not(why)
	}
	// idle judges the terminal's screen now; the prompt is typed only when it reads idle, in the worker's
	// family, twice: at the choice and again just before the send.
	idle := func(term orcaterm.Terminal) (string, bool) {
		obs := orcaterm.Classify(term, p.endTerm.ReadScreen(ctx, term.Handle), p.now())
		if obs.Status != ts.Idle {
			why := "the terminal is " + string(obs.Status)
			if obs.Reason != "" {
				why += " (" + string(obs.Reason) + ")"
			}
			return why, false
		}
		if want := CanonicalFamily(w.Family); want == "" || obs.Family != want {
			return "the terminal runs " + orNone(obs.Family) + ", not the worker's family " + orNone(want), false
		}
		return "", true
	}
	// Orca's incarnation id is the only thing that names the process behind a handle: without one a
	// replacement behind the same handle cannot be told from the launched agent, so nothing is typed.
	if term.IncarnationID == "" {
		return not("Orca reports no process incarnation for the terminal, so a replacement behind its handle could not be excluded")
	}
	p.mu.Lock()
	atLaunch := p.agentIncarnations[op.WorkerID]
	p.mu.Unlock()
	if atLaunch == "" {
		return not("the process in the terminal was not identified when the agent was launched, so it could not be tied to that agent")
	}
	if term.IncarnationID != atLaunch {
		return not("the process behind the terminal is not the one the agent was launched as")
	}
	if why, ok := idle(term); !ok {
		return not(why)
	}
	// Just before the send: the same terminal (Orca's incarnation of its process unchanged), idle again, and
	// the binding still this worker's and session's; the binding is read last, after the last screen read.
	again, why := pick()
	if why != "" {
		return not(why)
	}
	if again.IncarnationID == "" || again.IncarnationID != term.IncarnationID || again.Connected != term.Connected ||
		again.Writable != term.Writable || again.WorktreePath != term.WorktreePath || !sameIdentity(again.AgentIdentity, term.AgentIdentity) {
		return not("the terminal (or the process behind it) changed while it was being checked")
	}
	if why, ok := idle(again); !ok {
		return not(why)
	}
	if ok, why := p.endBinding(dir, op.WorkerID, session); !ok {
		return not(why)
	}
	// The terminal outlives its agent, so an equal incarnation alone does not show this agent still runs there.
	if !agentAlive(agent) {
		return not("the agent launched in the terminal is no longer running")
	}
	if rc := p.endTerm.Send(ctx, term.Handle, builtinEndPrompt, orcaterm.SendOptions{}); !rc.Accepted {
		why := "Orca did not accept it"
		if rc.ErrCode != "" {
			why += " (" + rc.ErrCode + ")"
		}
		return not(why)
	}
	return true, ""
}

// endBinding says whether the worktree's session binding positively names this worker and this session. An
// empty, unreadable or other binding is not an association (the same binding rules as a stop).
func (p *Poller) endBinding(dir, workerID, session string) (bool, string) {
	b := p.bound(dir)
	switch {
	case b.Unusable:
		return false, "the worktree's session binding cannot be read or is not trusted" + untrustedWhy(b)
	case b.WorkerID == "":
		return false, "the worktree is bound to no worker, so the terminal could not be tied to this one"
	case b.WorkerID != workerID:
		return false, "the worktree is bound to another worker"
	case b.SessionID != session:
		return false, "the worktree is bound to another session of this worker than the one this end names"
	}
	return true, ""
}

// endWorktreeDir is the one directory the worker's agent runs in on this host: the tree its launch recorded, or
// else the worker's single assigned worktree. "" with a reason when it is not one resolved directory.
func (p *Poller) endWorktreeDir(op Operation, ref string, w WorkerConfig) (string, string) {
	token, ok := p.agentWorktree(op.WorkerID)
	if !ok {
		trees := p.state.worktreesFor(ref, w.Worktrees)
		if len(trees) != 1 {
			return "", "the worker's worktree on this host is not one tree"
		}
		token = trees[0]
	}
	dir := p.config().WorktreePath(token)
	if dir == "" {
		return "", "the agent's worktree did not resolve to a directory on this host at this poll"
	}
	return dir, ""
}

// endRow reads this worker's desired row fresh from the platform. found is false when the platform shows no
// row for the worker on this host; any failure is an error, never "no row".
func (p *Poller) endRow(ctx context.Context, workerID string) (row RelaunchWorker, found bool, err error) {
	d := p.relaunch
	if d == nil || d.Source == nil {
		return RelaunchWorker{}, false, errors.New("this host has no desired-state source")
	}
	host := p.state.RegisteredHostID()
	if host == "" {
		return RelaunchWorker{}, false, errors.New("this host's id is not known yet")
	}
	snap, err := d.Source.RelaunchWorker(ctx, host, workerID)
	if err != nil {
		return RelaunchWorker{}, false, err
	}
	if snap.HostID != "" && snap.HostID != host {
		return RelaunchWorker{}, false, errors.New("the read answered for another host")
	}
	for _, r := range snap.Workers {
		if r.WorkerID == workerID {
			return r, true, nil
		}
	}
	return RelaunchWorker{}, false, nil
}

// endLifecycle reads the worker's row before the wait. Only a short-lived worker the platform does not hold
// (leave-alone, sweep off) is eligible for a stop; a failed read or no row is long-lived.
func (p *Poller) endLifecycle(ctx context.Context, workerID string) endLife {
	row, found, err := p.endRow(ctx, workerID)
	switch {
	case err != nil:
		return endLife{note: "; its lifecycle could not be read (" + p.relaunchCause(err.Error()) + "), so it is treated as long-lived and its process is left running"}
	case !found:
		return endLife{note: "; the platform shows no row for it on this host, so it is treated as long-lived and its process is left running"}
	case row.Reason == reasonLeaveAlone || row.Reason == reasonSweepOff:
		return endLife{known: true, row: row, note: "; the platform holds it (" + row.Reason + "), so its process is left running"}
	case row.Lifecycle != lifecycleShortLived:
		return endLife{known: true, row: row, note: "; it is long-lived (" + orNone(row.Lifecycle) + "), so its process is left running"}
	}
	return endLife{stops: true, known: true, row: row}
}

// What the fresh read says of the session this end names.
const (
	endSessionOpen     = "open"
	endSessionEnded    = "ended"
	endSessionReplaced = "replaced"
	endSessionUnknown  = "unknown"
)

type endDecision struct {
	stop bool
	// session is one of the endSession values: what the read says of the session this end names, kept apart
	// from whether the process is stopped (a replaced or unread session is not a failure to end).
	session string
	// left says why the process is left running, when it is.
	left string
}

// endStopDecision is the fresh read after the wait. It stops only a short-lived worker the platform wants
// STOPPED for NO_OPEN_TASK, whose open session, if any, is the one this end names (cor:agt:050:10: such a
// worker keeps running while any task of its is open, one waiting on child tasks included). Every missing,
// unknown or contradictory value leaves the process running.
func (p *Poller) endStopDecision(ctx context.Context, workerID, session string) endDecision {
	row, found, err := p.endRow(ctx, workerID)
	switch {
	case err != nil:
		return endDecision{session: endSessionUnknown, left: "its desired state could not be re-read (" + p.relaunchCause(err.Error()) + ")"}
	case !found:
		return endDecision{session: endSessionUnknown, left: "the platform shows no row for it on this host"}
	}
	d := endDecision{session: endSessionOpen}
	switch {
	case row.SessionID == "":
		d.session = endSessionEnded
	case session == "":
		d.session = endSessionUnknown
	case row.SessionID != session:
		d.session = endSessionReplaced
	}
	switch {
	case row.Lifecycle != lifecycleShortLived:
		d.left = fmt.Sprintf("it is no longer short-lived (%s, %s)", orNone(row.Lifecycle), orNone(row.Reason))
	case row.Desired != desiredStopped || row.Reason != reasonNoOpenTask:
		d.left = fmt.Sprintf("its desired state is %s (%s)", orNone(row.Desired), orNone(row.Reason))
	case d.session == endSessionReplaced:
		d.left = "another session of the worker is open"
	case d.session == endSessionUnknown:
		d.left = "this end names no session, so the open session could not be tied to it"
	default:
		d.stop = true
	}
	return d
}

// EndPromptEnabled reports whether the built-in end prompt has its terminal client (EnableEndPrompt).
func (p *Poller) EndPromptEnabled() bool { return p.endTerm != nil }

// sameIdentity compares two agent identities as Orca printed them (nil is "none").
func sameIdentity(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// launchIncarnation is Orca's id for the process in a just-launched agent's terminal, "" when it cannot be read
// (no Orca terminal, no list, no row, or a row without one): such a launch is never typed into (#3948).
func (p *Poller) launchIncarnation(a Agent) string {
	ta, ok := a.(terminalAgent)
	if !ok || a == nil || p.endTerm == nil {
		return ""
	}
	handle, _, _ := ta.Terminal()
	if handle == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	terms, err := p.endTerm.List(ctx)
	if err != nil {
		return ""
	}
	inc := ""
	for _, t := range terms {
		if t.Handle == handle {
			inc = t.IncarnationID
		}
	}
	// The row is read first, then the pinned process is checked directly: a process alive after the read had
	// not exited and been replaced when the row was read. Gone or unknown records nothing.
	if inc == "" || !agentAlive(a) {
		return ""
	}
	return inc
}

// aliveAgent is an agent whose pinned process can be checked directly.
type aliveAgent interface{ Alive() bool }

// agentAlive is true only when the agent can say, now, that its process is running.
func agentAlive(a Agent) bool {
	l, ok := a.(aliveAgent)
	return ok && a != nil && l.Alive()
}

// untrustedWhy is ": <code>" for a binding that was found and not believed (a link, a FIFO, another owner, a loose mode, an
// open that failed), "" otherwise: the refusal is named, never read as "no binding" or a free worktree (cli#4771). It is the
// fixed code and not NotTrusted's text, because these reasons are reported to the server (Poller.report) and that text carries
// the worktree's path and, for an open failure, the errno (cli#4789). A refusal that has no code says "untrusted".
func untrustedWhy(b delivery.Binding) string {
	if b.NotTrusted == "" && b.Code == "" {
		return ""
	}
	if b.Code == "" {
		return ": untrusted"
	}
	return ": " + b.Code
}
