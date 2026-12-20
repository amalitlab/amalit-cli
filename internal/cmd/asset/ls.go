package asset

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// assetPageSize bounds one page of the listing scan. The server defaults to 20
// and the whole-scope contract is "every asset in the memory", so the listing
// pages to exhaustion rather than showing a default page and silently dropping
// the tail (#23).
const assetPageSize = 100

// assetDTO is the stable --json shape for one asset.
//
// PublicURL and Description are pointers because the server genuinely returns
// null for both — publicUrl when the deployment has no BASE_URL, the asset is
// not CLEAN, or its memory is encrypted. Flattening to "" would read as "the
// asset has an empty hotlink" rather than "there is no hotlink".
type assetDTO struct {
	ID          string  `json:"id"`
	URN         string  `json:"urn"`
	Filename    string  `json:"filename"`
	MimeType    string  `json:"mimeType"`
	SizeBytes   int     `json:"sizeBytes"`
	Description *string `json:"description"`
	ScanStatus  string  `json:"scanStatus"`
	// ScanSignature is the engine signature recorded when the verdict was
	// BLOCKED (#896) — the row is kept as an audit tombstone after its bytes
	// are deleted. A pointer, and null on every non-BLOCKED row: "" would read
	// as "scanned, matched nothing named", which is not what a CLEAN row means.
	ScanSignature       *string `json:"scanSignature"`
	UploadedAt          string  `json:"uploadedAt"`
	UploadedBy          *string `json:"uploadedBy"`
	DeletedAt           *string `json:"deletedAt"`
	MemoryID            string  `json:"memoryId"`
	PublicURL           *string `json:"publicUrl"`
	PublicLinkEnabled   bool    `json:"publicLinkEnabled"`
	CanManagePublicLink bool    `json:"canManagePublicLink"`
	PublicLinkAvailable bool    `json:"publicLinkAvailable"`
}

// assetListDTO is the stable --json shape for a listing.
type assetListDTO struct {
	Memory string     `json:"memory"`
	Total  int        `json:"total"`
	Assets []assetDTO `json:"assets"`
}

// assetAllDTO is the stable --json shape for the cross-memory list (--all,
// cli#1341): there is no single memory, and each asset carries its memoryId.
type assetAllDTO struct {
	Total  int        `json:"total"`
	Assets []assetDTO `json:"assets"`
}

// assetScanStatuses are the AssetScanStatus values --scan-status takes.
var assetScanStatuses = map[string]gen.AssetScanStatus{}

func init() {
	for _, s := range gen.AllAssetScanStatus {
		assetScanStatuses[strings.ToUpper(string(s))] = s
	}
}

