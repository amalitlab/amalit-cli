package hostpoller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// worker.relaunch (amalit-cli#4628 slice 3; cor:agt:070:03, cor:agt:020:03). Whoever manages the App issues it for an
// open session THIS host launched; the server mints a single-use relaunch grant at collection and delivers it in the
// operation's launchGrant. The host launches the worker's agent again in the one worktree whose trusted binding is that
// session, hands it the grant through the launch file, and reports SUCCEEDED once the server says the agent redeemed
// it. The host never redeems a grant itself, never hands the new agent the session's kept credential, never ends a live
// agent (one refuses the relaunch), and never resets the worktree.
//
// Every reason it reports is a closed code from relaunchReasons with its fixed sentence: never a path, a pid, an
// argument vector, a worktree's name or Orca's own words. The detail behind a refusal goes only to the local log.

// The codes a worker.relaunch is failed with. relaunchReasons holds each one's fixed sentence.
const (
	RelaunchNotDeclared        = "RELAUNCH_NOT_DECLARED"
	RelaunchWorkerNotHere      = "RELAUNCH_WORKER_NOT_HERE"
	RelaunchSessionMismatch    = "RELAUNCH_SESSION_MISMATCH"
	RelaunchWorktreeGone       = "RELAUNCH_WORKTREE_GONE"
	RelaunchMoveInProgress     = "RELAUNCH_MOVE_IN_PROGRESS"
	RelaunchMoveLockUnreadable = "RELAUNCH_MOVE_LOCK_UNREADABLE"
	RelaunchLaunchBusy         = "RELAUNCH_LAUNCH_BUSY"
	RelaunchAgentLive          = "RELAUNCH_AGENT_LIVE"
	RelaunchOccupancyUnknown   = "RELAUNCH_OCCUPANCY_UNKNOWN"
	RelaunchNoGrant            = "RELAUNCH_NO_GRANT"
	RelaunchNoLauncherProfile  = "RELAUNCH_NO_LAUNCHER_PROFILE"
	RelaunchLaunchFailed       = "RELAUNCH_LAUNCH_FAILED"
	RelaunchNotRedeemed        = "RELAUNCH_NOT_REDEEMED"
	// RelaunchDeliveryOnly is the delivery-only refusal (hadron-cli#4142), led by the code worker.start uses.
	RelaunchDeliveryOnly = DeliveryOnlyCode
	// RelaunchLaunchUnclassified follows RelaunchLaunchFailed when the launch failed with no closed hostrelaunch code: a
	// fixed word, never Orca's message.
	RelaunchLaunchUnclassified = "UNCLASSIFIED"
)

// relaunchReasons is the ONE source of a worker.relaunch's reported text (gate condition (a)).
var relaunchReasons = map[string]string{
	RelaunchNotDeclared:        "this host does not declare worker.relaunch in its capabilities; nothing was launched",
	RelaunchDeliveryOnly:       "this host only delivers messages, so it launches no agent; nothing was launched",
	RelaunchWorkerNotHere:      "the worker is not configured on this host; nothing was launched",
	RelaunchSessionMismatch:    "no single worktree of the worker on this host holds a trusted binding to this session, App and server; nothing was launched",
	RelaunchWorktreeGone:       "the worker's bound worktree does not exist on this host or cannot be inspected; nothing was launched",
	RelaunchMoveInProgress:     "a `team host move` is launching in the worker's worktree; nothing was launched: relaunch after the move",
	RelaunchMoveLockUnreadable: "could not tell whether a `team host move` is launching in the worker's worktree; nothing was launched",
	RelaunchLaunchBusy:         "another launch holds the worker's worktree (a start, or the host's automatic restart); nothing was launched",
	RelaunchAgentLive:          "an agent still runs in the worker's worktree; nothing was launched and nothing was ended. End it first (see worker.relaunch in the help of `amalit team host run`), then relaunch again",
	RelaunchOccupancyUnknown:   "could not tell whether a process is working in the worker's worktree; nothing was launched",
	RelaunchNoGrant:            "the collected relaunch carried no relaunch grant; nothing was launched",
	RelaunchNoLauncherProfile:  "the worker has no usable typed launcher profile of its family on this host; nothing was launched",
	RelaunchLaunchFailed:       "the agent could not be launched through Orca",
	RelaunchNotRedeemed:        "the relaunched agent did not redeem its relaunch grant (it exited first, or the grant's lifetime passed); it was stopped",
}

// relaunchReason is the reported text for code: the code, then its fixed sentence.
func relaunchReason(code string) string {
	if code == RelaunchDeliveryOnly {
		return code + " " + relaunchReasons[code]
	}
	return code + ": " + relaunchReasons[code]
}

