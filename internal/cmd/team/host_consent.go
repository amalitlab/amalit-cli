package team

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/api/lists"
	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostid"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/urlsec"
)

// `team host consent give|list|withdraw` (amalit-cli#4588, amalit-server#8996, cor:agt:020:03): a person lets one host of
// one App start the workers they hold with no personal token on that host. redeemLaunchGrant, which uses it, is #4537.
//
// The permission is the person's alone. The server refuses a worker session, a run, an impersonation and an App key
// (Forbidden), and answers `list` with an EMPTY list for any of them, which would read as "you have none". So every
// command here is sent as the person, and refuses BEFORE sending when it cannot be: a directory bound to a worker needs
// the explicit --as-person (the existing `host join` and `remove` leave the worker session out silently, which here would
// let an agent in a worker's worktree give the permission as its holder, and the server could not tell), and a stored
// App key or an impersonation is refused outright.

const (
	// consentUseNote is in every help: the server records the permission whether or not it is used yet.
	consentUseNote = `The permission is recorded now, but a host uses it only once the server accepts
session credentials for host-launched agents; until then a start still uses the
holder's own token. Release order: give permission first, then the server switch.

--as-person is your word that it is you, the person, acting: it is not a check, and
neither this command nor the server can verify it.`
	consentGiveEffect = "this host may start any worker you hold in this App, without your token, until you take it back"
	// A person's list is at most this long (the server's own cap), and a list that fills the limit may have been cut.
	consentListMax     = 500
	consentListDefault = 100
)

type hostConsentDTO struct {
	ID              string  `json:"id"`
	AppID           string  `json:"appId"`
	AppURN          *string `json:"appUrn"`
	HostID          string  `json:"hostId"`
	GivenAt         string  `json:"givenAt"`
	WithdrawnAt     *string `json:"withdrawnAt"`
	WithdrawnReason *string `json:"withdrawnReason"`
	// Live: no end. The server's null withdrawnAt, said as a word.
	Live bool `json:"live"`
}

type hostConsentResultDTO struct {
	hostConsentDTO
	Server string `json:"server"`
	// Already: give found a live permission and sent nothing; withdraw found it already ended and sent nothing.
	Already bool `json:"already"`
}

type hostConsentListDTO struct {
	Server   string           `json:"server"`
	Consents []hostConsentDTO `json:"consents"`
	Limit    int              `json:"limit"`
	// MayBeCut: the list filled its limit, so older ones may exist.
	MayBeCut bool `json:"mayBeCut"`
}

func consentDTO(c *gen.HostLaunchConsentFields) hostConsentDTO {
	return hostConsentDTO{ID: c.Id, AppID: c.AppId, AppURN: c.AppUrn, HostID: c.HostId, GivenAt: c.GivenAt,
		WithdrawnAt: c.WithdrawnAt, WithdrawnReason: c.WithdrawnReason, Live: c.WithdrawnAt == nil}
}

func newCmdTeamHostConsent(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "consent",
		Short: "Give, list or withdraw your permission for a host to start your workers",
		Long: `A host launch permission lets one host of one App start the workers you hold with
no personal token on that host. It is yours alone: you give it, list yours and
take it back, signed in as yourself.

` + consentUseNote,
	}
	cmd.AddCommand(newCmdTeamHostConsentGive(f), newCmdTeamHostConsentList(f), newCmdTeamHostConsentWithdraw(f))
	return cmd
}

