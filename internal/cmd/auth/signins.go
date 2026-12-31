package auth

// `amalit auth sign-ins`: the caller's own connected sign-in providers over Query.mySignIns. It is the set of providers
// connected to the account, not a log of logins: the server returns no place, device or address, and not the email
// address either (hasEmail only). Read only: connecting and removing a sign-in are the server's own pages.

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// signInDTO and signInsDTO are the stable --json shape, and the only things the command prints: a field the server
// sends that is not here reaches neither the text nor --json.
type signInDTO struct {
	Provider                string  `json:"provider"`
	AddedAt                 *string `json:"addedAt"`
	CanDisconnect           bool    `json:"canDisconnect"`
	DisconnectBlockedReason *string `json:"disconnectBlockedReason"`
}

type signInsDTO struct {
	SignIns     []signInDTO `json:"signIns"`
	Connectable []string    `json:"connectable"`
	HasEmail    bool        `json:"hasEmail"`
}

// signInsOwnLoginLine is said with a refusal: the server answers only a person signed in as themselves.
const signInsOwnLoginLine = "this needs your own sign-in: an App key, a user API key, a worker session or an impersonation cannot read it; run `amalit auth login`"

func newCmdSignIns(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "sign-ins",
		Short: "List the sign-in providers connected to your account",
		Long: `List the providers connected to your account as ways to sign in (Apple, GitHub,
Google), whether you could remove each one, and which ones you can still
connect. This is the set of connected providers, not a log of logins: it shows
no place, device or address, and not your email address (only whether an email
address is a way to sign in).

ADDED is the date it was connected, or - for one connected before dates were
kept. A provider you cannot remove says why on a line below the table.

--json gives signIns (provider in lower case, addedAt or null, canDisconnect,
disconnectBlockedReason or null), connectable (lower case names) and hasEmail.
An empty signIns is [].

Only a person signed in as themselves can read it: an App key, a user API key,
a worker session or an impersonation is refused (exit 3 or 8, saying so). The CLI
only reads: connecting or removing a sign-in is done on the server's own pages.`,
		Example: `  amalit auth sign-ins
  amalit auth sign-ins --json | jq -r '.signIns[].provider'`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSignIns(cmd.Context(), f)
		},
	}
}

func runSignIns(ctx context.Context, f *cmdutil.Factory) error {
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	resp, err := gen.MySignIns(ctx, client)
	if err != nil {
		return signInsRefusal(err)
	}
	dto := toSignInsDTO(resp)
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		if len(dto.SignIns) == 0 {
			if _, err := fmt.Fprintln(w, "No provider sign-ins connected."); err != nil {
				return err
			}
		} else {
			t := output.NewTable(w, "PROVIDER", "ADDED", "CAN DISCONNECT")
			for _, s := range dto.SignIns {
				t.Row(output.SafeCell(s.Provider), output.SafeCell(orText(s.AddedAt, "-")), yesNo(s.CanDisconnect))
			}
			if err := t.Flush(); err != nil {
				return err
			}
			for _, s := range dto.SignIns {
				if s.DisconnectBlockedReason != nil {
					if _, err := fmt.Fprintf(w, "%s cannot be removed: %s\n", output.SafeCell(s.Provider), output.SafeCell(*s.DisconnectBlockedReason)); err != nil {
						return err
					}
				}
			}
		}
		connect := "none"
		if len(dto.Connectable) > 0 {
			cells := make([]string, len(dto.Connectable))
			for i, c := range dto.Connectable {
				cells[i] = output.SafeCell(c)
			}
			connect = strings.Join(cells, ", ")
		}
		_, err := fmt.Fprintf(w, "Email sign-in: %s\nCan still connect: %s\n", yesNo(dto.HasEmail), connect)
		return err
	})
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// toSignInsDTO copies exactly the DTO's fields, with the slices as [] and the provider names in lower case.
func toSignInsDTO(r *gen.MySignInsResponse) signInsDTO {
	d := signInsDTO{SignIns: []signInDTO{}, Connectable: []string{}}
	if r == nil || r.MySignIns == nil {
		return d
	}
	d.HasEmail = r.MySignIns.HasEmail
	for _, s := range r.MySignIns.SignIns {
		if s == nil {
			continue
		}
		d.SignIns = append(d.SignIns, signInDTO{
			Provider: strings.ToLower(string(s.Provider)), AddedAt: s.AddedAt,
			CanDisconnect: s.CanDisconnect, DisconnectBlockedReason: s.DisconnectBlockedReason,
		})
	}
	for _, c := range r.MySignIns.Connectable {
		d.Connectable = append(d.Connectable, strings.ToLower(string(c)))
	}
	return d
}

// signInsRefusal maps the read's failure by the usual exit codes, and adds the one line that says whose sign-in it
// needs to a refusal of the caller (exit 3 or 8, whatever code the server gave it).
func signInsRefusal(err error) error {
	mapped := api.MapErrorKeepingCode(err)
	code := exitcode.FromError(mapped)
	if code == exitcode.Forbidden || code == exitcode.AuthRequired || api.HasErrorCode(err, "IMPERSONATION_READ_ONLY") {
		return api.WithServerCode(exitcode.New(code, fmt.Errorf("%s; %s", mapped.Error(), signInsOwnLoginLine)), err)
	}
	return mapped
}