// relaunchLaunchFailedReason is RelaunchLaunchFailed with the closed hostrelaunch code of err, or UNCLASSIFIED.
func relaunchLaunchFailedReason(err error) string {
	sub := hostrelaunch.ObservedFailureReason(err)
	if sub == "" {
		sub = RelaunchLaunchUnclassified
	}
	return RelaunchLaunchFailed + ": " + sub + ": " + relaunchReasons[RelaunchLaunchFailed]
}

// SetServer names the server this host checks in with. worker.relaunch acts only on a worktree binding to it.
func (p *Poller) SetServer(url string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.serverURL = strings.TrimRight(url, "/")
}

// ServerURL is the server SetServer named, "" before it.
func (p *Poller) ServerURL() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.serverURL
}

// relaunchLocal writes a refusal's detail to this host's own log only, with the grant scrubbed out of it.
func (p *Poller) relaunchLocal(op Operation, kind, detail string) {
	if op.LaunchGrant != "" {
		detail = strings.ReplaceAll(detail, op.LaunchGrant, "[redacted]")
	}
	p.log(kind, op.ID, op.Type, "", p.relaunchCause(detail))
}

// relaunchFail reports the operation FAILED with reason, once. A report that gets no answer is sent once more within
// the same bound; an ALREADY_REPORTED answer is logged by report and never sent again, and after a second unanswered
// report the operation stays collected for the server's report timeout to settle.
func (p *Poller) relaunchFail(ctx context.Context, op Operation, reason string) {
	if _, err := p.report(ctx, op, Failed, "", reason); err != nil && !errors.Is(err, ErrFinal) {
		_, _ = p.report(ctx, op, Failed, "", reason)
	}
}

// relaunchWorktree is the one worktree a worker.relaunch acts on: among the worker's registered trees on this host, the
// only one whose trusted binding equals the operation's App, worker and session and this host's server. Any untrusted
// binding among them refuses: the host cannot then tell that exactly one matches. detail is for the local log.
func (p *Poller) relaunchWorktree(c *Config, op Operation, ref string, w WorkerConfig, workerID, session string) (token, dir, detail string) {
	server := p.ServerURL()
	if op.AppID == "" || server == "" || session == "" || workerID == "" {
		return "", "", "the operation or this host names no App, server, session or worker to match a binding against"
	}
	var found []string
	for _, t := range p.state.worktreesFor(ref, w.Worktrees) {
		d := c.WorktreePath(t)
		if d == "" {
			continue
		}
		b, err := p.relaunchBinding(d)
		if err != nil {
			return "", "", fmt.Sprintf("worktree %s: %v", t, err)
		}
		if b.Usable && b.AppID == op.AppID && b.WorkerID == workerID && b.SessionID == session && b.Server == server {
			found = append(found, t)
		}
	}
	if len(found) != 1 {
		return "", "", fmt.Sprintf("%d of the worker's worktrees hold a binding to this session", len(found))
	}
	return found[0], c.WorktreePath(found[0]), ""
}

// bindingStillMatches re-reads dir's binding (under its lock) against the operation.
func (p *Poller) bindingStillMatches(op Operation, dir, workerID, session string) bool {
	b, err := p.relaunchBinding(dir)
	return err == nil && b.Usable && b.AppID == op.AppID && b.WorkerID == workerID && b.SessionID == session && b.Server == p.ServerURL()
}

// relaunchBindingWait bounds how long a relaunch waits for a worktree's binding lock, as the C5 sweep's Lock does.
const relaunchBindingWait = time.Second

