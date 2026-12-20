package grant

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func newCmdGet(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Show one action grant",
		Long: `Show one action grant by the id from amalit grant list.

You can read a grant made to you, and an ADMIN or OWNER of the grant's org can
read any grant in it. A grant that does not exist and one you may not see
both exit 4, with the same message, so the answer says nothing about whether
it exists.

--json gives id, principalType, principalId, principalHandle, organizationId,
organizationUrn, actions, expiresAt and createdAt (the same fields as one
amalit grant list row).`,
		Example: `  amalit grant get 01a18cf643247d0fa261f320ec74d878
  amalit grant get 01a18cf643247d0fa261f320ec74d878 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.PrincipalGrant(cmd.Context(), client, args[0])
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || resp.PrincipalGrant == nil {
				return exitcode.Newf(exitcode.NotFound, "grant not found, or not visible to you (the id given is not shown)")
			}
			dto := dtoFromFields(resp.PrincipalGrant.PrincipalGrantFields)
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				rows := [][2]string{
					{"id", dto.ID},
					{"grantee", dto.grantee()},
					{"org", output.Dash(dto.OrganizationURN)},
					{"actions", dto.actionList()},
					{"expiry", dto.expiry()},
					{"created", dto.CreatedAt},
				}
				for _, r := range rows {
					if _, err := fmt.Fprintf(w, "%-8s %s\n", r[0]+":", output.SafeCell(r[1])); err != nil {
						return err
					}
				}
				return nil
			})
		},
	}
}
