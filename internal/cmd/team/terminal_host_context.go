package team

import (
	"context"
	"sync"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/api/lists"
)

// cli#3787 (epic hadron-server#6399). The server keeps the stored terminal
// report, and so does `--json`; what changes is the TERMINAL label and the
// all-stale note, which a report from a host the worker left (or from a host
// that runs no sweep) would otherwise make untrue. A display rule only
// (cor:agt:070:08 keeps the report for the platform start): nothing here is
// sent to the server beyond reads the viewer may already make.
//
// Every read is advisory and fail-soft: one that fails, is refused or answers
// null leaves its question UNKNOWN, and an unknown answer keeps today's label
// rather than guessing.

// terminalKind is what the host context says a report is.
type terminalKind int

const (
	// terminalShown: the report reads as today (fresh status, or stale).
	terminalShown terminalKind = iota
	// terminalLeftHost: the report is from a host the worker is not assigned to.
	// It reads like no report.
	terminalLeftHost
	// terminalNoSweep: a stale report from a host that runs no sweep.
	terminalNoSweep
)

// noSweepLabel is the TERMINAL cell for a host that runs no sweep. The words
// are shared with the portal's roster (hadron-portal#3290).
const noSweepLabel = "no sweep"

// terminalHostContext is what was learned about the App's hosts. The zero
// value knows nothing, so every report is shown as today.
type terminalHostContext struct {
	// listed is host id -> the worker ids that host runs; nil when unknown.
	// Under hostSetupSource SERVER these are the assignments, under HOST the
	// registrations' worker lists.
	listed map[string]map[string]bool
	// sweepOff is true only when sweepMode was READ as OFF. A withheld (null)
	// mode is unknown, never OFF.
	sweepOff bool
	// ran is host id -> whether the server recorded a sweep run for it; a host
	// absent from the map is unknown.
	ran map[string]bool
	// degraded is true when any read this label depends on failed or was
	// refused (Peter's ruling on cli#3796 LOCAL F1): the label then stays
	// exactly what it is today for every report, even where another read
	// succeeded and points to no sweep or to a host the worker left. A
	// sweepMode that reads null WITHOUT an error is withheld, not failed.
	degraded bool
}

// terminalRef names one report to judge: whose it is and which host sent it.
type terminalRef struct {
	WorkerID string
	Terminal *workerTerminalDTO
}

// classify says what the context makes of a worker's report. A nil report, a
// report with no host and an unknown answer are all shown as today.
func (c *terminalHostContext) classify(workerID string, t *workerTerminalDTO, now time.Time) terminalKind {
	if c == nil || c.degraded || t == nil || t.Host == nil {
		return terminalShown
	}
	if c.listed != nil && !c.listed[t.Host.ID][workerID] {
		return terminalLeftHost
	}
	// no sweep replaces stale only: a fresh report is never hidden.
	if terminalStale(t.CheckedAt, now) {
		if c.sweepOff {
			return terminalNoSweep
		}
		if ran, known := c.ran[t.Host.ID]; known && !ran {
			return terminalNoSweep
		}
	}
	return terminalShown
}

// label is the TERMINAL cell for a worker's report under the context.
func (c *terminalHostContext) label(workerID string, t *workerTerminalDTO, now time.Time) string {
	switch c.classify(workerID, t, now) {
	case terminalLeftHost:
		return terminalLabel(nil, now)
	case terminalNoSweep:
		return noSweepLabel
	}
	return terminalLabel(t, now)
}

// detail is `worker get`'s terminal line under the context.
func (c *terminalHostContext) detail(workerID string, t *workerTerminalDTO, now time.Time) string {
	switch c.classify(workerID, t, now) {
	case terminalLeftHost:
		return terminalDetail(nil, now)
	case terminalNoSweep:
		return terminalDetailWithLabel(t, noSweepLabel)
	}
	return terminalDetail(t, now)
}