func (p *Poller) workerRelaunch(ctx context.Context, op Operation) {
	// Ask first, before any check, as a start does: a relaunch collected before a restart may already be redeemed (its
	// grant then comes back null). Only NOT_DONE is evidence nothing was redeemed; launch on nothing else.
	switch _, err := p.server.Report(ctx, op.ID, Succeeded, "", ""); {
	case err == nil:
		p.log("reported", op.ID, op.Type, Succeeded, "its relaunch grant was already redeemed; nothing was launched")
		return
	case errors.Is(err, ErrFinal):
		p.log("reported", op.ID, op.Type, "", "the server already finished it: "+err.Error())
		return
	case !errors.Is(err, ErrNotDone):
		p.log("report-failed", op.ID, op.Type, Succeeded, err.Error()+"; not launching on an unclear answer")
		return
	}
	c := p.config()
	if !c.DeclaresRelaunch() {
		p.relaunchFail(ctx, op, relaunchReason(RelaunchNotDeclared))
		return
	}
	if why := p.deliveryOnlyWhy(); why != "" {
		p.relaunchLocal(op, "relaunch-refused", why)
		p.relaunchFail(ctx, op, relaunchReason(RelaunchDeliveryOnly))
		return
	}
	ref, w, ok := p.workerRef(op)
	if !ok {
		p.relaunchFail(ctx, op, relaunchReason(RelaunchWorkerNotHere))
		return
	}
	// One worker id for every step: the stop and forget paths (stopLaunchedAgent, forgetAgent) key on op.WorkerID, so
	// the args fallback is written back into op rather than kept beside it.
	if op.WorkerID == "" {
		op.WorkerID = argString(op, "workerId")
	}
	workerID := op.WorkerID
	session := argString(op, "sessionId")
	token, dir, detail := p.relaunchWorktree(c, op, ref, w, workerID, session)
	if token == "" {
		p.relaunchLocal(op, "relaunch-refused", detail)
		p.relaunchFail(ctx, op, relaunchReason(RelaunchSessionMismatch))
		return
	}
	if why := c.WorkdirRefusal(token); why != "" {
		p.relaunchLocal(op, "relaunch-refused", why)
		p.relaunchFail(ctx, op, relaunchReason(RelaunchWorktreeGone))
		return
	}
	if st, err := p.host.Inspect(ctx, dir); err != nil || !st.Exists {
		if err != nil {
			p.relaunchLocal(op, "relaunch-refused", fmt.Sprintf("inspecting %s: %v", token, err))
		}
		p.relaunchFail(ctx, op, relaunchReason(RelaunchWorktreeGone))
		return
	}
	// The same typed profile, and family check, as the C5 sweep's Prepare.
	if !w.launchesViaOrca() || p.orcaLaunch == nil || p.profiles == nil {
		p.relaunchFail(ctx, op, relaunchReason(RelaunchNoLauncherProfile))
		return
	}
	profile, account, found, err := p.profiles.Profile(ref)
	if err == nil && !found {
		err = errors.New("no launcher profile")
	}
	if err == nil && !SameFamily(profile.Family, w.Family) {
		err = fmt.Errorf("the profile's family %q is not the worker's %q", profile.Family, w.Family)
	}
	if err == nil {
		_, err = LaunchArgv(profile, account)
	}
	if err != nil {
		p.relaunchLocal(op, "relaunch-refused", err.Error())
		p.relaunchFail(ctx, op, relaunchReason(RelaunchNoLauncherProfile))
		return
	}
	if op.LaunchGrant == "" {
		p.relaunchFail(ctx, op, relaunchReason(RelaunchNoGrant))
		return
	}
	// Admission in the C5 sweep's order (its Lock): the launch reservation, then the binding lock.
	release, err := p.reserveWorktreeLaunch(token)
	if err != nil {
		p.relaunchFail(ctx, op, relaunchReason(RelaunchLaunchBusy))
		return
	}
	defer release()
	bindingRelease, err := p.lockBinding(dir, relaunchBindingWait)
	if err != nil {
		p.relaunchLocal(op, "relaunch-refused", "the binding lock: "+err.Error())
		p.relaunchFail(ctx, op, relaunchReason(RelaunchLaunchBusy))
		return
	}
	launched, reason := p.relaunchAdmitAndLaunch(ctx, op, ref, w, workerID, session, token, dir, profile, account)
	bindingRelease()
	if reason != "" {
		p.relaunchFail(ctx, op, reason)
		return
	}
	p.awaitRelaunchRedeem(ctx, op, launched)
}

