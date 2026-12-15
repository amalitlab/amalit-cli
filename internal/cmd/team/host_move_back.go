package team

// `team host move` off a host that takes its workers from the platform
// (hadron-cli#3790). That host has no host.yaml: its worktree comes from the
// assignment and Orca's lists, and its reports are sent here, with the key
// `team host join` stored, because the platform poller sends none for an idle
// worker. takeOverDeps is the target half's part for either kind of source.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/config"
	"github.com/hadron-memory/hadron-cli/internal/delivery"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/hostcred"
	"github.com/hadron-memory/hadron-cli/internal/hostfacts"
	"github.com/hadron-memory/hadron-cli/internal/hostkey"
	"github.com/hadron-memory/hadron-cli/internal/hostmove"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/output"
	"github.com/hadron-memory/hadron-cli/internal/urlsec"
)

// Test seams: Orca's lists on a joined host (named by its id, as a test runs
// both hosts in one process), and the pause between its reports.
var (
	hostMoveFacts       = func(string) *hostfacts.Facts { return hostfacts.New(nil) }
	hostMoveReportEvery = 10 * time.Second
)

// backHoldReason is the leave-alone reason a source run writes and its target
// run clears: the receipt's source host and session name it. A mark is cleared
// only when it reads exactly this, and then only the one that was read: the
// clear names that mark's time, so a person's newer mark is left as it is
// (hadron-server#6429, hadron-cli#3832). It is matched exactly, so changing it
// strands a move whose two runs use different CLI versions.
func backHoldReason(from, sessionID string) string {
	return fmt.Sprintf("held by `team host move` off host %s for session %s (hadron-cli#3790); the target run clears it", from, sessionID)
}

// oldHoldReason is what the source run of an older hadron wrote on a --config
// host (hadron-cli#3826). No target run clears it, so a repeat of the same move
// replaces it with its own.
func (m *hostMover) oldHoldReason(sessionID string) string {
	return fmt.Sprintf("held by `team host move` off host %s to host %s for session %s (hadron-cli#3826); the source run clears it once the agent is stopped", m.o.from, m.o.to, sessionID)
}

// checkConflictingMove is conflictingMove for a write other than the hold:
// asked before the first write and again before the worktree is asked for.
func (m *hostMover) checkConflictingMove(ctx context.Context) error {
	marked, reason, err := m.leaveAlone(ctx)
	if err != nil {
		return err
	}
	return m.conflictingMove(ctx, marked, reason)
}

// moveHolders is which hosts have the worker, as a source run sees them.
type moveHolders struct {
	others             []string // besides --from and --to
	onSource, onTarget bool
}

func (m *hostMover) holders(ctx context.Context) (moveHolders, error) {
	held := moveHolders{}
	r, err := gen.TeamHostSetupWithProfile(ctx, m.client, m.appRef, nil)
	if err != nil {
		return held, api.MapError(err)
	}
	if r == nil || r.HostSetup == nil {
		return held, exitcode.Newf(exitcode.Error, "the server answered without a host setup")
	}
	for _, a := range r.HostSetup.Assignments {
		switch {
		case a == nil || a.WorkerId != m.row.Id:
		case a.HostId == m.o.to:
			held.onTarget = true
		case a.HostId == m.o.from:
			held.onSource = true
		default:
			held.others = append(held.others, output.SafeCell(a.HostId))
		}
	}
	return held, nil
}