func newCmdList(f *cmdutil.Factory) *cobra.Command {
	var memories []string
	var mime, org, scanStatus string
	var mine, includeDeleted, all bool
	var limit, offset int
	var sortFlags []string
	cmd := &cobra.Command{
		Use:     "list -m <memory> | --all",
		Aliases: []string{"ls"},
		Short:   "List a memory's assets, or every asset you can read",
		Long: `List the files held by one memory: id, filename, type, size, virus-scan status,
upload time and public-link state. CAN MANAGE says whether you may switch the
public link; AVAILABLE says whether this server serves public links at all.

-m is required, unless --all lists every asset held by a memory you can read.
With --all, -m is optional and repeatable and narrows to those memories, --org
to one organization, and --scan-status to one virus-scan status (PENDING,
CLEAN or BLOCKED); the table gains a MEMORY column. A -m memory you cannot
read, or that does not exist, contributes no assets (the others still list),
and such an --org gives an empty list; neither is "not found".

Everyone who can read the memory sees every uploader's files; --mine keeps only
yours. --include-deleted adds files deleted in the last 24 hours (asset restore
can still bring them back) and files the virus scan blocked.

Every asset is listed by default. --limit and --offset fetch one page instead.

--sort <field>[:asc|desc] orders the whole list, not a page, and is repeatable:
the first key orders it and each later one breaks ties, the asset's id last.
The fields are filename, mimeType, scanStatus, sizeBytes and uploadedAt; a
missing value sorts last in both directions; the direction is asc unless
given. Left out, the server's order (newest first) stands. A field twice is
the server's refusal (BAD_USER_INPUT, exit 2). An older server does not take
--sort: exit 2, nothing read.`,
		Example: `  amalit asset list -m hrn:mem:acme.com:kb
  amalit asset list -m hrn:mem:acme.com:kb --mine --mime image/png
  amalit asset list -m hrn:mem:acme.com:kb --include-deleted --json
  amalit asset list --all --mine
  amalit asset list --all --org acme.com --scan-status BLOCKED
  amalit asset list -m hrn:mem:acme.com:kb --sort sizeBytes:desc --sort filename`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			if !all {
				for _, name := range []string{"org", "scan-status"} {
					if changed(name) {
						return exitcode.Newf(exitcode.Usage, "--%s applies only with --all (the cross-memory list). Nothing was sent", name)
					}
				}
				if len(memories) != 1 || strings.TrimSpace(memories[0]) == "" {
					return exitcode.Newf(exitcode.Usage, "-m/--memory is required, once — asset listing is memory-addressed (or pass --all to list every asset you can read)")
				}
			}
			memory := ""
			if len(memories) > 0 {
				memory = memories[0]
			}
			if limit < 0 || offset < 0 {
				return exitcode.Newf(exitcode.Usage, "--limit and --offset must not be negative")
			}
			sortIn, err := parseAssetSort(cmd, sortFlags)
			if err != nil {
				return err
			}
			// `--limit 0` would ask the server for a zero-row page, which
			// silently reads as "no assets" rather than as the mistake it is.
			if cmd.Flags().Changed("limit") && limit == 0 {
				return exitcode.Newf(exitcode.Usage, "--limit must be at least 1 (omit it to list every asset)")
			}

			if all {
				return listAllAssets(cmd, f, allAssetsArgs{
					memories: memories, org: org, mime: mime, scanStatus: scanStatus,
					mine: mine, includeDeleted: includeDeleted, limit: limit, offset: offset, sort: sortIn,
				})
			}

			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memID, err := resolveMemoryID(cmd, client, memory)
			if err != nil {
				return err
			}

			var (
				collected []assetDTO
				total     int
			)
			// Bare `list` lists the whole memory, so page to exhaustion (#23).
			// An explicit --limit OR --offset is deliberate user-driven
			// pagination, so it is honored verbatim as a single page —
			// matching `spec list`. Paging on from an explicit --offset would
			// quietly return far more than the caller asked to page through.
			skip := offset
			pageSize := assetPageSize
			// Flag presence, not value: an explicit --offset 0 is paging too.
			single := cmd.Flags().Changed("limit") || cmd.Flags().Changed("offset")
			if limit > 0 {
				pageSize = limit
			}
			for {
				var (
					rows    []assetDTO
					hasMore bool
				)
				if len(sortIn) > 0 {
					// The sorted document: an older server rejects one that names `sort` (cli#4126).
					resp, err := gen.MemoryAssetsSorted(cmd.Context(), client, memID,
						optString(mime), optBool(mine), optBool(includeDeleted), &skip, &pageSize, sortIn)
					if err != nil {
						return mapSortedError(err)
					}
					if resp.MemoryAssets == nil {
						break
					}
					total, hasMore = resp.MemoryAssets.Total, resp.MemoryAssets.HasMore
					for _, a := range resp.MemoryAssets.Assets {
						if a != nil {
							rows = append(rows, assetDTO{
								ID: a.Id, URN: a.Urn, Filename: a.Filename, MimeType: a.MimeType,
								SizeBytes: a.SizeBytes, Description: a.Description,
								ScanStatus: string(a.ScanStatus), ScanSignature: a.ScanSignature,
								UploadedAt: a.UploadedAt, UploadedBy: a.UploadedBy, DeletedAt: a.DeletedAt,
								MemoryID: a.MemoryId, PublicURL: a.PublicUrl,
								PublicLinkEnabled: a.PublicLinkEnabled, CanManagePublicLink: a.CanManagePublicLink, PublicLinkAvailable: a.PublicLinkAvailable,
							})
						}
					}
					if len(resp.MemoryAssets.Assets) == 0 {
						break
					}
					skip += len(resp.MemoryAssets.Assets)
					collected = append(collected, rows...)
					if single || !hasMore {
						break
					}
					continue
				}
				resp, err := gen.MemoryAssets(cmd.Context(), client, memID,
					optString(mime), optBool(mine), optBool(includeDeleted), &skip, &pageSize)
				if err != nil {
					return api.MapError(err)
				}
				page := resp.MemoryAssets
				if page == nil {
					break
				}
				total = page.Total
				for _, a := range page.Assets {
					if a == nil {
						continue
					}
					collected = append(collected, assetDTO{
						ID: a.Id, URN: a.Urn, Filename: a.Filename, MimeType: a.MimeType,
						SizeBytes: a.SizeBytes, Description: a.Description,
						ScanStatus: string(a.ScanStatus), ScanSignature: a.ScanSignature,
						UploadedAt: a.UploadedAt,
						UploadedBy: a.UploadedBy, DeletedAt: a.DeletedAt,
						MemoryID: a.MemoryId, PublicURL: a.PublicUrl,
						PublicLinkEnabled: a.PublicLinkEnabled, CanManagePublicLink: a.CanManagePublicLink, PublicLinkAvailable: a.PublicLinkAvailable,
					})
				}
				if single || !page.HasMore || len(page.Assets) == 0 {
					break
				}
				skip += len(page.Assets)
			}

			dto := assetListDTO{
				Memory: cmdutil.CanonicalMemoryRef(memory),
				Total:  total,
				Assets: collected,
			}
			if dto.Assets == nil {
				dto.Assets = []assetDTO{}
			}

			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if len(dto.Assets) == 0 {
					fmt.Fprintf(w, "no assets in %s\n", dto.Memory)
					return nil
				}
				return assetTable(w, dto.Assets, false)
			})
		},
	}
	cmd.Flags().StringArrayVarP(&memories, "memory", "m", nil, "memory ID or fully-qualified URN (required; with --all optional and repeatable)")
	cmd.Flags().BoolVar(&all, "all", false, "list every asset held by a memory you can read")
	cmd.Flags().StringVar(&org, "org", "", "with --all: only assets in this organization's memories")
	cmd.Flags().StringVar(&scanStatus, "scan-status", "", "with --all: only assets with this virus-scan status (PENDING, CLEAN, BLOCKED)")
	cmd.Flags().StringVar(&mime, "mime", "", "only assets with this MIME type")
	cmd.Flags().BoolVar(&mine, "mine", false, "only assets you uploaded")
	cmd.Flags().BoolVar(&includeDeleted, "include-deleted", false, "include soft-deleted assets (restorable within the retention window)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum assets to fetch in one page (default: all)")
	cmd.Flags().IntVar(&offset, "offset", 0, "pagination offset (implies a single page)")
	cmd.Flags().StringArrayVar(&sortFlags, "sort", nil, cmdutil.SortFlagUsage(assetSortFields()))
	return cmd
}