// relaunchAdmitAndLaunch runs the guards that need the binding lock held, then launches. It returns the launched agent
// (tracked, with its session recorded, before the caller releases the lock and the reservation) or the reason to report;
// neither when the grant's lifetime had already passed (then nothing is launched or reported).
func (p *Poller) relaunchAdmitAndLaunch(ctx context.Context, op Operation, ref string, w WorkerConfig, workerID, session, token, dir string, profile LauncherProfile, account AccountProfile) (Agent, string) {
	if !p.bindingStillMatches(op, dir, workerID, session) {
		p.relaunchLocal(op, "relaunch-refused", "the binding changed before the lock was taken")
		return nil, relaunchReason(RelaunchSessionMismatch)
	}
	if held, err := p.moveLockHeld(dir); err != nil {
		p.relaunchLocal(op, "relaunch-refused", "the host-move lock: "+err.Error())
		return nil, relaunchReason(RelaunchMoveLockUnreadable)
	} else if held {
		return nil, relaunchReason(RelaunchMoveInProgress)
	}
	if p.agentRunningIn(token) {
		return nil, relaunchReason(RelaunchAgentLive)
	}
	if who, err := p.host.OccupiedForStart(ctx, dir); err != nil {
		p.relaunchLocal(op, "relaunch-refused", "the occupancy scan: "+err.Error())
		return nil, relaunchReason(RelaunchOccupancyUnknown)
	} else if who != "" {
		p.relaunchLocal(op, "relaunch-refused", "a process works in "+token+": "+who)
		return nil, relaunchReason(RelaunchAgentLive)
	}
	// The grant is live only until the server's expiry, which is at most LaunchGrantTTL after this host asked for the
	// collect that delivered it. A relaunch queued behind the worker's earlier job can reach here with it spent: then
	// nothing is launched and nothing reported, and the next collection delivers the operation with a fresh grant.
	if !p.now().Before(relaunchDeadline(op, p.now)) {
		p.relaunchLocal(op, "relaunch-deferred", "the relaunch grant's lifetime passed before the launch; the next collection brings a fresh one")
		return nil, ""
	}
	spec, err := orcaProfileLaunchSpec(ref, launchedFor{WorkerID: workerID, Server: p.ServerURL(), HostID: p.state.RegisteredHostID(), SessionID: session, RelaunchGrant: op.LaunchGrant}, w, dir, "", "", profile, account, Bind{})
	if err != nil {
		p.relaunchLocal(op, "launch-failed", err.Error())
		return nil, relaunchLaunchFailedReason(err)
	}
	p.writeModelHook(ctx, op.ID, op.Type, spec.ModelHook)
	p.writePIIHook(ctx, op.ID, op.Type, spec.ModelHook)
	agent, err := p.orcaLaunch(ctx, spec)
	if err != nil {
		if agent != nil {
			// An unproven launch whose terminal could not be closed stays recorded, so the one-agent guard refuses a
			// second launch there and a stop retries the close (as a start).
			p.trackAgent(workerID, token, agent, account.Tool)
		}
		p.relaunchLocal(op, "launch-failed", err.Error())
		return nil, relaunchLaunchFailedReason(err)
	}
	// Tracked with its session before the reservation and the binding lock are released, so the C5 sweep's probe
	// reads it as live and never launches over it.
	p.trackAgent(workerID, token, agent, account.Tool)
	p.mu.Lock()
	p.agentSessions[workerID] = session
	p.mu.Unlock()
	p.log("launched", op.ID, op.Type, "", fmt.Sprintf("relaunched worker %s in %s", ref, token))
	return agent, ""
}

// relaunchDeadline is when the host stops waiting for the redeem: LaunchGrantTTL after it asked for the collect that
// delivered the grant, so it never outlives the grant (the server mints it in that collect, with that lifetime).
func relaunchDeadline(op Operation, now func() time.Time) time.Time {
	from := op.CollectAsked
	if from.IsZero() {
		from = now()
	}
	return from.Add(LaunchGrantTTL)
}

// awaitRelaunchRedeem asks, on the bind poll's pace, until the server says the agent redeemed the grant, the operation
// is finished, or there is evidence nothing was redeemed. It has workerStart's shape and its exactly-once rule: each
// delivery ends in one SUCCEEDED ask, one FAILED report, a logged ALREADY_REPORTED, or a bounded give-up.
func (p *Poller) awaitRelaunchRedeem(ctx context.Context, op Operation, agent Agent) {
	if agent == nil {
		return // deferred: nothing launched, nothing reported
	}
	deadline := relaunchDeadline(op, p.now)
	postDeadline := 0
	for {
		select {
		case <-agent.Done():
		default:
			if err := p.sleep(ctx, p.BindPoll); err != nil {
				return
			}
		}
		// Both predicates are sampled before the ask: a NOT_DONE answer decides only an event that had already happened.
		askExpired := exited(agent)
		askPastDeadline := !p.now().Before(deadline)
		_, err := p.server.Report(ctx, op.ID, Succeeded, "", "")
		switch {
		case err == nil:
			p.log("reported", op.ID, op.Type, Succeeded, "the relaunched agent redeemed its grant")
			return
		case errors.Is(err, ErrFinal):
			p.alreadyFinished(op, agent, err)
			return
		case errors.Is(err, ErrNotDone):
			if askExpired || askPastDeadline {
				p.stopLaunchedAgent(op, agent)
				p.relaunchFail(ctx, op, relaunchReason(RelaunchNotRedeemed))
				return
			}
		default:
			p.log("report-failed", op.ID, op.Type, Succeeded, err.Error())
			if askPastDeadline {
				postDeadline++
				if postDeadline > postDeadlineUnclearBudget {
					p.log("relaunch-stuck", op.ID, op.Type, "", "giving up asking for this relaunch: unclear answers persisted past the grant's lifetime; the agent is left running and every record is kept")
					return
				}
			}
			if askExpired {
				if err := p.sleep(ctx, p.BindPoll); err != nil {
					return
				}
			}
		}
	}
}
