package team

// `team usage login list|rm` (hadron-cli#3982 over hadron-server#6688, queries
// accountLogins and mutation removeAccountLogin): read and remove the account
// logins an App stores. The server caps them (V92); only these two commands
// let a manager see which ones fill the App and drop one. Who may do it, and
// the cap, are the server's.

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

// loginPageMax is the server's per-call ceiling for accountLogins.
const loginPageMax = 200

// loginRefusalCodes are the typed refusals of the two operations. The code
// leads the message and is --json's serverCode.
var loginRefusalCodes = []string{
	"HOST_ASSIGNMENT_NOT_PERMITTED", "APP_NOT_FOUND", "ACCOUNT_LOGIN_NOT_FOUND", "BAD_USER_INPUT",
}

func loginFailure(err error) error {
	mapped := api.MapError(err)
	for _, code := range loginRefusalCodes {
		if api.HasErrorCode(err, code) {
			return api.WithCode(exitcode.Newf(exitcode.FromError(mapped), "%s: %s", code, mapped.Error()), code)
		}
	}
	return mapped
}

// loginComesBack is said by `rm` in its help and in its output (V93).
const loginComesBack = `A removed login comes back if a host still reports it: the next "hadron team
usage collect" that reads that account stores it again, with no owner and no
warning posted yet. To stop that, take the account out of that host's usage
config first, then remove the login.`

func newUsageLogin(f *cmdutil.Factory) *cobra.Command {
	group := &cobra.Command{
		Use:   "login <command>",
		Short: "List or remove the account logins the App stores",
		Long: `The App stores one login for each model account a host reports (label, host and
family), up to a cap the server sets. A full App refuses a new login with
ACCOUNT_LOGIN_LIMIT_REACHED; list the stored ones, then remove one that no host
needs.`,
		Example: "  hadron team usage login list\n  hadron team usage login rm claude-old --host orca1 --family claude --yes",
	}
	group.AddCommand(newUsageLoginLs(f), newUsageLoginRm(f))
	return group
}

func newUsageLoginLs(f *cmdutil.Factory) *cobra.Command {
	var limit int
	c := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List every account login the App stores",
		Long: `List the App's stored account logins (accountLogins), in label, host, family
order, following the server's pages until it has no more. The list holds every
login, including one created only by a report that has no usage snapshot;
"team usage show" and "team usage accounts" list usage records, not logins.
Each row carries the label, host and family that "login rm" and "owner set"
take.

--limit is the page size per request (1 to 200); without it the server's
default page of 20 is used. It does not cap the list.

Whoever manages the App runs this, as a person: a participant who may not gets
HOST_ASSIGNMENT_NOT_PERMITTED, a stranger APP_NOT_FOUND, and an App key is
refused. The team App is --app, the App context, or the worktree binding.

--json prints {total, logins: [{label, host, family, loginExpiresAt,
ownerWorkerId, ownerUserId, warned24At, warned6At}]}; logins is [] when there
are none, and a value that is not set is null.`,
		Example: "  hadron team usage login list\n  hadron team usage login list --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("limit") && (limit < 1 || limit > loginPageMax) {
				return exitcode.Newf(exitcode.Usage, "--limit must be 1 to %d", loginPageMax)
			}
			ctx := cmd.Context()
			b, err := readBindingOrNilWithApp(ctx, f)
			if err != nil {
				return err
			}
			scope, err := resolveTeamAppScope(ctx, f, b)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			var first *int
			if cmd.Flags().Changed("limit") {
				first = &limit
			}
			dto := accountLoginListDTO{Logins: []accountLoginDTO{}}
			var after *string
			for seen := map[string]bool{}; ; {
				resp, err := gen.AccountLogins(ctx, client, scope.Ref, first, after)
				if err != nil {
					return loginFailure(err)
				}
				page := resp.AccountLogins
				dto.Total = page.Total
				for _, it := range page.Items {
					dto.Logins = append(dto.Logins, accountLoginDTO{Label: it.Label, Host: it.Host, Family: it.Family,
						LoginExpiresAt: it.LoginExpiresAt, OwnerWorkerID: it.OwnerWorkerId, OwnerUserID: it.OwnerUserId,
						Warned24At: it.Warned24At, Warned6At: it.Warned6At})
				}
				if !page.HasMore {
					break
				}
				// A cursor that is missing or repeats would loop for ever: refuse.
				if page.NextCursor == nil || *page.NextCursor == "" || seen[*page.NextCursor] {
					return exitcode.Newf(exitcode.Error, "the server said there are more logins but gave no new cursor; %d of %d read", len(dto.Logins), dto.Total)
				}
				seen[*page.NextCursor] = true
				after = page.NextCursor
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if len(dto.Logins) == 0 {
					_, err := fmt.Fprintln(w, "No account logins are stored for this App.")
					return err
				}
				t := output.NewTable(w, "LABEL", "HOST", "FAMILY", "EXPIRES", "OWNER")
				for _, l := range dto.Logins {
					expiry, owner := "-", "-"
					if l.LoginExpiresAt != nil {
						expiry = *l.LoginExpiresAt
					}
					switch {
					case l.OwnerWorkerID != nil:
						owner = "worker " + *l.OwnerWorkerID
					case l.OwnerUserID != nil:
						owner = "person " + *l.OwnerUserID
					}
					t.Row(output.SafeCell(l.Label), output.SafeCell(l.Host), output.SafeCell(l.Family), output.SafeCell(expiry), output.SafeCell(owner))
				}
				if err := t.Flush(); err != nil {
					return err
				}
				_, err := fmt.Fprintf(w, "%d of %d logins\n", len(dto.Logins), dto.Total)
				return err
			})
		},
	}
	c.Flags().IntVar(&limit, "limit", 0, "page size per request, 1 to 200 (default: the server's 20); every page is still read")
	return c
}