// conflictingMove refuses while the mark just read is a move's and a host
// besides --from and --to has the worker. That is an unfinished move's target:
// a second move would assign another one beside it and, from a joined source,
// whose reason does not name --to, release the mark as its own. A move's mark
// is told by its opening words alone, so one written by either source kind, or
// any CLI version, counts. The assignments are read after the mark, which a
// move sets before it assigns.
func (m *hostMover) conflictingMove(ctx context.Context, marked bool, reason string) error {
	if !marked || !strings.HasPrefix(reason, "held by `team host move` off host ") {
		return nil
	}
	held, err := m.holders(ctx)
	if err != nil || len(held.others) == 0 {
		return err
	}
	others, onSource, onTarget := held.others, held.onSource, held.onTarget
	scope := m.scopeFlags()
	slices.Sort(others)
	unassign := func(hosts []string) string {
		cmds := make([]string, len(hosts))
		for i, h := range hosts {
			cmds[i] = fmt.Sprintf("`hadron team host unassign %s --host %s%s`", m.row.Id, h, scope)
		}
		return strings.Join(cmds, " and ")
	}
	from, back := "", ""
	if !onSource {
		tree := "<the-worktree-it-had-there>"
		if m.o.fromWorkdir != "" {
			tree = m.o.fromWorkdir
		}
		from = " and --from-workdir " + cmdutil.ShellQuote(tree)
		back = fmt.Sprintf(", assign it to host %s again with `hadron team host assign %s --host %s --workdir %s --family %s%s` (with its model, effort and account profile)",
			m.o.from, m.row.Id, m.o.from, cmdutil.ShellQuote(tree), cmdutil.ShellQuote("<the-family-it-had-there>"), scope)
	}
	finish, off := "", others
	if len(others) == 1 {
		finish = "Finish that move by running it again with --to " + others[0] + from
	} else {
		// Each of them would refuse a move to another one.
		finish = fmt.Sprintf("To finish on one of them, take the worker off every one but the one to finish on, with `hadron team host unassign %s --host %s%s` for each, and run this again with --to %s%s",
			m.row.Id, cmdutil.ShellQuote("<each-other-host>"), scope, cmdutil.ShellQuote("<the-one-to-finish-on>"), from)
	}
	// With --to assigned too, a move to another host would be refused as well.
	if onTarget {
		finish = fmt.Sprintf("To go on to host %s, take the worker off with %s and run this again%s", m.o.to, unassign(others), from)
		off = append(slices.Clone(others), m.o.to)
	}
	named := "host " + others[0] + " still has"
	if len(others) > 1 {
		named = "hosts " + strings.Join(others, ", ") + " still have"
	}
	return exitcode.Newf(exitcode.Conflict, "an unfinished `team host move` holds this worker leave-alone, and %s it assigned, so no assignment was changed. %s, or give the move up: take the worker off with %s%s, and only then `hadron team worker leave-alone %s --off%s`",
		named, finish, unassign(off), back, m.row.Id, scope)
}

// joinedHostClient speaks as the host hostID (named by flag, --from or --to)
// with its stored key. Holding that credential is also what says this machine
// is that host as `team host join` made it. It also returns the server stored
// with the credential.
func joinedHostClient(f *cmdutil.Factory, appID, hostID, flag string) (graphql.Client, string, error) {
	server, err := f.Server()
	if err != nil {
		return nil, "", err
	}
	entries, err := hostcred.Load()
	if err != nil {
		return nil, "", exitcode.New(exitcode.Error, err)
	}
	otherServer := false
	for _, e := range entries {
		if e.HostID == hostID && e.AppID == appID && hostkey.SameEndpoint(e.Server, server) {
			client, err := api.NewClient(e.Server, e.Key, f.HTTPClient, api.WithCredentialSent(f.Credentials(), api.CredentialHostKey))
			return client, e.Server, err
		}
		otherServer = otherServer || e.HostID == hostID && e.AppID == appID
	}
	// Neither URL is printed: userinfo, a query or a fragment can carry a secret.
	if otherServer {
		return nil, "", exitcode.Newf(exitcode.NotFound, "this machine's host credential for %s in this App is for another server than the one this run uses, so it was not sent: pass --server with the server `team host join` was run against", flag)
	}
	return nil, "", exitcode.Newf(exitcode.NotFound, "this machine holds no host credential for %s in this App, so it is not that host as `team host join` made it: run this there, or pass --config if that host runs from a host.yaml", flag)
}