// requirePerson refuses, before anything is sent, a caller who is not a person acting as themselves.
func requirePerson(cmd *cobra.Command, f *cmdutil.Factory, asPerson bool) error {
	token, source, err := f.Token()
	if err != nil {
		return err
	}
	if source == auth.SourceImpersonation {
		return exitcode.Newf(exitcode.Forbidden, "the host launch permission is a person's own: it cannot be given, listed or withdrawn while impersonating. Nothing was sent")
	}
	if strings.HasPrefix(token, "hdr_wsc_") {
		return exitcode.Newf(exitcode.Forbidden, "the host launch permission is a person's own: a worker credential cannot give, list or withdraw it. Nothing was sent")
	}
	if strings.HasPrefix(token, "hdr_app_") {
		return exitcode.Newf(exitcode.Forbidden, "the host launch permission is a person's own: an App key cannot give, list or withdraw it. Sign in as yourself (amalit auth login) and unset the App key. Nothing was sent")
	}
	b, err := readBindingOrNilWithApp(cmd.Context(), f)
	if errors.Is(err, errNoWorktree) {
		// Not inside a git worktree is simply no binding: `list` and `withdraw` take no App and a person runs them from
		// anywhere (QA of #4596). The agent-environment rail below still applies.
		b, err = nil, nil
	}
	if err != nil {
		return err
	}
	// A host-launched agent has its worker in the environment even where no binding is found (an unbound directory,
	// --app given): that is the same caller, so it needs the same explicit word. A rail, not a wall: unsetting the
	// variables evades it, as passing --as-person does.
	inAgent := false
	for _, v := range AgentEnvMarks() {
		if os.Getenv(v) != "" {
			inAgent = true
		}
	}
	if ((b != nil && (b.WorkerID != "" || b.SessionID != "")) || inAgent) && !asPerson {
		return exitcode.Newf(exitcode.Usage, "this directory is bound to a worker (or this process runs as one), and the host launch permission is a person's own: a worker must not give or take it back as its holder. Run it from a directory with no worker, or pass --as-person to say it is you, the person, doing this. Nothing was sent")
	}
	return nil
}

// AgentEnvMarks are the variables a launched agent carries: the launch grant, the launched worker and its server (what
// `host run` sets for the agent's whole process tree), and the session and worker ids the poller puts in an agent's
// environment. Exported so the test helpers that must clear them read this list instead of copying it (#4599).
func AgentEnvMarks() []string {
	return []string{"AMALIT_LAUNCH_GRANT", "AMALIT_RELAUNCH_GRANT", "AMALIT_LAUNCHED_WORKER", "AMALIT_LAUNCHED_SERVER", "AMALIT_SESSION_ID", "AMALIT_WORKER_ID"}
}

// consentRefusal maps a failed call to its exit code and fixed text.
func consentRefusal(err error, op string) error {
	switch {
	case api.HasErrorCode(err, "HOST_LAUNCH_CONSENT_NOT_FOUND"):
		return exitcode.Newf(exitcode.NotFound, "no such host launch permission of yours (the id given is not shown); `amalit team host consent list` shows yours")
	case api.HasErrorCode(err, "HOST_NOT_FOUND"):
		return exitcode.Newf(exitcode.NotFound, "the App has no such host (the host given is not shown); `amalit team host hosts` lists them")
	case api.HasErrorCode(err, "APP_NOT_FOUND"):
		return exitcode.Newf(exitcode.NotFound, "App not found, or you may not hold its workers")
	case api.HasErrorCode(err, "BAD_HOST_LAUNCH_CONSENT_ARGS"):
		return exitcode.Newf(exitcode.Usage, "the server refused the input as malformed (the host, App or id given is not shown)")
	case api.IsFrameworkValidationOnlyFor(err, op):
		return exitcode.Newf(exitcode.Error, "this server does not have host launch permissions yet (%s)", op)
	}
	code := exitcode.FromError(api.MapError(err))
	if code == exitcode.Forbidden {
		return exitcode.Newf(code, "%s refused: not permitted. Only a person signed in as themselves may do this; a worker session, a run, an impersonation and an App key are refused", op)
	}
	if lostAnswer(code) && op == "myHostLaunchConsents" {
		return exitcode.Newf(code, "%s: no answer was read, so nothing is known about your permissions (it changes nothing). Cause: %s", op, failureClassHost(code))
	}
	if lostAnswer(code) {
		return exitcode.Newf(code, "%s was sent and its answer was lost, so it may or may not have happened. Check with `amalit team host consent list`. Cause: %s", op, failureClassHost(code))
	}
	return exitcode.Newf(code, "%s refused: %s", op, failureClassHost(code))
}