// loadTerminalHostContext reads what the labels need for the given reports,
// concurrently. It reads nothing when no report carries a host, and reads the
// sweep facts only for a host whose report is stale and still listed (a fresh
// report, or one already ignored, is not asked about).
func loadTerminalHostContext(ctx context.Context, client graphql.Client, appRef string, refs []terminalRef, now time.Time) *terminalHostContext {
	c := &terminalHostContext{}
	found := false
	for _, r := range refs {
		if r.Terminal != nil && r.Terminal.Host != nil {
			found = true
			break
		}
	}
	if !found || appRef == "" {
		return c
	}

	// Step 1: who each host runs.
	c.listed = readListedWorkers(ctx, client, appRef)
	if c.listed == nil {
		c.degraded = true
		return c
	}

	// Step 2: the sweep facts. A report needs them when it is stale on a host
	// the worker is listed on (no sweep) or from a host the worker left (the
	// left-host call is withheld if a sweep read fails); a fresh report from
	// a listed host is never altered, so it asks for nothing.
	needHosts := map[string]bool{}
	for _, r := range refs {
		if r.Terminal == nil || r.Terminal.Host == nil || c.listed == nil {
			continue
		}
		listed := c.listed[r.Terminal.Host.ID][r.WorkerID]
		if !listed || terminalStale(r.Terminal.CheckedAt, now) {
			needHosts[r.Terminal.Host.ID] = true
		}
	}
	if len(needHosts) == 0 {
		return c
	}
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	c.ran = map[string]bool{}
	wg.Add(1)
	go func() {
		defer wg.Done()
		off, ok := readSweepOff(ctx, client, appRef)
		mu.Lock()
		c.sweepOff = off
		c.degraded = c.degraded || !ok
		mu.Unlock()
	}()
	for host := range needHosts {
		wg.Add(1)
		go func(host string) {
			defer wg.Done()
			ran, known := readHostRan(ctx, client, appRef, host)
			mu.Lock()
			if known {
				c.ran[host] = ran
			} else {
				c.degraded = true
			}
			mu.Unlock()
		}(host)
	}
	wg.Wait()
	return c
}

// readListedWorkers is host id -> the workers it runs, per the App's
// hostSetupSource; nil when it cannot be told.
func readListedWorkers(ctx context.Context, client graphql.Client, appRef string) map[string]map[string]bool {
	setup, err := gen.TeamHostSetup(ctx, client, appRef, nil)
	if err != nil || setup == nil || setup.HostSetup == nil {
		return nil
	}
	listed := map[string]map[string]bool{}
	add := func(host, worker string) {
		if listed[host] == nil {
			listed[host] = map[string]bool{}
		}
		listed[host][worker] = true
	}
	switch setup.HostSetup.Source {
	case gen.HostSetupSourceServer:
		// The schema says assignments is non-null, but an absent list is
		// unknown, never an authoritative empty one (nothing assigned would
		// make every report "from a host the worker left").
		if setup.HostSetup.Assignments == nil {
			return nil
		}
		for _, a := range setup.HostSetup.Assignments {
			if a != nil {
				add(a.HostId, a.WorkerId)
			}
		}
	case gen.HostSetupSourceHost:
		regs, err := gen.HostRegistrations(ctx, client, appRef)
		if err != nil || regs == nil || regs.HostRegistrations == nil {
			return nil
		}
		for _, h := range regs.HostRegistrations {
			if h == nil {
				continue
			}
			if listed[h.HostId] == nil {
				listed[h.HostId] = map[string]bool{}
			}
			for _, w := range h.Workers {
				if w != nil {
					add(h.HostId, w.WorkerId)
				}
			}
		}
	default:
		return nil
	}
	return listed
}

// readSweepOff reads whether the App's sweepMode is OFF. ok is false when the
// read failed or was refused; a null mode (withheld from the viewer) is a
// successful read that is never OFF.
func readSweepOff(ctx context.Context, client graphql.Client, appRef string) (off, ok bool) {
	r, err := gen.GetAppSweepMode(ctx, client, appRef)
	if err != nil || r == nil || r.App == nil {
		return false, false
	}
	return r.App.SweepMode != nil && *r.App.SweepMode == gen.SweepModeOff, true
}

// readHostRan says whether the server recorded a sweep run for the host.
// known is false when the read failed or answered null; HOST_NOT_FOUND (a host
// with neither a registration nor a run) is a real answer: no run.
func readHostRan(ctx context.Context, client graphql.Client, appRef, host string) (ran, known bool) {
	one := 1
	r, err := lists.HostSweepRuns(ctx, client, appRef, host, &one)
	if err != nil {
		if api.OnlyErrorCodes(err, "HOST_NOT_FOUND") {
			return false, true
		}
		return false, false
	}
	if r == nil || r.HostSweepRuns == nil {
		return false, false
	}
	return len(r.HostSweepRuns) > 0, true
}
