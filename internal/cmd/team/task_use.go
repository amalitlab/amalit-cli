package team

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/hadron-memory/hadron-cli/internal/api/gqltypes"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// TaskUseClaim is the claim `hadron task use` recorded for this worktree's worker
// session, or nil (cli#3749). A write sends it on the terms on which it carries
// the session (AuthoredWriteContext): the binding's server and App. Otherwise the
// write is the person's, who stated no claim. The revision is the recorded one,
// never looked up. Only an App given as something other than the binding's own id
// takes a request, and only when a default is set.
func TaskUseClaim(f *cmdutil.Factory) func(context.Context) *gqltypes.AuthoredWithInput {
	return func(ctx context.Context) *gqltypes.AuthoredWithInput {
		claim, b := sessionTaskUse(ctx, f)
		if claim == nil {
			return nil
		}
		app, err := f.App()
		if err != nil {
			return nil
		}
		if app != "" {
			if same, err := bindingsAppIdentity(ctx, f, app, b.AppID); err != nil || !same {
				return nil
			}
		}
		return claim
	}
}

// sessionTaskUse is the recorded claim and its binding, whatever the App: for the
// checkpoint writes, which always go out in the bound session. No request.
func sessionTaskUse(ctx context.Context, f *cmdutil.Factory) (*gqltypes.AuthoredWithInput, *binding) {
	b, _, err := readBindingFile(ctx)
	if err != nil || b == nil || b.TaskUse == nil {
		return nil, nil
	}
	if server, err := f.Server(); err != nil || server != b.Server {
		return nil, nil
	}
	revision := b.TaskUse.Revision
	return &gqltypes.AuthoredWithInput{Task: b.TaskUse.Task, Revision: &revision}, b
}

// checkpointClaim is Factory.Claim for shed and reset-context.
func checkpointClaim(ctx context.Context, f *cmdutil.Factory, flags *pflag.FlagSet) (*gqltypes.AuthoredWithInput, bool, error) {
	return cmdutil.ClaimOr(ctx, flags, func(ctx context.Context) *gqltypes.AuthoredWithInput {
		claim, _ := sessionTaskUse(ctx, f)
		return claim
	})
}

// taskUseLine is how whoami and recover show the default to a context that did
// not set it.
func taskUseLine(u taskUse) string {
	return fmt.Sprintf("task used: %s, revision %d (node writes here say they followed it; `hadron task use --clear` removes it)", output.SafeLine(u.Task, 512), u.Revision)
}

// taskUseDTO is the --json shape of set, show and clear.
type taskUseDTO struct {
	Task      *string `json:"task"`
	Revision  *int    `json:"revision"`
	SessionID *string `json:"sessionId"`
	Cleared   bool    `json:"cleared"`
}

func taskUseOf(b *binding) taskUseDTO {
	d := taskUseDTO{}
	if b == nil {
		return d
	}
	d.SessionID = &b.SessionID
	if b.TaskUse != nil {
		d.Task, d.Revision = &b.TaskUse.Task, &b.TaskUse.Revision
	}
	return d
}