// assetTable renders assets; withMemory adds the MEMORY column the
// cross-memory list needs.
func assetTable(w io.Writer, assets []assetDTO, withMemory bool) error {
	cols := []string{"ID", "FILENAME", "TYPE", "SIZE", "SCAN", "UPLOADED", "PUBLIC LINK", "CAN MANAGE", "AVAILABLE"}
	if withMemory {
		cols = append([]string{"MEMORY"}, cols...)
	}
	t := output.NewTable(w, cols...)
	for _, a := range assets {
		scan := a.ScanStatus
		// The signature is what makes a BLOCKED row actionable — which engine
		// matched, on a row whose bytes are gone. It is only ever set there, so
		// nothing else grows a column.
		if a.ScanSignature != nil && *a.ScanSignature != "" {
			scan += " (" + *a.ScanSignature + ")"
		}
		if a.DeletedAt != nil {
			scan += " (deleted)"
		}
		row := []string{output.SafeCell(a.ID), output.SafeCell(a.Filename), output.SafeCell(a.MimeType), humanSize(a.SizeBytes), output.SafeCell(scan), output.SafeCell(a.UploadedAt), output.SafeCell(publicLinkState(a.PublicLinkEnabled, a.PublicLinkAvailable, a.PublicURL)), fmt.Sprint(a.CanManagePublicLink), fmt.Sprint(a.PublicLinkAvailable)}
		if withMemory {
			row = append([]string{output.SafeCell(a.MemoryID)}, row...)
		}
		t.Row(row...)
	}
	return t.Flush()
}

