package macterm

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// Port is one terminal app as a typing surface. It has the three calls of the Orca client (List, ReadScreen, Send), with
// the same meaning, so `orca.TypeAtEmptyPrompt` and delivery use it unchanged.
type Port struct {
	App    App
	Run    Runner
	Census Census
	// Sleep and Now are seams; a zero Port uses the real clock.
	Sleep func(context.Context, time.Duration) error
	Now   func() time.Time
	// TurnWait is how long Send looks for a turn that started after the write; 0 is DefaultTurnWait.
	TurnWait time.Duration
}

// DefaultTurnWait and turnPoll: after a write the tab is read until the agent shows a running turn or this long passes.
const (
	DefaultTurnWait = 8 * time.Second
	turnPoll        = 500 * time.Millisecond
)

func (p *Port) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Port) sleep(ctx context.Context, d time.Duration) error {
	if p.Sleep != nil {
		return p.Sleep(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// Tabs lists the app's tabs. The first Apple Event a port sends is this read, so a missing grant surfaces here, with
// nothing written.
func (p *Port) Tabs(ctx context.Context) ([]Tab, error) {
	// An app that is not open is never sent an Apple Event: the event would launch it, or make the system ask where it is.
	// The process table says it is open, with none of the app's terms in a script.
	procs, perr := p.Census.Procs(ctx)
	if perr != nil {
		return nil, ErrScript
	}
	open := false
	for _, pr := range procs {
		if AppOf(pr.Command) == p.App {
			open = true
			break
		}
	}
	if !open {
		return nil, ErrNotRunning
	}
	r := p.Run(ctx, listScript(p.App))
	if err := classify(r); err != nil {
		return nil, err
	}
	tabs := parseTabs(r.Stdout)
	if len(tabs) == 0 && strings.TrimSpace(r.Stdout) != "" {
		return nil, ErrScript // output that is not a tab list at all is a failed read, not an empty list
	}
	return tabs, nil
}

// CheckGrant says whether the app may be driven: nil, ErrGrantMissing, ErrNotRunning or ErrScript. It writes nothing.
func (p *Port) CheckGrant(ctx context.Context) error {
	_, err := p.Tabs(ctx)
	return err
}

// Hosts says whether an agent of this host runs in a tab of the app, read from the process table alone. The delivery
// sweep asks an app for its tabs only when it does: an app holding no agent of ours is never sent an Apple Event, so the
// system's one-time consent question comes only where the agent the grant is for actually runs.
func (p *Port) Hosts(ctx context.Context) bool {
	procs, err := p.Census.Procs(ctx)
	if err != nil {
		return false
	}
	for _, pr := range procs {
		if pr.TTY == "" || FamilyOf(pr.Command) == "" {
			continue
		}
		if t, ok := FindTarget(procs, pr.PID); ok && t.App == p.App {
			return true
		}
	}
	return false
}

// List returns the terminals the callers choose among: every tab whose tty hosts a known agent, and the tabs of agents
// named by a handle the caller holds. A terminal is Writable only when exactly one tab has its tty and (on iTerm2) it
// is not producing output.
func (p *Port) List(ctx context.Context) ([]orcaterm.Terminal, error) {
	if !p.Hosts(ctx) {
		return nil, nil
	}
	tabs, err := p.Tabs(ctx)
	if errors.Is(err, ErrNotRunning) {
		return nil, nil // an app that is not open has no terminal; it is not an error, and it was not started
	}
	if err != nil {
		return nil, err
	}
	agents, err := p.Census.Agents(ctx)
	if err != nil {
		return nil, ErrScript
	}
	count := map[string]int{}
	busy := map[string]bool{}
	for _, t := range tabs {
		count[t.TTY]++
		busy[t.TTY] = busy[t.TTY] || t.Processing
	}
	var out []orcaterm.Terminal
	for _, a := range agents {
		if count[a.TTY] == 0 {
			continue // not a tab of this app
		}
		ident := a.Family
		t := orcaterm.Terminal{
			Handle:        Handle{App: p.App, TTY: a.TTY, PID: a.PID}.String(),
			WorktreePath:  a.Cwd,
			Connected:     true,
			Writable:      count[a.TTY] == 1 && !busy[a.TTY],
			IncarnationID: strconv.Itoa(a.PID) + "." + a.Start,
			TabID:         a.TTY,
		}
		if ident != "" {
			t.AgentIdentity = &ident
		}
		out = append(out, t)
	}
	return out, nil
}

// ReadScreen reads the tab of handle's tty. It returns nil when the read fails or the tty does not name exactly one tab:
// a screen that cannot be placed is never judged.
func (p *Port) ReadScreen(ctx context.Context, handle string) *orcaterm.Screen {
	h, ok := ParseHandle(handle)
	if !ok || h.App != p.App {
		return nil
	}
	r := p.Run(ctx, readScript(p.App, h.TTY))
	if classify(r) != nil {
		return nil
	}
	n, _, contents, ok := parseRead(r.Stdout)
	if !ok || n != 1 {
		return nil
	}
	return screenOf(contents)
}

// Send types text into the tab and submits it (Return). It writes to the tab whose tty matches exactly once and, on
// iTerm2, is not processing; otherwise nothing is written and the receipt says refused. It never retries: a lost reply
// (the script was killed) is ReplyKilled, which callers treat as "may have been typed".
//
// It supports text with Return and a bare Return (EnterOnly). NoEnter is iTerm2 only; Interrupt is never sent.
func (p *Port) Send(ctx context.Context, handle, text string, o orcaterm.SendOptions) orcaterm.Receipt {
	start := p.now()
	rec := orcaterm.Receipt{Class: orcaterm.ReplyRefused}
	h, ok := ParseHandle(handle)
	if !ok || h.App != p.App || o.Interrupt || (o.NoEnter && p.App != ITerm2) || hasControl(text) {
		rec.ErrCode = "UNSUPPORTED"
		return rec
	}
	if o.EnterOnly {
		text = "" // delivery's own Return, to submit a line it left in the composer
	} else if text == "" {
		rec.ErrCode = "UNSUPPORTED" // an empty text is not a line; only EnterOnly is a bare Return
		return rec
	}
	// The write goes to a tab only while the agent this handle names still runs on its tty: a tab whose agent just
	// exited is a shell, and typed text would run as a command there.
	if !p.agentRuns(ctx, h) {
		rec.ErrCode = "AGENT_GONE"
		return rec
	}
	r := p.Run(ctx, writeScript(p.App, h.TTY, text, !o.NoEnter))
	rec.Elapsed = p.now().Sub(start)
	switch err := classify(r); {
	case err == nil:
	case errors.Is(err, ErrGrantMissing):
		rec.ErrCode = "AUTOMATION_NOT_AUTHORIZED"
		return rec
	case r.Killed:
		rec.Class = orcaterm.ReplyKilled
		return rec
	case r.ExecFailed:
		rec.Class, rec.ErrCode = orcaterm.ReplyExecFailed, "EXEC_FAILED"
		return rec
	default:
		rec.ErrCode = "SCRIPT_FAILED"
		return rec
	}
	if !strings.HasPrefix(strings.TrimSpace(r.Stdout), "wrote|") {
		rec.ErrCode = "TTY_NOT_UNIQUE_OR_BUSY"
		return rec
	}
	rec.Accepted, rec.Class = true, orcaterm.ReplyAccepted
	rec.Stages = []string{"written"}
	rec.TurnStarted = p.turnStarted(ctx, handle)
	rec.Elapsed = p.now().Sub(start)
	return rec
}

// turnStarted looks, for a short while after a write, for the agent showing a running turn. The write's own answer says
// nothing about the agent: only its screen does.
func (p *Port) turnStarted(ctx context.Context, handle string) bool {
	wait := p.TurnWait
	if wait <= 0 {
		wait = DefaultTurnWait
	}
	until := p.now().Add(wait)
	for {
		if sc := p.ReadScreen(ctx, handle); sc != nil {
			if live, _ := orcaterm.IdleProofAt(sc, orcaterm.ScreenAgentFamily(sc), p.now()); live == orcaterm.Busy {
				return true
			}
		}
		if ctx.Err() != nil || !p.now().Before(until) {
			return false
		}
		if p.sleep(ctx, turnPoll) != nil {
			return false
		}
	}
}

// hasControl says text holds a control character (a newline, an escape, a Ctrl-C): none may be typed.
func hasControl(text string) bool {
	for _, r := range text {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return true
		}
	}
	return false
}

// agentRuns says the process h names is still a known agent on h's tty.
func (p *Port) agentRuns(ctx context.Context, h Handle) bool {
	procs, err := p.Census.Procs(ctx)
	if err != nil {
		return false
	}
	for _, pr := range procs {
		if pr.PID == h.PID {
			// A stopped agent (Ctrl-Z) is a shell's job, not the tab's foreground: text typed then runs as a shell command.
			return pr.TTY == h.TTY && FamilyOf(pr.Command) != "" && pr.Foreground
		}
	}
	return false
}
