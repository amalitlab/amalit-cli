package team

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// cli#4578 part 3: a refusal the agent cannot cure by waiting is reported, once.
//
// `draft` and `menu_or_question` mean a person is there: nothing is posted. `unrecognized`, `probe_failed`,
// `orca_unreachable` and `no_terminal` mean no amount of waiting will let this worker reset itself, and an agent that
// is refused in silence has no way to get help: so the command posts one line to team chat, naming the worker and the
// reason code (never screen text) and addressed to the worker it reports to. At most once an hour per worker and reason;
// a post that fails is not retried, and never changes the refusal the agent is given.

const (
	resetNoticeFile = "hadron-team-reset-notice.json"
	// resetNoticeEvery is the least time between two posts for one worker and one reason.
	resetNoticeEvery = time.Hour
)

// uncurableRefusal says whether waiting cannot cure a refusal reason.
func uncurableRefusal(reason string) bool {
	switch reason {
	case "unrecognized", refusalProbe, refusalOrca, refusalNoTerminal, refusalGrantTerminal, refusalGrantITerm2:
		return true
	}
	return false
}

// resetNotices is the record of the last post for each reason, beside the binding.
type resetNotices struct {
	Version int                  `json:"version"`
	Last    map[string]time.Time `json:"last"`
}

// claimResetNotice records that a post for reason is being made now, and says whether it may be: false when one went
// out inside the last hour. The record is written before the post, so a failing post is not retried in a loop.
func claimResetNotice(loc bindingLoc, reason string, now time.Time) bool {
	allowed := false
	_ = withBindingLockAt(loc, func(h cacheHandle) error {
		var n resetNotices
		if raw, err := h.readFile(resetNoticeFile); err == nil {
			_ = json.Unmarshal(raw, &n)
		}
		if n.Last == nil {
			n = resetNotices{Version: 1, Last: map[string]time.Time{}}
		}
		if last, ok := n.Last[reason]; ok && now.Sub(last) < resetNoticeEvery && !now.Before(last) {
			return nil
		}
		n.Last[reason] = now.UTC()
		if err := writeHandleJSON(h, resetNoticeFile, n); err != nil {
			return nil // a record that cannot be written is no licence to post every time
		}
		allowed = true
		return nil
	})
	return allowed
}

// postResetNotice is the one post, as a variable only so a test stands in for the server.
var postResetNotice = func(ctx context.Context, f *cmdutil.Factory, b *binding, text string) error {
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	scope, err := resolveTeamAppScope(ctx, f, b)
	if err != nil {
		return err
	}
	_, err = gen.CreateTeamChatMessage(ctx, client, scope.Ref, text, nil, optStr(b.SessionID))
	return err
}

// reportsToName is the worker b's worker reports to, "" when none or unreadable.
var reportsToName = func(ctx context.Context, f *cmdutil.Factory, b *binding) string {
	client, err := f.GraphQLClient()
	if err != nil {
		return ""
	}
	w, err := gen.GetWorker(ctx, client, b.WorkerID)
	if err != nil || w.Worker == nil || w.Worker.ReportsTo == nil {
		return ""
	}
	return w.Worker.ReportsTo.DisplayName
}

// noteUncurableRefusal posts the line when reason is one waiting cannot cure and none went out inside the hour. Best
// effort, with its own short bound: it never changes the refusal, and says nothing on stdout.
func noteUncurableRefusal(ctx context.Context, f *cmdutil.Factory, reason string) {
	if !uncurableRefusal(reason) {
		return
	}
	defer func() { _ = recover() }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, _, err := readBindingFile(ctx)
	if err != nil || b == nil || b.SessionID == "" || b.WorkerID == "" {
		return
	}
	loc, err := locateBinding(ctx, false)
	if err != nil || !claimResetNotice(loc, reason, time.Now()) {
		return
	}
	text := fmt.Sprintf("%s cannot reset its context: the reset was refused (%s) and waiting will not change that. It typed nothing and wrote nothing; the agent is on its full context.", b.WorkerName, reason)
	if who := reportsToName(ctx, f, b); who != "" {
		text = "@" + who + " " + text
	}
	if err := postResetNotice(ctx, f, b, text); err != nil {
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: the refusal could not be posted to team chat (%v)\n", err)
	}
}