type allAssetsArgs struct {
	memories              []string
	org, mime, scanStatus string
	mine, includeDeleted  bool
	limit, offset         int
	sort                  []*gen.AssetSortInput
}

// listAllAssets is asset list --all: the cross-memory assets() list (#891).
// It pages to exhaustion like the per-memory list (#23) unless --limit or
// --offset asks for one page.
func listAllAssets(cmd *cobra.Command, f *cmdutil.Factory, a allAssetsArgs) error {
	changed := cmd.Flags().Changed
	filter := &gen.AssetFilter{}
	if changed("memory") {
		for _, m := range a.memories {
			if strings.TrimSpace(m) == "" {
				return exitcode.Newf(exitcode.Usage, "-m/--memory is empty: name a memory, or drop -m to list every memory. Nothing was sent")
			}
		}
		for _, m := range a.memories {
			filter.MemoryRefs = append(filter.MemoryRefs, cmdutil.CanonicalMemoryRef(m))
		}
	}
	if changed("scan-status") {
		s, ok := assetScanStatuses[strings.ToUpper(strings.TrimSpace(a.scanStatus))]
		if !ok {
			return exitcode.Newf(exitcode.Usage, "invalid --scan-status (want PENDING, CLEAN or BLOCKED). Nothing was sent")
		}
		filter.ScanStatus = &s
	}
	if changed("mime") {
		if strings.TrimSpace(a.mime) == "" {
			return exitcode.Newf(exitcode.Usage, "--mime is empty: name a MIME type, or drop the flag. Nothing was sent")
		}
		m := strings.TrimSpace(a.mime)
		filter.MimeType = &m
	}
	filter.Mine = optBool(a.mine)
	filter.IncludeDeleted = optBool(a.includeDeleted)
	var orgArg *string
	if changed("org") {
		if strings.TrimSpace(a.org) == "" {
			return exitcode.Newf(exitcode.Usage, "--org is empty: name an organization, or drop the flag. Nothing was sent")
		}
		o := strings.TrimSpace(a.org)
		orgArg = &o
	}
	if a.limit < 0 || a.offset < 0 {
		return exitcode.Newf(exitcode.Usage, "--limit and --offset must not be negative")
	}
	if changed("limit") && a.limit == 0 {
		return exitcode.Newf(exitcode.Usage, "--limit must be at least 1 (omit it to list every asset)")
	}

	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	dto := assetAllDTO{Assets: []assetDTO{}}
	// Flag presence, not value: an explicit --offset 0 is paging too.
	single := changed("limit") || changed("offset")
	skip, size := a.offset, assetPageSize
	if a.limit > 0 {
		size = a.limit
	}
	for {
		var (
			rows   []assetDTO
			total  int
			served int
		)
		if len(a.sort) > 0 {
			// The sorted document: an older server rejects one that names `sort` (cli#4126).
			resp, err := gen.ListAssetsSorted(cmd.Context(), client, filter, &size, &skip, orgArg, a.sort)
			if err != nil {
				return mapSortedError(err)
			}
			total, served = resp.Assets.Total, len(resp.Assets.Items)
			for _, x := range resp.Assets.Items {
				if x != nil {
					rows = append(rows, assetDTO{
						ID: x.Id, URN: x.Urn, Filename: x.Filename, MimeType: x.MimeType,
						SizeBytes: x.SizeBytes, Description: x.Description,
						ScanStatus: string(x.ScanStatus), ScanSignature: x.ScanSignature,
						UploadedAt: x.UploadedAt, UploadedBy: x.UploadedBy, DeletedAt: x.DeletedAt,
						MemoryID: x.MemoryId, PublicURL: x.PublicUrl,
						PublicLinkEnabled: x.PublicLinkEnabled, CanManagePublicLink: x.CanManagePublicLink, PublicLinkAvailable: x.PublicLinkAvailable,
					})
				}
			}
		} else {
			resp, err := gen.ListAssets(cmd.Context(), client, filter, &size, &skip, orgArg)
			if err != nil {
				return api.MapError(err)
			}
			total, served = resp.Assets.Total, len(resp.Assets.Items)
			for _, x := range resp.Assets.Items {
				if x != nil {
					rows = append(rows, assetDTO{
						ID: x.Id, URN: x.Urn, Filename: x.Filename, MimeType: x.MimeType,
						SizeBytes: x.SizeBytes, Description: x.Description,
						ScanStatus: string(x.ScanStatus), ScanSignature: x.ScanSignature,
						UploadedAt: x.UploadedAt, UploadedBy: x.UploadedBy, DeletedAt: x.DeletedAt,
						MemoryID: x.MemoryId, PublicURL: x.PublicUrl,
						PublicLinkEnabled: x.PublicLinkEnabled, CanManagePublicLink: x.CanManagePublicLink, PublicLinkAvailable: x.PublicLinkAvailable,
					})
				}
			}
		}
		dto.Total = total
		dto.Assets = append(dto.Assets, rows...)
		// Advance by the rows served, nil items included, as the page's own count.
		skip += served
		if single || served == 0 || skip >= total {
			break
		}
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		if len(dto.Assets) == 0 {
			fmt.Fprintln(w, "no assets")
			return nil
		}
		return assetTable(w, dto.Assets, true)
	})
}

