package cmdutil

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gqltypes"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
	"github.com/spf13/pflag"
)

// noTask is the task a write names to say that it followed none.
const noTask = "none"

// ClaimHelp is what every command with the claim flags says about them.
const ClaimHelp = `To say that no task was followed, pass --authored-with none with
--authored-reason <text> and no revision. A reason may also go with a named
task. The reason is shown to every reader of the node, and is stored as plain
text even in an encrypted memory, so keep secrets out of it.

With none of the three flags, the task set for this worktree with
` + "`hadron task use`" + ` is sent, if there is one. Any of the flags replaces it.

On a node whose rule names an author task, ` + "`none`" + ` counts as no claim: the write
is refused AUTHORING_ATTESTATION_MISSING. A worker session may name only a task
on its Agent's list (` + "`hadron agent tasks list <agent>`" + `).`

// AddClaimFlags adds the flags ClaimFromFlags reads.
func AddClaimFlags(flags *pflag.FlagSet) {
	flags.String("authored-with", "", "task URN or id used to author the write (pair with --authored-revision), or none (with --authored-reason)")
	flags.Int("authored-revision", 0, "the revision of that task you read (not with none)")
	flags.String("authored-reason", "", "why: required with none, optional with a task; readers of the node see it")
}

// ClaimFromFlags is the claim the flags state, nil when none is given. It refuses
// what can be judged without the server; no refusal shows a flag's value. None
// without a reason is the server's to refuse (TASK_USED_NONE_NEEDS_REASON), as is
// a reason that is too long.
func ClaimFromFlags(flags *pflag.FlagSet) (*gqltypes.AuthoredWithInput, error) {
	taskSet, revSet, reasonSet := flags.Changed("authored-with"), flags.Changed("authored-revision"), flags.Changed("authored-reason")
	task, _ := flags.GetString("authored-with")
	task = strings.TrimSpace(task)
	rev, _ := flags.GetInt("authored-revision")
	reason, _ := flags.GetString("authored-reason")
	switch {
	case !taskSet && !revSet && !reasonSet:
		return nil, nil
	case !taskSet && !revSet:
		return nil, exitcode.Newf(exitcode.Usage, "--authored-reason needs --authored-with (a task, or none); nothing was requested")
	case reasonSet && strings.TrimSpace(reason) == "":
		return nil, exitcode.Newf(exitcode.Usage, "--authored-reason was empty (an unset variable?); nothing was requested")
	case task == noTask && revSet:
		return nil, exitcode.Newf(exitcode.Usage, "--authored-with none takes no --authored-revision; nothing was requested")
	case task != noTask && taskSet != revSet:
		return nil, exitcode.Newf(exitcode.Usage, "pass both --authored-with and --authored-revision, or neither (only --authored-with none takes no revision); nothing was requested")
	case task == "" || int64(rev) < math.MinInt32 || int64(rev) > math.MaxInt32:
		return nil, exitcode.Newf(exitcode.Usage, "--authored-with must name a task and --authored-revision must be a GraphQL integer")
	}
	claim := &gqltypes.AuthoredWithInput{Task: task}
	if revSet {
		claim.Revision = &rev
	}
	if reasonSet {
		claim.Reason = &reason
	}
	return claim, nil
}

// Claim is the claim a command's node writes send: the flags' when any of them is
// given, else the one `hadron task use` recorded for this worktree, which
// fromTaskUse reports. The two are never combined.
func (f *Factory) Claim(ctx context.Context, flags *pflag.FlagSet) (claim *gqltypes.AuthoredWithInput, fromTaskUse bool, err error) {
	return ClaimOr(ctx, flags, f.TaskUseClaim)
}

// ClaimOr is Claim with the recorded claim read by taskUse (nil: there is none).
func ClaimOr(ctx context.Context, flags *pflag.FlagSet, taskUse func(context.Context) *gqltypes.AuthoredWithInput) (claim *gqltypes.AuthoredWithInput, fromTaskUse bool, err error) {
	claim, err = ClaimFromFlags(flags)
	if err != nil || claim != nil || taskUse == nil {
		return claim, false, err
	}
	claim = taskUse(ctx)
	return claim, claim != nil, nil
}

type authoredWithKey struct{}

// WithAuthoredWith carries the caller's claim through multi-write commands.
func WithAuthoredWith(ctx context.Context, claim *gqltypes.AuthoredWithInput) context.Context {
	if claim != nil && claim.Reason != nil {
		ctx = api.WithClaimReason(ctx, *claim.Reason)
	}
	return context.WithValue(ctx, authoredWithKey{}, claim)
}

// AuthoredWith returns the claim the caller stated, by flag or `hadron task use`;
// it is never inferred from a role or content.
func AuthoredWith(ctx context.Context) *gqltypes.AuthoredWithInput {
	claim, _ := ctx.Value(authoredWithKey{}).(*gqltypes.AuthoredWithInput)
	return claim
}

// AuthoredWithRecovery supplies task/load advice for a partial-write warning.
// It deliberately offers no retry fragment: repeating the original write may
// duplicate work that has already committed.
func AuthoredWithRecovery(err error) string {
	d := api.AuthoringAttestationDetails(err)
	if d == nil || d["taskAccess"] != "READABLE" {
		return ""
	}
	task, _ := d["task"].(string)
	if task == "" {
		task, _ = d["taskId"].(string)
	}
	text := fmt.Sprintf("Required task: %s, revision %v", output.SafeLine(task, 512), d["taskRevision"])
	if load, ok := d["load"].(map[string]any); ok {
		if cli, ok := load["cli"].(string); ok && cli != "" {
			text += "\nLoad: " + output.SafeLine(cli, 2048)
		}
	}
	return text
}
