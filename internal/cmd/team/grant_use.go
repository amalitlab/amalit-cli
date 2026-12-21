package team

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

// cli#3885 (hadron-server#6405, cor:acl:140:03): record one use of a grant
// BEFORE acting. The server judges the grant, the parameter names and values and
// the detail; the CLI hard-codes none of them, binds no session and never
// resends.

type grantUseReceiptDTO struct {
	GrantID       string  `json:"grantId"`
	Uses          int     `json:"uses"`
	UsesRemaining *int    `json:"usesRemaining"`
	ExpiresAt     *string `json:"expiresAt"`
}

func newCmdTeamGrantUse(f *cmdutil.Factory) *cobra.Command {
	var values []string
	var detail string
	cmd := &cobra.Command{
		Use:   "use <grant-id> --value <name=value>... --detail <text>",
		Short: "Record one use of a grant before you act",
		Long: `Records one use of a grant BEFORE you act, for an act the server cannot see.
Call it first, then act: the harness honours the grant, this call keeps its
count. A record is your own account, made before you act; it is not proof that
the act happened and not an execution log. A one-use grant is spent by it.

--value name=value is repeatable, one for each parameter of the grant's action,
and must name EVERY one of them, exactly as you are about to act ('amalit team
grant action <name>' lists them). The text after the first '=' is the value, as
typed. The server judges names and values.

--detail says what you are about to do, 1 to 500 characters. It is stored with
the grant's record. Never put a secret in --detail or --value.

Only a bound worker session may record a use, so the command acts as this
worktree's worker session and never binds one itself. Run unbound it sends
without a session, says so on stderr, and the server answers as it does for a
grant that is not yours. A binding on another server, or --app naming another
App, is refused locally (exit 2).

Prints the receipt: grantId, uses (this one included), usesRemaining (a dash
for a standing grant) and expiresAt (a dash when the grant has none). --json
prints the same four fields, null where a dash is shown.

The command never retries. If no usable answer comes back (timeout, gateway
error, dropped connection, internal error) it exits 7 and the use may already
have been recorded: read the grant with 'amalit team grant get <grant-id>'
(useCount) before running it again. Exit 7 here does not mean safe to retry. The one
exception says so: when the server was never reached, no use was recorded.

A refusal records nothing and shows the server's code: 2 BAD_USER_INPUT;
4 GRANT_NOT_FOUND (also a grant that does not reach you: one answer for all);
5 GRANT_NOT_RECORDABLE, GRANT_PENDING, GRANT_SPENT, GRANT_EXPIRED,
GRANT_REVOKED, GRANT_WITHDRAWN, GRANT_HOLDER_GONE, GRANT_NOT_STARTED;
8 GRANT_NOT_COVERING (a value outside the signed terms).

A server without this operation gets "needs a newer server" (exit 2).`,
		Example: "  amalit team grant use <grant-id> --value target=logs --value query-shape=errors-last-hour \\\n    --detail \"about to read the last hour of error logs\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := requiredID("the grant id", args[0])
			if err != nil {
				return err
			}
			raw, err := grantUseValues(values)
			if err != nil {
				return err
			}
			if detail == "" {
				return exitcode.Newf(exitcode.Usage, "--detail is required: say what you are about to do")
			}
			b, err := grantWriteBinding(cmd.Context(), f)
			if err != nil {
				return err
			}
			ctx, client, err := workerGrantWriteClient(cmd.Context(), f, b)
			if err != nil {
				return err
			}
			resp, err := gen.TeamRecordGrantUse(ctx, client, id, raw, detail)
			if err != nil {
				return grantUseError(err, resp != nil && resp.RecordGrantUse != nil)
			}
			if resp == nil || resp.RecordGrantUse == nil {
				return grantUseNotConfirmed("the server returned no receipt", nil)
			}
			r := resp.RecordGrantUse
			dto := grantUseReceiptDTO{GrantID: r.GrantId, Uses: r.Uses, UsesRemaining: r.UsesRemaining, ExpiresAt: r.ExpiresAt}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				remaining := "—"
				if dto.UsesRemaining != nil {
					remaining = strconv.Itoa(*dto.UsesRemaining)
				}
				_, e := fmt.Fprintf(w, "grantId: %s\nuses: %d\nusesRemaining: %s\nexpiresAt: %s\n",
					output.SafeCell(dto.GrantID), dto.Uses, remaining, output.SafeCell(dashIfNil(dto.ExpiresAt)))
				return e
			})
		},
	}
	// StringArray, not StringSlice: a comma belongs to the value.
	cmd.Flags().StringArrayVar(&values, "value", nil, "one parameter of the grant's action as name=value (repeatable; name every one)")
	cmd.Flags().StringVar(&detail, "detail", "", "what you are about to do, never a secret (required)")
	return cmd
}