// optString / optBool return nil for the zero value so genqlient omits the
// variable rather than sending an explicit null — the server reads an omitted
// filter as "no filter" and a null as a value.
func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func optBool(b bool) *bool {
	if !b {
		return nil
	}
	return &b
}

// humanSize renders a byte count for the table. Assets are files, and a raw
// byte count is the wrong unit for a human scanning a list.
func humanSize(n int) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := int64(n) / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// assetSortFields are the AssetSortField values the schema offers, the only keys --sort takes.
func assetSortFields() []string {
	out := make([]string, 0, len(gen.AllAssetSortField))
	for _, f := range gen.AllAssetSortField {
		out = append(out, string(f))
	}
	return out
}

// parseAssetSort reads --sort before anything is sent (cli#4126): keys only from the schema's enum. A field given
// twice is the server's refusal, shown as it comes.
func parseAssetSort(cmd *cobra.Command, values []string) ([]*gen.AssetSortInput, error) {
	if !cmd.Flags().Changed("sort") {
		return nil, nil
	}
	keys, err := cmdutil.ParseSortKeys("--sort", values, assetSortFields(), []string{string(gqltypes.SortDirectionAsc), string(gqltypes.SortDirectionDesc)})
	if err != nil {
		return nil, err
	}
	out := make([]*gen.AssetSortInput, 0, len(keys))
	for _, k := range keys {
		in := &gen.AssetSortInput{Field: gen.AssetSortField(k.Field)}
		if k.Direction != "" {
			d := gqltypes.SortDirection(k.Direction)
			in.Direction = &d
		}
		out = append(out, in)
	}
	return out, nil
}

// mapSortedError maps a sorted read's error: a server from before hadron-server#6967 rejected the document before
// anything was read (exit 2, fixed words); every other error, a refused sort included, goes through MapError as is.
func mapSortedError(err error) error {
	if api.IsSortUnsupported(err) {
		return exitcode.Newf(exitcode.Usage, "this server does not take --sort (it is too old): nothing was read; list without --sort")
	}
	return api.MapError(err)
}
