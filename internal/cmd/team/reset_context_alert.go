package team

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// hadron-cli#4576 (phase 6 of #4575): a reset that cannot finish is never silent. It says so once, in team chat, to the
// host manager: the worker's name, the reason code, and nothing from any screen.

// hostManagerRole is the roster role the post is addressed to.
const hostManagerRole = "host-manager"

// resetAlertBody is the one chat post: one line, the mention first, the worker, the reason code.
func resetAlertBody(worker, manager, reason string) string {
	to := "host manager"
	if manager != "" {
		to = "@" + manager
	}
	return fmt.Sprintf("%s: reset-context for %s did not finish (reason: %s). Check that worker's terminal on its host and `amalit team session reset-context --status`.", to, worker, reason)
}

// postResetAlert is the post itself, a variable so a test sees it and posts nothing: the app, the session that posts, and
// the text.
var postResetAlert = func(ctx context.Context, f *cmdutil.Factory, appRef, sessionRef, text string) error {
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	if _, err := gen.CreateTeamChatMessage(ctx, client, appRef, text, nil, optStr(sessionRef)); err != nil {
		return api.MapError(err)
	}
	return nil
}

// manager names the host manager in the roster, "" when none is found (the post then says "host manager" unaddressed).
var rosterHostManager = func(ctx context.Context, f *cmdutil.Factory, appRef string) string {
	client, err := f.GraphQLClient()
	if err != nil {
		return ""
	}
	rows, err := scanWorkerRoster(ctx, client, appRef)
	if err != nil {
		return ""
	}
	for _, w := range rows {
		if w.Role != nil && *w.Role == hostManagerRole && w.RetiredAt == nil {
			return w.Slug
		}
	}
	return ""
}

// alertHostManager posts the one alert as the bound worker. It is best effort and says nothing on failure: the status
// record (--status) already holds the outcome, and a second try would be a second post. No binding, no post.
func alertHostManager(ctx context.Context, f *cmdutil.Factory, reason string) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b, _, err := readBindingFile(ctx)
	if err != nil || b == nil || b.SessionID == "" || b.AppID == "" {
		return
	}
	if checkBindingServer(f, b) != nil {
		return
	}
	name := strings.TrimSpace(b.WorkerName)
	if name == "" {
		name = "a worker"
	}
	_ = postResetAlert(ctx, f, b.AppID, b.SessionID, resetAlertBody(name, rosterHostManager(ctx, f, b.AppID), reason))
}

// ---- the terminal check retries, then says so once ----

const (
	precheckBudget  = 15 * time.Minute
	precheckFirst   = 5 * time.Second
	precheckBackoff = time.Minute
)

// precheck is the retry's seams: its budget (zero: no retry), its sleep, the clock, and the post.
var precheck = struct {
	budget time.Duration
	sleep  func(context.Context, time.Duration) error
	now    func() time.Time
	alert  func(ctx context.Context, f *cmdutil.Factory, reason string)
}{budget: precheckBudget, sleep: sleepCtx, now: time.Now, alert: alertHostManager}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// SetPrecheckForTest replaces the pre-check retry's budget, sleep and alert and returns a restore func. TESTS ONLY.
func SetPrecheckForTest(budget time.Duration, sleep func(context.Context, time.Duration) error, alert func(reason string)) func() {
	old := precheck
	precheck.budget, precheck.sleep = budget, sleep
	precheck.alert = func(_ context.Context, _ *cmdutil.Factory, reason string) {
		if alert != nil {
			alert(reason)
		}
	}
	return func() { precheck = old }
}

// permanentRefusal: waiting cannot change it (no terminal, no binding, no clear on this platform).
func permanentRefusal(reason string) bool {
	switch reason {
	case refusalNoTerminal, refusalNoBinding, refusalUnsupported:
		return true
	}
	return false
}

// clearTerminalWithRetry is clearTerminal, asked again with backoff while the refusal can pass (a draft being written, a
// menu, Orca not answering, a screen not yet recognized), for at most the budget. Whatever refusal stands at the end
// is the one refused, after exactly one post to the host manager; a refusal that waiting cannot change posts at once.
// Nothing is written before it returns, and a terminal that passes the check passes with no post.
func clearTerminalWithRetry(ctx context.Context, f *cmdutil.Factory, noCheck bool) (string, string) {
	return retryClearTerminal(ctx, f, func() (string, string) { return clearTerminal(ctx, f, noCheck) })
}

// retryClearTerminal is the loop, with the check named so a test can script it.
func retryClearTerminal(ctx context.Context, f *cmdutil.Factory, check func() (string, string)) (string, string) {
	start := precheck.now()
	wait := precheckFirst
	for {
		handle, reason := check()
		if reason == "" {
			return handle, ""
		}
		if permanentRefusal(reason) || precheck.budget <= 0 || !precheck.now().Add(wait).Before(start.Add(precheck.budget)) {
			if precheck.budget > 0 || permanentRefusal(reason) {
				precheck.alert(ctx, f, reason)
			}
			return "", reason
		}
		if err := precheck.sleep(ctx, wait); err != nil {
			return "", reason
		}
		wait = min(wait*2, precheckBackoff)
	}
}