// listMine reads the person's own permissions. An empty answer is real only because the caller was checked as a person.
func listMine(ctx context.Context, f *cmdutil.Factory, limit int) ([]hostConsentDTO, error) {
	client, err := f.GraphQLClient()
	if err != nil {
		return nil, err
	}
	l := limit
	resp, err := lists.MyHostLaunchConsents(personCtx(ctx), client, &l)
	if err != nil {
		return nil, consentRefusal(err, "myHostLaunchConsents")
	}
	out := []hostConsentDTO{}
	if resp != nil {
		for _, c := range resp.MyHostLaunchConsents {
			if c != nil {
				out = append(out, consentDTO(&c.HostLaunchConsentFields))
			}
		}
	}
	return out, nil
}

func endedText(c hostConsentDTO) string {
	if c.WithdrawnAt == nil {
		return "-"
	}
	why := "ended"
	if c.WithdrawnReason != nil && *c.WithdrawnReason != "" {
		why = *c.WithdrawnReason
	}
	return output.SafeCell(*c.WithdrawnAt) + " (" + output.SafeCell(why) + ")"
}

func appText(c hostConsentDTO) string {
	if c.AppURN != nil && *c.AppURN != "" {
		return output.SafeCell(*c.AppURN)
	}
	return output.SafeCell(c.AppID)
}

func newCmdTeamHostConsentGive(f *cmdutil.Factory) *cobra.Command {
	var yes, asPerson bool
	cmd := &cobra.Command{
		Use:   "give <host> [--app <ref>] [--as-person] [--yes]",
		Short: "Let a host of the App start your workers with no token of yours on it",
		Long: `Give one host of the App permission to start the workers you hold, with no personal
token of yours on that host. It states what that allows and asks first (--yes
skips; off a terminal --yes is required). One permission per host of one App: if
you already gave it, that is said and nothing is sent.

It is sent as you, never as a worker. In a directory bound to a worker it refuses
before sending unless you pass --as-person; an App key or an impersonation is
refused.

` + consentUseNote + `

--json prints {server, id, appId, appUrn, hostId, givenAt, withdrawnAt,
withdrawnReason, live, already}. Exit codes: 2 usage (no --yes off a terminal, a
bound directory without --as-person), 3 not signed in, 4 no such App or host, 7
server unreachable or answer lost, 8 not permitted, 1 anything else.`,
		Example: `  amalit team host consent give orca1 --app acme.com:eng-team`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hostID := strings.TrimSpace(args[0])
			if hostID == "" {
				return exitcode.Newf(exitcode.Usage, "the host is empty")
			}
			// Before anything is sent, as the sibling host commands do (the server's own rule, internal/hostid).
			if !hostid.Valid(hostID) {
				return exitcode.Newf(exitcode.Usage, "the host is a host id: letters, digits, \".\", \"_\", \":\" or \"-\", starting with a letter or digit, up to 128 characters; the value given is not shown")
			}
			if err := requirePerson(cmd, f, asPerson); err != nil {
				return err
			}
			scope, client, server, appID, err := hostApp(cmd, f)
			if err != nil {
				return err
			}
			ctx := personCtx(cmd.Context())
			// A live permission is answered as it is: look first, so "already given" is said and not guessed.
			mine, lerr := listMine(cmd.Context(), f, consentListMax)
			if lerr != nil {
				fmt.Fprintf(f.IOStreams.ErrOut, "note: could not check for an existing permission (%v); the server answers a live one as it is\n", lerr)
			}
			if len(mine) >= consentListMax {
				fmt.Fprintf(f.IOStreams.ErrOut, "note: you have at least %d permissions, so an older one may not have been checked; the server answers a live one as it is\n", consentListMax)
			}
			for _, c := range mine {
				if c.Live && c.AppID == appID && c.HostID == hostID {
					return writeConsent(f, cmd, hostConsentResultDTO{hostConsentDTO: c, Server: urlsec.Redact(server), Already: true}, "already given: "+output.SafeCell(hostID)+" may start your workers in this App (nothing sent)")
				}
			}
			fmt.Fprintf(f.IOStreams.ErrOut, "Giving host %s permission: %s.\n", output.SafeCell(hostID), consentGiveEffect)
			if err := cmdutil.Confirm(f.IOStreams, yes, fmt.Sprintf("Give host %s this permission?", output.SafeCell(hostID))); err != nil {
				return err
			}
			resp, err := gen.GiveHostLaunchConsent(ctx, client, scope.Ref, hostID)
			if err != nil {
				return consentRefusal(err, "giveHostLaunchConsent")
			}
			if resp == nil || resp.GiveHostLaunchConsent == nil {
				return exitcode.Newf(exitcode.Error, "the server did not answer with the permission; check `amalit team host consent list`")
			}
			d := consentDTO(&resp.GiveHostLaunchConsent.HostLaunchConsentFields)
			return writeConsent(f, cmd, hostConsentResultDTO{hostConsentDTO: d, Server: urlsec.Redact(server)}, "✓ gave host "+output.SafeCell(d.HostID)+" permission to start your workers in this App; withdraw it with `amalit team host consent withdraw "+output.SafeCell(d.ID)+"`")
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt (required when not on a terminal)")
	cmd.Flags().BoolVar(&asPerson, "as-person", false, "say that you, the person, are acting (a statement, not a check), from a directory bound to a worker")
	return cmd
}

func writeConsent(f *cmdutil.Factory, _ *cobra.Command, d hostConsentResultDTO, line string) error {
	return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
		_, err := fmt.Fprintln(w, line)
		return err
	})
}