// joinedTree builds, from the source assignment and Orca's lists, the config a
// platform poll would run this worker with, and returns its worktree.
func (m *hostMover) joinedTree(ctx context.Context) (string, error) {
	cfg, _, err := platformHostConfig(ctx, m.row, m.o.from, m.assignment)
	if err != nil {
		return "", err
	}
	m.cfg = cfg
	return platformTree(cfg, m.assignment.workdir)
}

// platformHostConfig is the config a platform poll of host would run this
// worker with, from its assignment a there and Orca's lists on this machine;
// and the facts it read, for resolving the assignment's account.
func platformHostConfig(ctx context.Context, row gen.WorkerFields, host string, a *moveAssignment) (*hostpoller.Config, *hostfacts.Facts, error) {
	facts := hostMoveFacts(host)
	bin, missing := facts.OrcaBin()
	if missing != nil {
		return nil, nil, exitcode.Newf(exitcode.OrcaUnreachable, "%s", missing.Error())
	}
	if facts.Run == nil {
		facts.Run = hostfacts.ProductionRunner(bin)
	}
	repos, missing := facts.Repos(ctx)
	if missing != nil {
		return nil, nil, exitcode.Newf(exitcode.OrcaUnreachable, "%s", missing.Error())
	}
	trees, missing := facts.Worktrees(ctx)
	if missing != nil {
		return nil, nil, exitcode.Newf(exitcode.OrcaUnreachable, "%s", missing.Error())
	}
	dir, err := config.HostStateDir(host)
	if err != nil {
		return nil, nil, exitcode.Newf(exitcode.Error, "the host's state directory: %v", err)
	}
	as := hostpoller.Assignment{WorkerID: row.Id, WorkerName: row.Name, Workdir: a.workdir, Family: a.family}
	for dst, src := range map[*string]*string{&as.Model: a.model, &as.Effort: a.effort, &as.Account: a.account} {
		if src != nil {
			*dst = *src
		}
	}
	pf := hostpoller.PlatformFacts{Repos: repos, Worktrees: trees, OrcaBin: bin, HostDir: dir}
	// As the platform poll reads it; an unreadable file is refused where the
	// account is resolved, which names the problem.
	if path, err := hostfacts.AccountsPath(); err == nil {
		if accts, err := hostfacts.LoadAccounts(path); err == nil {
			pf.Accounts = accts
		}
	}
	return hostpoller.BuildPlatformConfig(row.AppId, hostpoller.PlatformSettings{HostID: host}, []hostpoller.Assignment{as}, pf), facts, nil
}

// platformTree is the worktree a platform config resolved for workdir.
func platformTree(cfg *hostpoller.Config, workdir string) (string, error) {
	tree := cfg.WorktreePath(workdir)
	if tree == "" {
		return "", exitcode.Newf(exitcode.NotFound, "%s", output.SafeLine(cfg.WorkdirRefusal(workdir), 400))
	}
	return tree, nil
}

// sourceCanReport refuses, before any write, a source whose reports would not
// be taken: the server must list the worker there, and accept the host's key.
func (m *hostMover) sourceCanReport(ctx context.Context, hosts []hostRegistrationDTO) error {
	listed := false
	for _, h := range hosts {
		if h.HostID != m.o.from {
			continue
		}
		for _, w := range h.Workers {
			listed = listed || w.WorkerID == m.row.Id
		}
	}
	if !listed {
		return exitcode.Newf(exitcode.Conflict, "the server does not list this worker in the source host's registration, so its report would be refused; nothing was changed: check that `team host run` runs here")
	}
	if _, err := gen.HostDesiredState(ctx, m.hostClient, m.appRef, m.o.from); err != nil {
		return fmt.Errorf("the source host's stored key was not accepted, so it could not report; nothing was changed: %w", api.MapError(err))
	}
	return nil
}

func (m *hostMover) leaveAlone(ctx context.Context) (marked bool, reason string, err error) {
	mark, err := m.readMark(ctx)
	return mark.marked, mark.reason, err
}

// leaveAloneMark is the worker's mark as one read gave it: at is when it was
// written, which is what a clear names to mean this mark and no other.
type leaveAloneMark struct {
	marked     bool
	reason, at string
}