// grantUseValues turns the --value flags into the JSON object the server takes.
// The refusals name no input text: a value may be sensitive.
func grantUseValues(values []string) (json.RawMessage, error) {
	m := map[string]string{}
	for _, s := range values {
		name, value, ok := strings.Cut(s, "=")
		if !ok || strings.TrimSpace(name) == "" {
			return nil, exitcode.Newf(exitcode.Usage, "--value takes name=value")
		}
		if _, seen := m[name]; seen {
			return nil, exitcode.Newf(exitcode.Usage, "--value names the same parameter twice; give each one once")
		}
		m[name] = value
	}
	return json.Marshal(m)
}

// grantUseError maps a failed call. Only a coded refusal of the mutation itself,
// or a request the server certainly never processed, is definite; anything else
// may follow the commit and so spent the use.
func grantUseError(err error, dataSeen bool) error {
	if !dataSeen && !api.ErrorShowsData(err) {
		if !api.FromNon200Envelope(err) && api.IsFrameworkValidationOnlyFor(err, "recordGrantUse") {
			return api.WithServerCode(exitcode.Newf(exitcode.Usage, "`amalit team grant use` needs a newer server: this one cannot record a grant use"), err)
		}
		if api.IsDefiniteRefusalAt(err, "recordGrantUse") {
			return grantUseRefusal(err)
		}
		if api.RequestNotProcessed(err) {
			// With no HTTP status the request never left: say so, rather than
			// the shared transport text's "it may have been applied".
			if api.HTTPStatusOf(err) == 0 {
				return exitcode.Newf(exitcode.Unavailable, "could not reach the server: the request was not sent, so no use was recorded. Check the network and `amalit config get server`")
			}
			return api.MapErrorKeepingCode(err)
		}
	}
	// TransportCause carries no retry hint; the shared transport text does.
	why, ok := api.TransportCause(err)
	if !ok {
		why = api.MapError(err).Error()
		// cli#4300: this door words the unknown outcome itself ("do not run this
		// again yet"); the shared "before retrying" sentence would contradict it.
		if fault, isFault := api.InternalFaultOf(api.MapError(err)); isFault {
			why = api.InternalFaultMessage(fault.RequestID)
		}
	}
	return grantUseNotConfirmed(why, err)
}

// grantUseRefusal keeps the server's message and puts its code in front, so a
// text reader sees which refusal it is. A refusal that is not this door's (not
// signed in, a dead session) keeps the ordinary rendering.
func grantUseRefusal(err error) error {
	mapped := api.MapError(err)
	code := api.ServerCodeOf(err)
	if !strings.HasPrefix(code, "GRANT_") && code != "BAD_USER_INPUT" {
		return api.MapErrorKeepingCode(err)
	}
	return api.WithCode(exitcode.Newf(exitcode.FromError(mapped), "%s: %s", code, mapped.Error()), code)
}

// The grant id stays a placeholder: a refusal never repeats a typed argument (#2898).
func grantUseNotConfirmed(why string, cause error) error {
	e := exitcode.Newf(exitcode.Unavailable, "grant use not confirmed (%s). The use may already be recorded, and a one-use grant is then spent. It was not retried. Do not run this again yet: read the grant first with `amalit team grant get <grant-id>` (the id you passed) and compare useCount", why)
	if cause != nil {
		return api.WithServerCode(e, cause)
	}
	return e
}
