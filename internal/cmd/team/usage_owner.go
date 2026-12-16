package team

// `team usage owner set|clear` (hadron-cli#3962 over hadron-server#6309,
// mutation setAccountOwner): name who is warned before a model account's login
// lapses. Who may do it, what a label may hold and the App's cap are the
// server's; the CLI refuses only a flag set that would not say what the caller
// meant, above all a `set` with no owner, which the server reads as a clear.

import (
	"fmt"
	"io"
	"strings"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
	"github.com/spf13/cobra"
)

// accountLoginDTO is the server's AccountLogin, field for field; an absent
// value is null.
type accountLoginDTO struct {
	Label          string  `json:"label"`
	Host           string  `json:"host"`
	Family         string  `json:"family"`
	LoginExpiresAt *string `json:"loginExpiresAt"`
	OwnerWorkerID  *string `json:"ownerWorkerId"`
	OwnerUserID    *string `json:"ownerUserId"`
	Warned24At     *string `json:"warned24At"`
	Warned6At      *string `json:"warned6At"`
}

// usageNoExpiryLine is printed when the stored login has no expiry, which is
// also what a mistyped account looks like.
const usageNoExpiryLine = "No expiry has been reported for this login, so check the label, host and family."

// usageOwnerHelp is what both commands say about the account they name.
const usageOwnerHelp = `<label>, --host and --family name one account login. Read them from
"hadron team usage show --json": its table prints the label only. "hadron team
usage accounts" prints all three. Both list recorded usage snapshots, not the
logins the server stores.

A mistyped account is not refused. The server stores a new login for it, which
takes one of the App's 200 places. When the answer has no expiry, the command
says so: check the label, host and family.

Whoever manages the App runs this, as a person; an App key is refused
(HOST_ASSIGNMENT_NOT_PERMITTED). The team App is --app, the App context, or the
worktree binding.

--json prints the stored login: {label, host, family, loginExpiresAt,
ownerWorkerId, ownerUserId, warned24At, warned6At}, null where unset; the
no-expiry line then goes to stderr.`

func newUsageOwner(f *cmdutil.Factory) *cobra.Command {
	group := &cobra.Command{
		Use:   "owner <command>",
		Short: "Set or clear who is warned before an account's login lapses",
		Long: `Name the owner of one model account login: a worker of the team App, or a person
who takes part in it. The platform warns the owner in the team chat 24 hours and
6 hours before the login lapses. A login with no owner is warned to the people
who manage the App.`,
		Example: "  hadron team usage owner set claude-main --host orca1 --family claude --worker Ana\n  hadron team usage owner clear claude-main --host orca1 --family claude",
	}
	group.AddCommand(newUsageOwnerSet(f), newUsageOwnerClear(f))
	return group
}

func newUsageOwnerSet(f *cmdutil.Factory) *cobra.Command {
	var host, family, worker, user string
	c := &cobra.Command{
		Use:   "set <label> --host <host> --family claude|codex (--worker <ref> | --user <ref>)",
		Short: "Make a worker or a person the owner of an account's login",
		Long: `Make a worker or a person the owner of one account's login warnings
(setAccountOwner), replacing any owner it has. Give exactly one of --worker (a
worker of the App: id, URN or name) and --user (a participant of the App: user
id or URN). With neither the command is refused before any request; to remove
the owner, use "hadron team usage owner clear".

` + usageOwnerHelp,
		Example: "  hadron team usage owner set claude-main --host orca1 --family claude --worker Ana\n  hadron team usage owner set codex-1 --host orca1 --family codex --user hrn:user:ana --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			input, err := usageOwnerInput(args[0], host, family)
			if err != nil {
				return err
			}
			hasWorker, hasUser := cmd.Flags().Changed("worker"), cmd.Flags().Changed("user")
			switch {
			case hasWorker && hasUser:
				return exitcode.Newf(exitcode.Usage, "give --worker or --user, not both: a login has one owner")
			case hasWorker:
				if strings.TrimSpace(worker) == "" {
					return exitcode.Newf(exitcode.Usage, "--worker is blank")
				}
				input.OwnerWorkerRef = &worker
			case hasUser:
				if strings.TrimSpace(user) == "" {
					return exitcode.Newf(exitcode.Usage, "--user is blank")
				}
				input.OwnerUserRef = &user
			default:
				return exitcode.Newf(exitcode.Usage, "name the owner with --worker or --user; to remove the owner, run `hadron team usage owner clear`")
			}
			return runUsageOwner(cmd, f, input)
		},
	}
	usageOwnerAccountFlags(c, &host, &family)
	c.Flags().StringVar(&worker, "worker", "", "owner: a worker of the App (id, URN or name)")
	c.Flags().StringVar(&user, "user", "", "owner: a participant of the App (user id or URN)")
	return c
}