func (m *hostMover) readMark(ctx context.Context) (leaveAloneMark, error) {
	r, err := gen.GetWorkerLeaveAlone(ctx, m.client, m.row.Id, &m.appRef)
	if err != nil {
		return leaveAloneMark{}, api.MapError(err)
	}
	if r == nil || r.Worker == nil || r.Worker.LeaveAlone == nil {
		return leaveAloneMark{}, exitcode.Newf(exitcode.Conflict, "the worker's leave-alone mark can not be read, so the source host can not be held; you must manage the App")
	}
	mark := leaveAloneMark{marked: *r.Worker.LeaveAlone}
	if r.Worker.LeaveAloneReason != nil {
		mark.reason = *r.Worker.LeaveAloneReason
	}
	if r.Worker.LeaveAloneAt != nil {
		mark.at = *r.Worker.LeaveAloneAt
	}
	return mark, nil
}

// errMarkChanged is a clear that changed nothing because the mark it named is
// no longer the stored one (WORKER_LEAVE_ALONE_CHANGED).
var errMarkChanged = errors.New("the leave-alone mark changed")

// setLeaveAlone writes the mark and returns the time the server gave it. A
// clear names the mark it means (expectedAt) and is never sent plain.
func (m *hostMover) setLeaveAlone(ctx context.Context, on bool, reason, expectedAt *string) (string, error) {
	in := &gen.SetWorkerLeaveAloneInput{Worker: m.row.Id, AppRef: &m.appRef, LeaveAlone: on, Reason: reason, ExpectedLeaveAloneAt: expectedAt}
	r, err := gen.SetWorkerLeaveAlone(ctx, m.client, in, nil)
	if err != nil {
		if expectedAt != nil && api.HasErrorCode(err, "WORKER_LEAVE_ALONE_CHANGED") {
			return "", errMarkChanged
		}
		if expectedAt != nil && api.IsUnknownInputFieldOnly(err, "SetWorkerLeaveAloneInput", "expectedLeaveAloneAt") {
			// No fallback to a plain clear: it would bring the window back.
			return "", exitcode.Newf(exitcode.Error, "the server is too old to clear the leave-alone mark conditionally (hadron-server#6429), so the mark was not cleared: clear it yourself with `hadron team worker leave-alone %s --off%s` once nothing else has marked the worker", m.row.Id, m.scopeFlags())
		}
		return "", api.MapErrorKeepingCode(err)
	}
	if r == nil || r.SetWorkerLeaveAlone == nil || r.SetWorkerLeaveAlone.LeaveAlone != on {
		return "", exitcode.Newf(exitcode.Error, "the server did not confirm the leave-alone change; check `team worker leave-alone`")
	}
	at := ""
	if on && r.SetWorkerLeaveAlone.At != nil {
		at = *r.SetWorkerLeaveAlone.At
	}
	return at, nil
}

// hold marks the worker leave-alone for the move. A worker somebody else
// marked is already held, and their mark is not replaced.
func (m *hostMover) hold(ctx context.Context, sessionID string) (func(context.Context) error, error) {
	m.sessionID = sessionID
	mine := backHoldReason(m.o.from, sessionID)
	marked, reason, err := m.leaveAlone(ctx)
	if err != nil {
		return nil, err
	}
	// The mark judged is the one taken up below.
	if err := m.conflictingMove(ctx, marked, reason); err != nil {
		return nil, err
	}
	var at string // when the server says this run's own mark was written
	if !marked || reason == m.oldHoldReason(sessionID) {
		var err error
		if at, err = m.setLeaveAlone(ctx, true, &mine, nil); err != nil {
			// The write may have landed with its reply lost, or with this
			// run interrupted: release clears only a mark that is ours.
			if uerr := m.release(context.WithoutCancel(ctx), sessionID); uerr != nil {
				m.held = true
				return nil, errors.Join(err, uerr)
			}
			return nil, err
		}
	} else if reason != mine {
		_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "note: the worker was already marked leave-alone; that mark is left as it is\n")
	}
	m.held = true
	m.markAt = at
	return func(ctx context.Context) error {
		err := m.release(ctx, sessionID)
		m.held = err != nil
		return err
	}, nil
}

