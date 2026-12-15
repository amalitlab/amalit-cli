package hostpoller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
	ts "github.com/hadron-memory/hadron-cli/internal/terminalstatus"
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
//   - The stop follows the worker's lifecycle (cor:agt:050:10). The host reads the worker's row from the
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
const builtinEndPrompt = "[hadron host] The platform is ending this worker session. First write your handoff to a file: what you were doing, what is unfinished, and where it lives. Then end your own worker session with `hadron team session end --handoff-file <that file>`. Do both now, in that order, and nothing else."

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

// typeBuiltinEnd types the built-in end prompt into the worker's agent terminal. typed is true only when Orca
// accepted it; otherwise note says why not, for the report ("; the end prompt was not typed: ...").
func (p *Poller) typeBuiltinEnd(ctx context.Context, op Operation, ref string, w WorkerConfig, agent Agent) (typed bool, note string) {
	not := func(why string) (bool, string) { return false, "; the end prompt was not typed: " + why }
	if p.endTerm == nil {
		return not("this host has no Orca terminal client for it")
	}
	terms, err := p.endTerm.List(ctx)
	if err != nil {
		return not("Orca's terminal list is unavailable")
	}
	var term orcaterm.Terminal
	if ta, ok := agent.(terminalAgent); ok && agent != nil {
		handle, _, _ := ta.Terminal()
		found := false
		for _, t := range terms {
			if handle != "" && t.Handle == handle {
				term, found = t, true
				break
			}
		}
		if !found {
			return not("the terminal the agent was launched in is not in Orca's list")
		}
	} else {
		dir, why := p.endWorktreeDir(op, ref, w)
		if why != "" {
			return not(why)
		}
		var in []orcaterm.Terminal
		for _, t := range terms {
			if filepath.Clean(t.WorktreePath) == filepath.Clean(dir) && t.Connected && t.Identity() != "" {
				in = append(in, t)
			}
		}
		switch len(in) {
		case 0:
			return not("no terminal in the worker's worktree runs an agent")
		case 1:
			term = in[0]
		default:
			return not(fmt.Sprintf("%d terminals in the worker's worktree run an agent, so none was chosen", len(in)))
		}
	}
	obs := orcaterm.Classify(term, p.endTerm.ReadScreen(ctx, term.Handle), p.now())
	if obs.Status != ts.Idle {
		why := "the terminal is " + string(obs.Status)
		if obs.Reason != "" {
			why += " (" + string(obs.Reason) + ")"
		}
		return not(why)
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

// endLifecycle is the worker's lifecycle read before the end's wait. stops is true only for a short-lived
// worker not marked leave-alone; note says, for the report, why a worker is not one.
func (p *Poller) endLifecycle(ctx context.Context, workerID string) (stops bool, note string) {
	row, found, err := p.endRow(ctx, workerID)
	switch {
	case err != nil:
		return false, "; its lifecycle could not be read (" + p.relaunchCause(err.Error()) + "), so it is treated as long-lived and its process is left running"
	case !found:
		return false, "; the platform shows no row for it on this host, so it is treated as long-lived and its process is left running"
	case row.Reason == reasonLeaveAlone:
		return false, "; it is marked leave-alone (" + reasonLeaveAlone + "), so its process is left running"
	case row.Lifecycle != lifecycleShortLived:
		return false, "; it is long-lived (" + orNone(row.Lifecycle) + "), so its process is left running"
	}
	return true, ""
}

// endStopDecision is the fresh read after the wait: whether the session has ended, and whether the process is
// stopped. It stops only a short-lived worker the platform gives NO_OPEN_TASK (cor:agt:050:10: such a worker
// keeps running while any task of its is open, one waiting on child tasks included).
func (p *Poller) endStopDecision(ctx context.Context, workerID, session string) (stop, ended bool, left string) {
	row, found, err := p.endRow(ctx, workerID)
	switch {
	case err != nil:
		return false, false, "its desired state could not be re-read (" + p.relaunchCause(err.Error()) + ")"
	case !found:
		return false, false, "the platform shows no row for it on this host"
	}
	ended = row.SessionID == ""
	switch {
	case row.Lifecycle != lifecycleShortLived:
		return false, ended, fmt.Sprintf("it is no longer short-lived (%s, %s)", orNone(row.Lifecycle), orNone(row.Reason))
	case row.Reason != reasonNoOpenTask:
		return false, ended, fmt.Sprintf("its desired state is %s (%s)", orNone(row.Desired), orNone(row.Reason))
	case row.SessionID != "" && session != "" && row.SessionID != session:
		return false, false, "another session of the worker is open"
	}
	return true, ended, ""
}

// EndPromptEnabled reports whether the built-in end prompt has its terminal client (EnableEndPrompt).
func (p *Poller) EndPromptEnabled() bool { return p.endTerm != nil }