func newUsageOwnerClear(f *cmdutil.Factory) *cobra.Command {
	var host, family string
	c := &cobra.Command{
		Use:   "clear <label> --host <host> --family claude|codex",
		Short: "Remove the owner of an account's login",
		Long: `Remove the owner of one account's login warnings (setAccountOwner with no
owner). Its warnings then go to the people who manage the App. The login itself
and its expiry stay. Clearing a login the server does not have creates it.

` + usageOwnerHelp,
		Example: "  hadron team usage owner clear claude-main --host orca1 --family claude",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			input, err := usageOwnerInput(args[0], host, family)
			if err != nil {
				return err
			}
			return runUsageOwner(cmd, f, input)
		},
	}
	usageOwnerAccountFlags(c, &host, &family)
	return c
}

func usageOwnerAccountFlags(c *cobra.Command, host, family *string) {
	c.Flags().StringVar(host, "host", "", "the account's host (required)")
	c.Flags().StringVar(family, "family", "", "the account's model family: claude or codex (required)")
}

// usageOwnerInput is the account half of the input, sent as typed.
func usageOwnerInput(label, host, family string) (*gen.SetAccountOwnerInput, error) {
	switch {
	case strings.TrimSpace(label) == "":
		return nil, exitcode.Newf(exitcode.Usage, "<label> is blank")
	case strings.TrimSpace(host) == "":
		return nil, exitcode.Newf(exitcode.Usage, "--host is required")
	case strings.TrimSpace(family) == "":
		return nil, exitcode.Newf(exitcode.Usage, "--family is required")
	}
	return &gen.SetAccountOwnerInput{Label: label, Host: host, Family: family}, nil
}

func runUsageOwner(cmd *cobra.Command, f *cmdutil.Factory, input *gen.SetAccountOwnerInput) error {
	ctx := cmd.Context()
	b, err := readBindingOrNilWithApp(ctx, f)
	if err != nil {
		return err
	}
	scope, err := resolveTeamAppScope(ctx, f, b)
	if err != nil {
		return err
	}
	input.AppRef = scope.Ref
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	resp, err := gen.SetAccountOwner(ctx, client, input)
	if err != nil {
		return usageOwnerFailure(err)
	}
	r := resp.SetAccountOwner
	if r == nil {
		return exitcode.Newf(exitcode.Error, "server returned no account login")
	}
	dto := accountLoginDTO{Label: r.Label, Host: r.Host, Family: r.Family, LoginExpiresAt: r.LoginExpiresAt,
		OwnerWorkerID: r.OwnerWorkerId, OwnerUserID: r.OwnerUserId, Warned24At: r.Warned24At, Warned6At: r.Warned6At}
	if f.JSON && dto.LoginExpiresAt == nil {
		_, _ = fmt.Fprintln(f.IOStreams.ErrOut, usageNoExpiryLine)
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		// A write says which App it wrote to and what chose it.
		if _, err := fmt.Fprintf(w, "app: %s (%s)\n", describeApp(ctx, f, scope.Ref), scope.Source); err != nil {
			return err
		}
		return writeAccountLogin(w, dto)
	})
}

// usageOwnerRefusalCodes are setAccountOwner's typed refusals. The code leads
// the message and is --json's serverCode: several share an exit code.
var usageOwnerRefusalCodes = []string{
	"HOST_ASSIGNMENT_NOT_PERMITTED", "APP_NOT_FOUND", "WORKER_NOT_FOUND",
	"USER_NOT_FOUND", "BAD_USER_INPUT", "ACCOUNT_LOGIN_LIMIT_REACHED",
}

func usageOwnerFailure(err error) error {
	mapped := api.MapError(err)
	for _, code := range usageOwnerRefusalCodes {
		if api.HasErrorCode(err, code) {
			return api.WithCode(exitcode.Newf(exitcode.FromError(mapped), "%s: %s", code, mapped.Error()), code)
		}
	}
	return mapped
}

func writeAccountLogin(w io.Writer, d accountLoginDTO) error {
	owner := "none (warnings go to the people who manage the App)"
	switch {
	case d.OwnerWorkerID != nil:
		owner = "worker " + output.SafeCell(*d.OwnerWorkerID)
	case d.OwnerUserID != nil:
		owner = "person " + output.SafeCell(*d.OwnerUserID)
	}
	expiry := usageNoExpiryLine
	if d.LoginExpiresAt != nil {
		expiry = "login expires: " + output.SafeCell(*d.LoginExpiresAt)
	}
	_, err := fmt.Fprintf(w, "%s (%s on %s)\nowner: %s\n%s\n",
		output.SafeCell(d.Label), output.SafeCell(d.Family), output.SafeCell(d.Host), owner, expiry)
	return err
}
