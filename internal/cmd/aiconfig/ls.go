package aiconfig

import (
	"context"
	"encoding/json"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/pagedread"
)

// aiConfigDTO is the stable --json shape for a masked AiServiceConfig.
// It carries every masked field the server exposes — never key material
// beyond apiKeyPreview.
type aiConfigDTO struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	OwnerType     string           `json:"ownerType"`
	OwnerID       string           `json:"ownerId"`
	Provider      string           `json:"provider"`
	Model         string           `json:"model"`
	HasAPIKey     bool             `json:"hasApiKey"`
	APIKeyPreview *string          `json:"apiKeyPreview"`
	Params        *json.RawMessage `json:"params"`
	Enabled       bool             `json:"enabled"`
	CreatedAt     string           `json:"createdAt"`
	UpdatedAt     *string          `json:"updatedAt"`
}

func newCmdLs(f *cmdutil.Factory) *cobra.Command {
	var agent string
	var withEndpoints bool
	var masked maskedListFlags
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List resolved AI configs, or masked configs by owner",
		Long: `List the masked set of AI service configs resolvable in an App's chat
context — every distinct config name a chat could select, deduped with the
innermost owner winning (App → Agent → Org → HadronServer), enabled only.

Output is masked: never key material, only hasApiKey and a short apiKeyPreview.

--app defaults to the configured App context (amalit app use / global --app);
you must be a member of that App. --agent narrows to an agent installed in it.
Both accept an ID or a URN. --with-endpoints adds the stored endpoint and the
server-resolved effective endpoint; it requires a server with endpoint support.

The resolved list is read to its end unless you pass --limit or --offset (and
no owner flag), which read one page of it: configs come in name order after the
innermost-owner dedup, --limit takes 0..200 (0 counts only), the text ends with
"showing N of T" when the page holds fewer configs than the total (--limit 0 prints the total alone) and, when more follow, the --offset that continues, and --json is
{items, total, hasMore}. The total counts the configs you may list; no provider
is called. A server older than 0.128.0 has no paged read and refuses.

For the uniform management list (including disabled configs), pass both
--owner-type and --owner-id. Owner types: APP, AGENT, ORGANIZATION,
HADRON_SERVER. The owner accepts an ID or URN (HADRON_SERVER: ID only).
Or pass --all-owners for the platform ADMIN/OWNER cross-owner view. The
server decides owner permissions; non-admin callers must name an owner.
These modes use aiServiceConfigs, not the resolved chat-context picker.
The global --app remains context; it never supplies this owner filter.
--agent and --with-endpoints describe the resolved mode; the management
page already includes endpoint and API style fields in JSON.

Only --owner-type, --owner-id and --all-owners select the management list;
--limit and --offset on their own page the resolved list above.
The management list is one name-ascending page (id breaks ties). --limit
defaults to the server's 20, cap 200; --limit 0 returns only the count.
--offset defaults to 0; increase it by the number of returned items to
continue. Its JSON is {items:[],total:N}.
Both views are masked: only hasApiKey and apiKeyPreview, never the key.`,
		Example: `  amalit ai-config list --app acme.com:juno-app
  amalit ai-config list --app acme.com:juno-app --agent acme.com:juno --json
  amalit ai-config list --owner-type APP --owner-id acme.com:juno-app --json
  amalit ai-config list --app acme.com:juno-app --limit 50 --offset 50
  amalit ai-config list --all-owners --limit 0 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if masked.requested(cmd) {
				return masked.run(cmd, f)
			}
			pf := pagedread.Flags{Limit: masked.limit, Offset: masked.offset}
			limit, offset, paged, err := pf.Resolve(cmd)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			appCtx, err := f.App()
			if err != nil {
				return err
			}
			const field, minServer = "resolveAiServiceConfigsPage", "0.128.0"
			// refuse maps one failed request: an older server with no page field is refused naming the
			// version; anything else is mapped as before (endpoint refusals keep their own sentence).
			refuse := func(err error, endpoints bool) error {
				if api.IsFrameworkValidationOnlyFor(err, field) {
					return pagedread.RefuseOlder(err, field, minServer)
				}
				if endpoints {
					return mapEndpointError(err)
				}
				return api.MapError(err)
			}
			// Each page is read with the urn, and without it once a server that predates it refuses it
			// (the same probe the unpaged list made); the answer is remembered so later pages do not repeat it.
			noURN := false
			if withEndpoints {
				fetch := func(ctx context.Context, limit, offset *int) (pagedread.Page[urnConfigDTO], error) {
					p := pagedread.Page[urnConfigDTO]{Items: []urnConfigDTO{}}
					if !noURN {
						resp, err := gen.ResolveAiServiceConfigsPageWithEndpointAndUrn(ctx, client, optional(appCtx), optional(agent), limit, offset)
						switch {
						case err == nil:
							pg := resp.ResolveAiServiceConfigsPage
							if pg == nil {
								return p, noPage()
							}
							p.Total, p.HasMore = pg.Total, pg.HasMore
							for _, c := range pg.Items {
								if c == nil {
									return p, nullRow()
								}
								p.Items = append(p.Items, urnConfigDTO{endpointConfigDTO: dtoFromEndpointFields(c.AiServiceConfigEndpointFields), URN: c.Urn})
							}
							return p, nil
						case isMissingURNField(err):
							noURN = true
						default:
							return p, refuse(err, true)
						}
					}
					old, err := gen.ResolveAiServiceConfigsPageWithEndpoint(ctx, client, optional(appCtx), optional(agent), limit, offset)
					if err != nil {
						return p, refuse(err, true)
					}
					pg := old.ResolveAiServiceConfigsPage
					if pg == nil {
						return p, noPage()
					}
					p.Total, p.HasMore = pg.Total, pg.HasMore
					for _, c := range pg.Items {
						if c == nil {
							return p, nullRow()
						}
						p.Items = append(p.Items, urnConfigDTO{endpointConfigDTO: dtoFromEndpointFields(c.AiServiceConfigEndpointFields)})
					}
					return p, nil
				}
				render := func(w io.Writer, configs []urnConfigDTO) error {
					showURN := false
					for _, c := range configs {
						showURN = showURN || hasURN(c.URN)
					}
					header := []string{"NAME", "OWNER", "PROVIDER", "MODEL", "ENABLED", "KEY", "STORED ENDPOINT", "EFFECTIVE ENDPOINT"}
					if showURN {
						header = append(header, "URN")
					}
					t := output.NewTable(w, header...)
					for _, c := range configs {
						key := endpointDisplay(c.APIKeyPreview, "—")
						enabled := "false"
						if c.Enabled {
							enabled = "true"
						}
						row := []string{output.SafeCell(c.Name), output.SafeCell(c.OwnerType), output.SafeCell(c.Provider), output.SafeCell(c.Model), output.SafeCell(enabled), output.SafeCell(key),
							output.SafeCell(endpointDisplay(c.Endpoint, "provider default")), output.SafeCell(endpointDisplay(c.EffectiveEndpoint, "server-derived"))}
						if showURN {
							row = append(row, output.SafeCell(urnCell(c.URN)))
						}
						t.Row(row...)
					}
					return t.Flush()
				}
				// The server lists each config name once, after its owner dedup, so the name is the de-dupe key.
				return listResolved(cmd, f, paged, limit, offset, fetch, func(c urnConfigDTO) string { return c.Name }, render)
			}
			fetch := func(ctx context.Context, limit, offset *int) (pagedread.Page[urnMaskedDTO], error) {
				p := pagedread.Page[urnMaskedDTO]{Items: []urnMaskedDTO{}}
				if !noURN {
					resp, err := gen.ResolveAiServiceConfigsPageWithUrn(ctx, client, optional(appCtx), optional(agent), limit, offset)
					switch {
					case err == nil:
						pg := resp.ResolveAiServiceConfigsPage
						if pg == nil {
							return p, noPage()
						}
						p.Total, p.HasMore = pg.Total, pg.HasMore
						for _, c := range pg.Items {
							if c == nil {
								return p, nullRow()
							}
							p.Items = append(p.Items, urnMaskedDTO{aiConfigDTO: aiConfigDTO{
								ID: c.Id, Name: c.Name, OwnerType: string(c.OwnerType), OwnerID: c.OwnerId,
								Provider: c.Provider, Model: c.Model, HasAPIKey: c.HasApiKey,
								APIKeyPreview: c.ApiKeyPreview, Params: c.Params, Enabled: c.Enabled,
								CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
							}, URN: c.Urn})
						}
						return p, nil
					case isMissingURNField(err):
						noURN = true
					default:
						return p, refuse(err, false)
					}
				}
				old, err := gen.ResolveAiServiceConfigsPage(ctx, client, optional(appCtx), optional(agent), limit, offset)
				if err != nil {
					return p, refuse(err, false)
				}
				pg := old.ResolveAiServiceConfigsPage
				if pg == nil {
					return p, noPage()
				}
				p.Total, p.HasMore = pg.Total, pg.HasMore
				for _, c := range pg.Items {
					if c == nil {
						return p, nullRow()
					}
					p.Items = append(p.Items, urnMaskedDTO{aiConfigDTO: aiConfigDTO{
						ID: c.Id, Name: c.Name, OwnerType: string(c.OwnerType), OwnerID: c.OwnerId,
						Provider: c.Provider, Model: c.Model, HasAPIKey: c.HasApiKey,
						APIKeyPreview: c.ApiKeyPreview, Params: c.Params, Enabled: c.Enabled,
						CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
					}})
				}
				return p, nil
			}
			render := func(w io.Writer, configs []urnMaskedDTO) error {
				showURN := false
				for _, c := range configs {
					showURN = showURN || hasURN(c.URN)
				}
				header := []string{"NAME", "OWNER", "PROVIDER", "MODEL", "ENABLED", "KEY"}
				if showURN {
					header = append(header, "URN")
				}
				t := output.NewTable(w, header...)
				for _, c := range configs {
					key := "—"
					if c.APIKeyPreview != nil && *c.APIKeyPreview != "" {
						key = *c.APIKeyPreview
					}
					enabled := "false"
					if c.Enabled {
						enabled = "true"
					}
					row := []string{output.SafeCell(c.Name), output.SafeCell(c.OwnerType), output.SafeCell(c.Provider), output.SafeCell(c.Model), output.SafeCell(enabled), output.SafeCell(key)}
					if showURN {
						row = append(row, output.SafeCell(urnCell(c.URN)))
					}
					t.Row(row...)
				}
				return t.Flush()
			}
			// The server lists each config name once, after its owner dedup, so the name is the de-dupe key.
			return listResolved(cmd, f, paged, limit, offset, fetch, func(c urnMaskedDTO) string { return c.Name }, render)
		},
	}
	cmd.Flags().StringVar(&agent, "agent", "", "Agent ID or URN to narrow the context")
	cmd.Flags().BoolVar(&withEndpoints, "with-endpoints", false, "include configured and server-resolved endpoints (requires newer server)")
	cmd.Flags().StringVar(&masked.ownerType, "owner-type", "", "masked owner list: APP, AGENT, ORGANIZATION or HADRON_SERVER (with --owner-id)")
	cmd.Flags().StringVar(&masked.ownerID, "owner-id", "", "masked list owner ID or URN (HADRON_SERVER: ID only)")
	cmd.Flags().BoolVar(&masked.allOwners, "all-owners", false, "masked cross-owner list; server requires platform ADMIN/OWNER")
	cmd.Flags().IntVar(&masked.limit, "limit", 20, "page size, 0..200 (0 counts only): with an owner flag the masked list's (server default 20); without one, one page of the resolved list (the resolved list is read whole when neither --limit nor --offset is given)")
	cmd.Flags().IntVar(&masked.offset, "offset", 0, "offset of the page: with an owner flag the masked list's, otherwise the resolved list's (the resolved list is read whole when neither --limit nor --offset is given)")
	return cmd
}

// nullRow is a null item in a page: a skipped row would still count toward the offset the next request skips.
func nullRow() error {
	return exitcode.Newf(exitcode.Unavailable, "server returned a null AI config row")
}

// noPage is the answer to a page the server left null: the field is not nullable, so it is a server fault.
func noPage() error {
	return exitcode.Newf(exitcode.Unavailable, "server returned no AI config page")
}

// listResolved reads the resolved list to its end, or one page when --limit/--offset asked for one, and prints it:
// a bare array for the whole list, {items, total, hasMore} and a footer for a page.
func listResolved[T any](cmd *cobra.Command, f *cmdutil.Factory, paged bool, limit, offset *int, fetch pagedread.Fetch[T], key func(T) string, render func(io.Writer, []T) error) error {
	if !paged {
		rows, err := pagedread.ReadAll(cmd.Context(), fetch, key, f.IOStreams.ErrOut, "the")
		if err != nil {
			return err
		}
		return output.Write(f.IOStreams, f.JSON, rows, func(w io.Writer) error { return render(w, rows) })
	}
	p, err := fetch(cmd.Context(), limit, offset)
	if err != nil {
		return err
	}
	return output.Write(f.IOStreams, f.JSON, p, func(w io.Writer) error {
		if !pagedread.CountOnly(limit) {
			if err := render(w, p.Items); err != nil {
				return err
			}
		}
		return pagedread.Footer(w, len(p.Items), p.Total, p.HasMore, pagedread.Start(offset), "configs you may list", limit)
	})
}

// optional returns nil for an empty string so the GraphQL variable is
// omitted rather than sent as an explicit null (lets the server's
// platform-admin "may omit appId" path apply).
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