// interruptible makes Ctrl-C end the run through its context, so it can say
// what it left behind. It starts only once confirm has passed: the prompt does
// not read the context, so an interrupt there must still kill the process.
func interruptible(parent context.Context, confirm func(context.Context) error) (context.Context, func(context.Context) error, func()) {
	ctx, cancel := context.WithCancel(parent)
	signals := make(chan os.Signal, 1)
	start := func(ctx context.Context) error {
		if err := confirm(ctx); err != nil {
			return err
		}
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
		go func() {
			select {
			case <-signals:
				cancel()
			case <-ctx.Done():
			}
		}()
		return nil
	}
	return ctx, start, func() {
		signal.Stop(signals)
		cancel()
	}
}

// endedEarly adds, to the error of a source run that stops with the worker still
// held, the hold it left and how to continue or undo. The target's assignment
// goes first: with the mark off and both hosts assigned, each could relaunch.
func (m *hostMover) endedEarly(ctx context.Context, err error) error {
	code := exitcode.FromError(err)
	if ctx.Err() != nil {
		code = exitcode.Cancelled
	}
	// That refusal says how to go on itself: the advice below takes the target's
	// assignment off, and there is none.
	if errors.Is(err, hostmove.ErrNoAssignmentLeft) {
		return exitcode.New(code, err)
	}
	scope := m.scopeFlags()
	return exitcode.Newf(code, "%w; the worker is marked leave-alone, so no host relaunches it: run this again, or give the worker back with `hadron team host unassign %s --host %s%s`, then `hadron team worker leave-alone %s --off%s` (leave a mark somebody else set)", err, m.row.Id, m.o.to, scope, m.row.Id, scope)
}

func (m *hostMover) unassignTarget(ctx context.Context) error {
	if _, err := gen.TeamHostUnassign(ctx, m.client, &gen.UnassignHostWorkerInput{AppRef: m.appRef, HostId: m.o.to, Worker: m.row.Id}); err != nil {
		return api.MapErrorKeepingCode(err)
	}
	return nil
}

// release clears the leave-alone mark this command set, and no other. The
// clear names the mark it means: the time the server gave this run's own set,
// where it has the answer, and otherwise the time of the read that matched the
// reason. A mark written after that, by a person or by anything else, is left,
// and the run says so (hadron-server#6429, hadron-cli#3832). There is no plain
// clear to fall back on: with no time to name, or a server that cannot take
// one, the mark stays and the error says how to remove it.
func (m *hostMover) release(ctx context.Context, sessionID string) error {
	mark, err := m.readMark(ctx)
	if err != nil {
		return err
	}
	if !mark.marked {
		return nil
	}
	if mark.reason != backHoldReason(m.o.from, sessionID) {
		_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "note: the worker's leave-alone mark is not this move's, so it was left: no host relaunches the worker until it is cleared with `hadron team worker leave-alone %s --off%s`\n", m.row.Id, m.scopeFlags())
		return nil
	}
	expected := mark.at
	if m.markAt != "" && m.sessionID == sessionID {
		expected = m.markAt
	}
	if expected == "" {
		return exitcode.Newf(exitcode.Error, "the server gave no time for the worker's leave-alone mark, so a clear naming it can not be sent and the mark was not cleared: clear it yourself with `hadron team worker leave-alone %s --off%s`", m.row.Id, m.scopeFlags())
	}
	if _, err := m.setLeaveAlone(ctx, false, nil, &expected); err != nil {
		if errors.Is(err, errMarkChanged) {
			_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "note: a newer leave-alone mark was written after this move's, so it was left: no host relaunches the worker until it is cleared with `hadron team worker leave-alone %s --off%s`\n", m.row.Id, m.scopeFlags())
			return nil
		}
		return err
	}
	return nil
}