// NewCmdTaskUse is `hadron task use`. It is here because the default is a field
// of the session binding, which this package owns; the root adds it to `task`.
func NewCmdTaskUse(f *cmdutil.Factory) *cobra.Command {
	var revision int
	var clearUse bool
	cmd := &cobra.Command{
		Use:   "use [<task> --revision <n> | --clear]",
		Short: "Set the role task this worktree's node writes say they followed",
		Long: `Record the role task you are following, once, so that you need not repeat
--authored-with and --authored-revision on every node write. Until you change
it, each command that takes those flags sends this task and revision when you
give it none of them.

<task> is the task's node URN or id, and --revision the revision you read
(` + "`hadron node get <task>`" + ` shows it). Both are sent as you gave them: the
revision is never looked up or refreshed, so after reading a newer revision of
the task, run this again. The task is not looked up here either: one the server
does not accept is refused at the next write.

With no argument it shows the current setting. --clear removes it. To send
something else on one command, give that command the flags: any of them replaces
the setting for that command. To say that no task was followed, pass
--authored-with none --authored-reason <text> on the write; none cannot be set
here.

The setting needs a worktree bound to a worker session, and belongs to that
session: it ends when the session is ended here or another one is started or
resumed here, so the next worker does not inherit it. A write sent to another
server or App goes out as you, not as the worker, and does not carry it. It stays through a context
reset, and ` + "`hadron team session whoami` and `recover`" + ` show it. No request is made.`,
		Example: `  # I am following revision 7 of this task
  hadron task use hrn:node:acme.com:kb:tasks:write-a-finding --revision 7

  # which task do my writes name now?
  hadron task use

  # done with it
  hadron task use --clear`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, revSet := cmd.Context(), cmd.Flags().Changed("revision")
			switch {
			case clearUse && (len(args) > 0 || revSet):
				return exitcode.Newf(exitcode.Usage, "--clear takes no task and no --revision; nothing was changed")
			case clearUse:
				return clearTaskUse(ctx, f)
			case len(args) == 0 && revSet:
				return exitcode.Newf(exitcode.Usage, "--revision needs the task it is a revision of; nothing was changed")
			case len(args) == 0:
				b, _, err := readBindingFile(ctx)
				if err != nil && !errors.Is(err, errNoWorktree) {
					return exitcode.Newf(exitcode.Usage, "%v", err)
				}
				return writeTaskUse(f, taskUseOf(b))
			}
			task := strings.TrimSpace(args[0])
			switch {
			case strings.EqualFold(task, "none"):
				return exitcode.Newf(exitcode.Usage, "none cannot be set for later writes; pass --authored-with none --authored-reason <text> on the write itself. Nothing was changed")
			case !cmdutil.IsEntityID(task) && !cmdutil.IsQualifiedNodeRef(task):
				return exitcode.Newf(exitcode.Usage, "name the task by its node URN or id; nothing was changed")
			case !revSet:
				return exitcode.Newf(exitcode.Usage, "--revision is required: the revision of the task you read (`hadron node get <task>` shows it); nothing was changed")
			case revision < 1 || int64(revision) > math.MaxInt32:
				return exitcode.Newf(exitcode.Usage, "--revision must be between 1 and %d; nothing was changed", math.MaxInt32)
			}
			return setTaskUse(ctx, f, taskUse{Task: task, Revision: revision})
		},
	}
	cmd.Flags().IntVar(&revision, "revision", 0, "the revision of the task you read (required with a task)")
	cmd.Flags().BoolVar(&clearUse, "clear", false, "remove the setting; later writes name no task unless you pass the flags")
	return cmd
}

func setTaskUse(ctx context.Context, f *cmdutil.Factory, use taskUse) error {
	server, err := f.Server()
	if err != nil {
		return err
	}
	var dto taskUseDTO
	err = updateBinding(ctx, func(b *binding) error {
		// The terms on which a write carries the session (AuthoredWriteContext).
		if b.SessionID == "" || b.WorkerID == "" || b.AppID == "" || b.Server == "" {
			return exitcode.Newf(exitcode.Usage, "this worktree's session binding is incomplete, so no write goes out as its worker; start a new worker session first. Nothing was changed")
		}
		if b.Server != server {
			return exitcode.Newf(exitcode.Usage, "this worktree's worker session is on another server than this command's; nothing was changed")
		}
		b.TaskUse = &use
		dto = taskUseOf(b)
		return nil
	})
	if errors.Is(err, errNoBinding) || errors.Is(err, errNoWorktree) {
		return exitcode.Newf(exitcode.Usage, "there is no worker session bound here for the setting to belong to; pass --authored-with and --authored-revision on each write instead. Nothing was changed")
	}
	if err != nil {
		return err
	}
	return writeTaskUse(f, dto)
}

func clearTaskUse(ctx context.Context, f *cmdutil.Factory) error {
	var dto taskUseDTO
	err := updateBinding(ctx, func(b *binding) error {
		had := b.TaskUse != nil
		b.TaskUse = nil
		dto = taskUseOf(b)
		dto.Cleared = had
		return nil
	})
	if err != nil && !errors.Is(err, errNoBinding) && !errors.Is(err, errNoWorktree) {
		return err
	}
	return writeTaskUse(f, dto)
}

func writeTaskUse(f *cmdutil.Factory, d taskUseDTO) error {
	return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
		var err error
		switch {
		case d.Task != nil:
			_, err = fmt.Fprintf(w, "task used: %s, revision %d\n  sent by this worker session's node writes that name no task, until the session ends\n", output.SafeLine(*d.Task, 512), *d.Revision)
		case d.Cleared:
			_, err = fmt.Fprintln(w, "✓ cleared: node writes here name no task unless you pass --authored-with")
		default:
			_, err = fmt.Fprintln(w, "no task is set: node writes here name no task unless you pass --authored-with")
		}
		return err
	})
}
