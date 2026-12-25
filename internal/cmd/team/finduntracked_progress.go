package team

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// phaseLog is find-untracked's progress on stderr (cli#4496). The command used to
// print nothing until it ended, so a caller could not tell a slow reconcile from a
// hang, nor from the feed lock's wait (one run reconciles a feed at a time).
//
// It prints one line when a phase starts, one per page read, and one at the end
// with the elapsed time, each prefixed "find-untracked: " and always on stderr, also
// under --json: stdout stays the result alone. A line carries only what the CLI
// knows. It never says how many repositories the adapter reads or how many tasks
// are to be reconciled: the first exists only in the adapter's configuration, the
// second is not known until the feed is read, and neither belongs to the contract.
//
// Every method is a no-op on a nil receiver, so code that can run without a
// find-untracked run around it (the reconcile pass has its own tests) needs no check.
// phaseLog is used from the run's single goroutine only: the runner and the adapter calls return to it
// before the next phase starts, so it takes no lock.
type phaseLog struct {
	w     io.Writer
	now   func() time.Time
	start time.Time
	// order is the phases in the order they were first entered; spent is the time each took.
	order []string
	spent map[string]time.Duration
	// cur is the phase being timed, curSince when it began, and curWhat how the run says it
	// ("listing from adapter x"), kept for the line that tells where an interrupt struck.
	cur, curWhat string
	// failed is where the run failed when that is not the phase it ended in: a refused adapter call of the
	// reconcile pass is only reported once the list has run, and an interrupt in the pass makes every later
	// step fail in its turn. The first such failure is the one that says where the run stopped.
	failed   string
	curSince time.Time
}

// Phase names: short, stable, and the words of the closing line's breakdown.
const (
	phaseDescribe  = "describe"
	phaseLock      = "lock"
	phaseReconcile = "reconcile"
	phaseList      = "list"
	phaseHeld      = "held"
	phaseClaim     = "claim"
)

const progressPrefix = "find-untracked: "

func newPhaseLog(w io.Writer) *phaseLog {
	return &phaseLog{w: w, now: time.Now, start: time.Now(), spent: map[string]time.Duration{}}
}

type phaseLogKey struct{}

func withPhaseLog(ctx context.Context, p *phaseLog) context.Context {
	return context.WithValue(ctx, phaseLogKey{}, p)
}

// phaseLogOf is the run's log, or nil (every method then does nothing).
func phaseLogOf(ctx context.Context) *phaseLog {
	p, _ := ctx.Value(phaseLogKey{}).(*phaseLog)
	return p
}

func (p *phaseLog) line(format string, args ...any) {
	_, _ = fmt.Fprintf(p.w, progressPrefix+format+"\n", args...)
}

// stop closes the phase being timed.
func (p *phaseLog) stop() {
	if p.cur == "" {
		return
	}
	p.spent[p.cur] += p.now().Sub(p.curSince)
	p.cur, p.curWhat = "", ""
}

// enter starts a phase and says what it is doing, in words already safe for a terminal.
func (p *phaseLog) enter(phase, what string) {
	if p == nil {
		return
	}
	p.stop()
	if _, seen := p.spent[phase]; !seen {
		p.order = append(p.order, phase)
		p.spent[phase] = 0
	}
	p.cur, p.curWhat, p.curSince = phase, what, p.now()
	p.line("%s", what)
}

// switchTo changes the phase being timed without a line of its own: the page lines
// already say what the run is doing, and one per phase change would triple them.
func (p *phaseLog) switchTo(phase, what string) {
	if p == nil {
		return
	}
	p.stop()
	if _, seen := p.spent[phase]; !seen {
		p.order = append(p.order, phase)
		p.spent[phase] = 0
	}
	p.cur, p.curWhat, p.curSince = phase, what, p.now()
}

// progress is one line inside the current phase (a page read).
func (p *phaseLog) progress(format string, args ...any) {
	if p == nil {
		return
	}
	p.line(format, args...)
}

// where is how the run was occupied when it was asked, for the error of an interrupt.
func (p *phaseLog) where() string {
	if p == nil {
		return ""
	}
	if p.failed != "" {
		return p.failed
	}
	return p.curWhat
}

// failedIn records where the run failed, when the phase it is in (or ended in) is not it.
func (p *phaseLog) failedIn(what string) {
	if p == nil || p.failed != "" {
		return
	}
	p.failed = what
}

// idle ends the timing of the current phase and leaves none: the work the run was doing is done, so a
// failure reported after this (the pass's refused call, reported at the end) is not blamed on it.
func (p *phaseLog) idle() {
	if p == nil {
		return
	}
	p.stop()
}

// elapsed rounds so a short phase still reads as something and a long one is not noise.
func elapsed(d time.Duration) string {
	if d < 10*time.Second {
		return d.Round(100 * time.Millisecond).String()
	}
	return d.Round(time.Second).String()
}

// finish prints the run's closing line: how long it took and where the time went, or
// where it stopped. err is the run's result.
func (p *phaseLog) finish(err error) {
	if p == nil {
		return
	}
	at := p.where()
	p.stop()
	total := p.now().Sub(p.start)
	parts := ""
	for i, ph := range p.order {
		if i > 0 {
			parts += ", "
		}
		parts += ph + " " + elapsed(p.spent[ph])
	}
	if parts != "" {
		parts = " (" + parts + ")"
	}
	if err != nil {
		if at != "" {
			p.line("stopped after %s while %s%s", elapsed(total), at, parts)
			return
		}
		p.line("stopped after %s%s", elapsed(total), parts)
		return
	}
	p.line("done in %s%s", elapsed(total), parts)
}

// nameInterrupt makes an interrupt's error say what the run was doing. The exit code stays 6 and the
// error it wraps stays reachable (errors.Is, errors.As); only the message of a bare "interrupted" gains the phase.
func nameInterrupt(err error, where string) error {
	if err == nil || where == "" {
		return err
	}
	var ee *exitcode.CodedError
	if !errors.As(err, &ee) || ee.Code != exitcode.Cancelled || ee.Error() != "interrupted" {
		return err
	}
	return exitcode.New(exitcode.Cancelled, &interruptedIn{where: where, err: ee})
}

type interruptedIn struct {
	where string
	err   error
}

func (e *interruptedIn) Error() string { return "interrupted while " + e.where }
func (e *interruptedIn) Unwrap() error { return e.err }