// reportUntilTaken keeps telling the platform that no agent runs in the source
// worktree, from a fresh census each time, until the target run has removed the
// source assignment. The target accepts only a report stored after it began.
func (m *hostMover) reportUntilTaken(ctx context.Context) error {
	dir := m.cfg.WorktreePath(m.assignment.workdir)
	// --report-for bounds the calls as well as the pauses between them.
	bounded, cancel := context.WithTimeout(ctx, m.o.reportFor)
	defer cancel()
	_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "reporting that no agent runs here until the target run takes over (up to %s); keep this running\n", m.o.reportFor)
	var last error
	for {
		taken, err := m.reportOnce(bounded, dir)
		var refusal *hostmove.Error
		switch {
		case errors.As(err, &refusal):
			return err
		case taken:
			m.unbindSource(ctx, dir)
			_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "✓ the target run has taken the worker over\n")
			return nil
		case err != nil && bounded.Err() == nil && (last == nil || last.Error() != err.Error()):
			_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "note: the report did not go through, trying again: %s\n", output.SafeLine(err.Error(), 300))
		}
		last = err
		select {
		case <-bounded.Done():
			if ctx.Err() != nil {
				return exitcode.Newf(exitcode.Cancelled, "stopped reporting before a target run took over")
			}
			return exitcode.Newf(exitcode.Conflict, "no target run took the worker over within %s; the agent here stays stopped", m.o.reportFor)
		case <-time.After(hostMoveReportEvery):
		}
	}
}

// unbindSource removes this host's binding once the worker has gone: left
// there, a later move back would let this host's poller relaunch it as soon as
// it is assigned again. A failure is said and does not fail the move.
func (m *hostMover) unbindSource(ctx context.Context, dir string) {
	n, err := hostMoveCensus(ctx, dir)
	if err == nil && n == 0 {
		err = delivery.RemoveBinding(dir, m.row.Id, m.sessionID)
	}
	if err != nil || n != 0 {
		_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "note: the session binding in %s was left; end any agent there and remove it before moving this worker back\n", output.SafeLine(dir, 300))
	}
}