func newCmdTeamHostConsentList(f *cmdutil.Factory) *cobra.Command {
	var limit int
	var asPerson bool
	cmd := &cobra.Command{
		Use:     "list [--limit N] [--as-person]",
		Aliases: []string{"ls"},
		Short:   "List your host launch permissions, given and ended, newest first",
		Long: `List your own host launch permissions across every App, newest first: the App, the
host, when given, and when and why it ended (withdrawn, host-removed,
holder-may-not-hold or app-uninstalled), including ones that ended by themselves.
When the list fills --limit it says older ones may exist.

It is read as you. The server answers anyone else (a worker session, an App key,
an impersonation) with an empty list, which would read as "none", so the command
refuses first: in a directory bound to a worker it needs --as-person.

` + consentUseNote + `

--limit defaults to 100 (at most 500). --json prints {server, consents[], limit,
mayBeCut}, each consent {id, appId, appUrn, hostId, givenAt, withdrawnAt,
withdrawnReason, live}; [] when there are none.`,
		Example: `  amalit team host consent list
  amalit team host consent list --limit 500 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 || limit > consentListMax {
				return exitcode.Newf(exitcode.Usage, "--limit must be from 1 to %d", consentListMax)
			}
			if err := requirePerson(cmd, f, asPerson); err != nil {
				return err
			}
			server, err := f.Server()
			if err != nil {
				return err
			}
			rows, err := listMine(cmd.Context(), f, limit)
			if err != nil {
				return err
			}
			d := hostConsentListDTO{Server: urlsec.Redact(server), Consents: rows, Limit: limit, MayBeCut: len(rows) >= limit}
			return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
				if len(rows) == 0 {
					_, err := fmt.Fprintln(w, "You have given no host launch permission.")
					return err
				}
				t := output.NewTable(w, "ID", "APP", "HOST", "GIVEN", "ENDED")
				for _, c := range rows {
					t.Row(output.SafeCell(c.ID), appText(c), output.SafeCell(c.HostID), output.SafeCell(c.GivenAt), endedText(c))
				}
				if err := t.Flush(); err != nil {
					return err
				}
				if d.MayBeCut {
					_, err := fmt.Fprintf(w, "The list filled its limit of %d: older permissions may exist (raise --limit, at most %d).\n", limit, consentListMax)
					return err
				}
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", consentListDefault, "how many to list, newest first (1 to 500)")
	cmd.Flags().BoolVar(&asPerson, "as-person", false, "say that you, the person, are acting (a statement, not a check), from a directory bound to a worker")
	return cmd
}

func newCmdTeamHostConsentWithdraw(f *cmdutil.Factory) *cobra.Command {
	var yes, asPerson bool
	cmd := &cobra.Command{
		Use:   "withdraw <id> [--as-person] [--yes]",
		Short: "Take a host launch permission of yours back (final)",
		Long: `Take one of your host launch permissions back (its id is in "consent list").
It is final: giving it again is a new permission, and the sessions started under
it end at once, with their credentials. It states that and asks first (--yes
skips; off a terminal --yes is required). One that already ended is said so and
nothing is sent.

It is sent as you, never as a worker: in a directory bound to a worker it refuses
before sending unless you pass --as-person; an App key or an impersonation is
refused.

` + consentUseNote + `

--json prints {server, id, appId, appUrn, hostId, givenAt, withdrawnAt,
withdrawnReason, live, already}. Exit codes: 2 usage, 3 not signed in, 4 no such
permission of yours, 7 server unreachable or answer lost, 8 not permitted, 1
anything else.`,
		Example: `  amalit team host consent withdraw 01a2b3c4d5e6f708192a3b4c5d6e7f80 --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return exitcode.Newf(exitcode.Usage, "the id is empty")
			}
			if err := requirePerson(cmd, f, asPerson); err != nil {
				return err
			}
			server, err := f.Server()
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			mine, lerr := listMine(cmd.Context(), f, consentListMax)
			if lerr != nil {
				fmt.Fprintf(f.IOStreams.ErrOut, "note: could not check whether it already ended (%v)\n", lerr)
			}
			if len(mine) >= consentListMax {
				fmt.Fprintf(f.IOStreams.ErrOut, "note: you have at least %d permissions, so this one may not have been checked for an earlier end; the server answers an ended one as it stands\n", consentListMax)
			}
			for _, c := range mine {
				if c.ID == id && !c.Live {
					return writeConsent(f, cmd, hostConsentResultDTO{hostConsentDTO: c, Server: urlsec.Redact(server), Already: true}, "already ended: "+endedText(c)+" (nothing sent)")
				}
			}
			for _, c := range mine {
				if c.ID == id {
					fmt.Fprintf(f.IOStreams.ErrOut, "Permission %s: host %s of App %s, given %s.\n", output.SafeCell(c.ID), output.SafeCell(c.HostID), appText(c), output.SafeCell(c.GivenAt))
				}
			}
			fmt.Fprintln(f.IOStreams.ErrOut, "Withdrawing this permission is final: giving it again is a new permission, and the sessions started under it end at once, with their credentials.")
			if err := cmdutil.Confirm(f.IOStreams, yes, "Withdraw this host launch permission?"); err != nil {
				return err
			}
			resp, err := gen.WithdrawHostLaunchConsent(personCtx(cmd.Context()), client, id)
			if err != nil {
				return consentRefusal(err, "withdrawHostLaunchConsent")
			}
			if resp == nil || resp.WithdrawHostLaunchConsent == nil {
				return exitcode.Newf(exitcode.Error, "the server did not answer with the permission; check `amalit team host consent list`")
			}
			d := consentDTO(&resp.WithdrawHostLaunchConsent.HostLaunchConsentFields)
			return writeConsent(f, cmd, hostConsentResultDTO{hostConsentDTO: d, Server: urlsec.Redact(server)}, "✓ withdrew the permission of host "+output.SafeCell(d.HostID)+": "+endedText(d))
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt (required when not on a terminal)")
	cmd.Flags().BoolVar(&asPerson, "as-person", false, "say that you, the person, are acting (a statement, not a check), from a directory bound to a worker")
	return cmd
}