type accountLoginListDTO struct {
	Total  int               `json:"total"`
	Logins []accountLoginDTO `json:"logins"`
}

func newUsageLoginRm(f *cmdutil.Factory) *cobra.Command {
	var host, family string
	var yes bool
	c := &cobra.Command{
		Use:   "rm <label> --host <host> --family claude|codex --yes",
		Short: "Remove one account login the App stores",
		Long: `Remove the one account login named by label, host and family
(removeAccountLogin), which frees one of the App's places. Read the three
names from "hadron team usage login list". Its owner and warning state go with
it; the usage snapshots are separate records and stay.

` + loginComesBack + `

A login that is not stored is refused with ACCOUNT_LOGIN_NOT_FOUND. Whoever
manages the App runs this, as a person: a participant who may not gets
HOST_ASSIGNMENT_NOT_PERMITTED, a stranger APP_NOT_FOUND, and an App key is
refused. The team App is --app, the App context, or the worktree binding.
Without a terminal, --yes is required.

--json prints the removed login: {label, host, family, loginExpiresAt,
ownerWorkerId, ownerUserId, warned24At, warned6At}.`,
		Example: "  hadron team usage login rm claude-old --host orca1 --family claude --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in, err := usageOwnerInput(args[0], host, family)
			if err != nil {
				return err
			}
			if err := cmdutil.Confirm(f.IOStreams, yes, fmt.Sprintf("Remove the login %s (%s on %s)? It comes back if a host still reports it",
				output.SafeCell(in.Label), output.SafeCell(family), output.SafeCell(host))); err != nil {
				return err
			}
			ctx := cmd.Context()
			b, err := readBindingOrNilWithApp(ctx, f)
			if err != nil {
				return err
			}
			scope, err := resolveTeamAppScope(ctx, f, b)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.RemoveAccountLogin(ctx, client, &gen.RemoveAccountLoginInput{AppRef: scope.Ref, Label: in.Label, Host: in.Host, Family: in.Family})
			if err != nil {
				return loginFailure(err)
			}
			r := resp.RemoveAccountLogin
			if r == nil {
				return exitcode.Newf(exitcode.Error, "server returned no account login")
			}
			dto := accountLoginDTO{Label: r.Label, Host: r.Host, Family: r.Family, LoginExpiresAt: r.LoginExpiresAt,
				OwnerWorkerID: r.OwnerWorkerId, OwnerUserID: r.OwnerUserId, Warned24At: r.Warned24At, Warned6At: r.Warned6At}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if _, err := fmt.Fprintf(w, "app: %s (%s)\nremoved login %s (%s on %s)\n",
					describeApp(ctx, f, scope.Ref), scope.Source, output.SafeCell(dto.Label), output.SafeCell(dto.Family), output.SafeCell(dto.Host)); err != nil {
					return err
				}
				_, err := fmt.Fprintln(w, strings.ReplaceAll(loginComesBack, "\n", " "))
				return err
			})
		},
	}
	c.Flags().StringVar(&host, "host", "", "the account's host (required)")
	c.Flags().StringVar(&family, "family", "", "the account's model family: claude or codex (required)")
	c.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt (required without a terminal)")
	return c
}
