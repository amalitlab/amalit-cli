package hostpoller

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
)

// cli#4692: while the server answers ACCOUNT_SUSPENDED the host poller neither calls at full speed nor ends: it
// says so once, looks again no faster than once a minute, relaunches nothing and reports nothing crashed, and
// returns to its own pace on the first good answer.

func suspended4692() error {
	return api.MapError(&graphql.HTTPError{StatusCode: 403, Response: graphql.Response{Errors: gqlerror.List{{
		Message: "account suspended", Extensions: map[string]any{"code": "ACCOUNT_SUSPENDED"}}}}})
}

// runSuspended4692 runs the poller against a server that is suspended for the first `bad` check-ins, then well;
// a fake clock records each wait and ends the run after `waits` of them.
func runSuspended4692(t *testing.T, bad, waits int) (slept []time.Duration, calls int, logs []Event, err error) {
	t.Helper()
	p, srv, _ := testPoller(t)
	p.emit = func(e Event) { logs = append(logs, e) }
	// The platform path's own refusal is the one a mapped error takes; a file poller's Register carries it too.
	srv.registerErr = fmt.Errorf("registering: %w", suspended4692())
	p.Fatal = func(e error) bool { return api.IsAccountSuspended(e) } // what the exit-8 rule does on a real host
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		srv.mu.Lock()
		if len(slept) >= bad {
			srv.registerErr = nil
		}
		srv.mu.Unlock()
		if len(slept) >= waits {
			cancel()
			return context.Canceled
		}
		return nil
	}
	err = p.Run(ctx)
	srv.mu.Lock()
	calls = len(srv.regs)
	srv.mu.Unlock()
	return
}

func TestPollerWaitsOutASuspensionAtOncePerMinuteAtMost4692(t *testing.T) {
	slept, _, _, err := runSuspended4692(t, 3, 6)
	if err != nil {
		t.Fatalf("a suspension must not end the run (exit 8 is fatal for any other refusal): %v", err)
	}
	if len(slept) < 3 {
		t.Fatalf("waits %v", slept)
	}
	for i := 0; i < 3; i++ {
		if slept[i] < time.Minute {
			t.Errorf("wait %d while suspended was %v, want at least 1m", i, slept[i])
		}
	}
	for i := 3; i < len(slept); i++ {
		if slept[i] != 30*time.Second {
			t.Errorf("wait %d after the lift was %v, want the poll interval of 30s", i, slept[i])
		}
	}
}

func TestPollerSaysSuspendedOnceNotAnErrorEachCycle4692(t *testing.T) {
	_, _, logs, _ := runSuspended4692(t, 4, 7)
	said, errs, resumed := 0, 0, 0
	for _, e := range logs {
		switch e.Kind {
		case "account-suspended":
			said++
		case "account-resumed":
			resumed++
		case "error":
			errs++
		}
	}
	if said != 1 || errs != 0 || resumed != 1 {
		t.Fatalf("suspended said %d (want 1), error events %d (want 0), resumed %d (want 1): %+v", said, errs, resumed, logs)
	}
}

func TestPollerCallsAreBoundedWhileSuspendedAndResumeWithoutARestart4692(t *testing.T) {
	// 10 minutes of fake time suspended = 10 waits of one minute = at most 11 check-ins, not 20 at 30s.
	slept, calls, _, _ := runSuspended4692(t, 10, 12)
	var total time.Duration
	for _, d := range slept[:10] {
		total += d
	}
	if total < 10*time.Minute {
		t.Fatalf("ten suspended waits add to %v", total)
	}
	if calls != 12 {
		t.Fatalf("%d check-ins over 12 waits: the run must keep going and call again after the lift", calls)
	}
}

func TestPollerStillEndsOnAnOrdinaryExit8Refusal4692(t *testing.T) {
	p, srv, _ := testPoller(t)
	srv.registerErr = fmt.Errorf("registering: %w", api.MapError(gqlerrFor4692("FORBIDDEN")))
	p.Fatal = func(error) bool { return true }
	p.sleep = func(context.Context, time.Duration) error { return errors.New("must not sleep") }
	if err := p.Run(context.Background()); err == nil {
		t.Fatal("a plain FORBIDDEN is still fatal")
	}
}

func gqlerrFor4692(code string) error {
	return gqlerror.List{{Message: "no", Extensions: map[string]any{"code": code}}}
}

// BLIND F3: while suspended nothing is collected, launched, or reported as a crash.
func TestPollerLaunchesAndCollectsNothingWhileSuspended4692(t *testing.T) {
	p, srv, host := testPoller(t)
	var logs []Event
	p.emit = func(e Event) { logs = append(logs, e) }
	srv.registerErr = fmt.Errorf("registering: %w", suspended4692())
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	p.sleep = func(context.Context, time.Duration) error {
		if n++; n >= 4 {
			cancel()
			return context.Canceled
		}
		return nil
	}
	_ = p.Run(ctx)
	srv.mu.Lock()
	collects, reports := srv.collects, len(srv.reports)
	srv.mu.Unlock()
	host.mu.Lock()
	launches := len(host.launches)
	host.mu.Unlock()
	if collects != 0 || reports != 0 || launches != 0 {
		t.Fatalf("collected %d, reported %d, launched %d while suspended; want none", collects, reports, launches)
	}
	for _, e := range logs {
		if e.Kind != "account-suspended" {
			t.Errorf("only the one suspended notice is expected, got %+v", e)
		}
	}
}

// BLIND F5: a host's own interval longer than the floor is kept, not cut to a minute.
func TestPollerKeepsALongerOwnIntervalWhileSuspended4692(t *testing.T) {
	p, srv, _ := testPoller(t)
	p.startCfg.PollIntervalSeconds = 300
	srv.registerErr = fmt.Errorf("registering: %w", suspended4692())
	ctx, cancel := context.WithCancel(context.Background())
	var slept []time.Duration
	p.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		cancel()
		return context.Canceled
	}
	_ = p.Run(ctx)
	if len(slept) != 1 || slept[0] != 5*time.Minute {
		t.Fatalf("slept %v, want the host's own 5m", slept)
	}
}