// reportOnce sends one report, or says the source is already unassigned. A
// *hostmove.Error ends the reporting; any other error is retried.
func (m *hostMover) reportOnce(ctx context.Context, dir string) (taken bool, err error) {
	_, a, err := m.assignments(ctx, m.o.from)
	if err != nil {
		return false, err
	}
	if a == nil {
		return true, nil
	}
	n, err := hostMoveCensus(ctx, dir)
	if err != nil {
		return false, err
	}
	if n != 0 {
		return false, &hostmove.Error{Kind: hostmove.Conflict, Msg: "an agent runs in the source worktree again, so this stopped reporting and the target will not resume"}
	}
	noAgent := gen.WorkerTerminalReasonNoAgent
	input := &gen.WorkerTerminalReportInput{Worker: m.row.Id, Status: gen.WorkerTerminalStateDark, Prompt: gen.WorkerTerminalPromptUnknown, Reason: &noAgent, CheckedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	resp, err := gen.HealthSweepSetTerminals(ctx, m.hostClient, &gen.SetHostWorkerTerminalsInput{AppRef: m.appRef, Reports: []*gen.WorkerTerminalReportInput{input}})
	if err != nil {
		return false, api.MapError(err)
	}
	if resp == nil || resp.SetHostWorkerTerminals == nil {
		return false, errors.New("the server did not confirm the report")
	}
	for _, r := range resp.SetHostWorkerTerminals.Refused {
		if r == nil {
			continue
		}
		// WORKER_NOT_FOUND is how a report that crossed with the target's
		// unassign ends, so read the assignment again before calling it one.
		if r.Code == "WORKER_NOT_FOUND" {
			_, a, err := m.assignments(ctx, m.o.from)
			if err != nil {
				return false, err
			}
			if a == nil {
				return true, nil
			}
		}
		return false, &hostmove.Error{Kind: hostmove.Conflict, Msg: "the report was refused, so the target could not resume: " + output.SafeLine(r.Code, 64)}
	}
	return false, nil
}

// moveProof is what the target keeps once it has accepted a held source's
// report, so a repeat run after the unassign does not need another.
type moveProof struct {
	Receipt hostmove.Receipt `json:"receipt"`
}

// takeOverDeps is what the target half needs for a source still assigned.
func (m *hostMover) takeOverDeps(d *hostmove.TargetDeps) {
	// Beside the poller's state file, which the moved agent does not write. A
	// platform target's config is built only once its assignment is read.
	path := func() string {
		dir := ""
		if m.cfg != nil {
			dir = filepath.Dir(m.cfg.StateFile)
		} else if d, err := config.HostStateDir(m.o.to); err == nil {
			dir = d
		}
		return filepath.Join(dir, "hadron-host-move-"+m.row.Id+".json")
	}
	here := d.Here
	d.Here = func(ctx context.Context) error {
		if err := here(ctx); err != nil {
			return err
		}
		source, _, err := m.assignments(ctx, m.o.from)
		if err != nil {
			return err
		}
		if source != string(gen.HostSetupSourceServer) {
			return exitcode.Newf(exitcode.Conflict, "the App's staffing source is not SERVER, so removing the source assignment would not stop the source host running the worker; nothing was changed")
		}
		return nil
	}
	d.Held = func(ctx context.Context) (bool, error) {
		marked, _, err := m.leaveAlone(ctx)
		return marked, err
	}
	d.SaveProof = func(_ context.Context, r hostmove.Receipt) error {
		data, err := json.Marshal(moveProof{Receipt: r})
		if err == nil {
			err = os.WriteFile(path(), data, 0o600)
		}
		if err != nil {
			return exitcode.Newf(exitcode.Error, "recording the accepted source report failed, so the source assignment was not removed: %v", err)
		}
		return nil
	}
	d.Proven = func(_ context.Context, r hostmove.Receipt) (bool, error) {
		data, err := os.ReadFile(path()) // #nosec G304 — beside the poller's state file
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, exitcode.Newf(exitcode.Error, "reading the accepted source report: %v", err)
		}
		var p moveProof
		return json.Unmarshal(data, &p) == nil && p.Receipt == r, nil
	}
	d.ForgetProof = func() { _ = os.Remove(path()) }
	d.Unassign = func(ctx context.Context) error {
		if _, err := gen.TeamHostUnassign(ctx, m.client, &gen.UnassignHostWorkerInput{AppRef: m.appRef, HostId: m.o.from, Worker: m.row.Id}); err != nil {
			return api.MapErrorKeepingCode(err)
		}
		return nil
	}
	d.Release = m.release
	d.Unbind = func(_ context.Context, dir, sessionID string) error {
		if err := delivery.RemoveBinding(dir, m.row.Id, sessionID); err != nil {
			return exitcode.Newf(exitcode.Error, "removing the binding an earlier move left in the target worktree: %v; run this again", err)
		}
		return nil
	}
}

// scopeFlags name this run's App and server in a command it prints, which may
// be run from a shell with no binding. Neither is the typed value: the App is
// the worker's, and the server is the one stored with the host credential, or
// where the run used none, the one it was told to use.
func (m *hostMover) scopeFlags() string {
	server := m.server
	if server == "" {
		if s, err := m.f.Server(); err == nil {
			server = s
		}
	}
	return m.appServerFlags(server)
}

func (m *hostMover) appServerFlags(used string) string {
	flags := " --app " + cmdutil.ShellQuote(output.SafeCell(m.row.AppId))
	// Userinfo, a query or a fragment can carry a secret, and a URL with them
	// cut off names another endpoint. Without --server the command would act on
	// the default one, so it gets a placeholder that fails as it stands.
	server := "<the-server-URL-this-run-used>"
	if used != "" && urlsec.IsPlain(used) {
		server = output.SafeCell(used)
	}
	return flags + " --server " + cmdutil.ShellQuote(server)
}
