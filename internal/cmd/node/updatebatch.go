package node

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// updateBatchDTO is the stable --json shape of `node update-batch`: what the
// server's updateNodes returns (hadron-cli#4068). reason and revision are null
// when the server gives none.
type updateBatchDTO struct {
	DryRun  bool                  `json:"dryRun"`
	Results []updateBatchEntryDTO `json:"results"`
	// Warnings is the reverse-link advice the server filed on the call (cli#4533); the key
	// is absent when there is none, so the output is as before.
	Warnings []cmdutil.WarningDTO `json:"warnings,omitempty"`
}

type updateBatchEntryDTO struct {
	Ref      string  `json:"ref"`
	Status   string  `json:"status"`
	Reason   *string `json:"reason"`
	Revision *int    `json:"revision"`
}

func newCmdUpdateBatch(f *cmdutil.Factory) *cobra.Command {
	var (
		memory, reason, nodeType, objectType string
		tags                                 []string
		seq                                  int
		clearTags, clearObjectType, clearSeq bool
		dryRun                               bool
	)
	cmd := &cobra.Command{
		Use:   "update-batch <ref>...",
		Short: "Change the type, tags, collection or position of several nodes at once",
		Long: `Change the same classification fields on several nodes in one request: the node
type, the tags, the collection (object type) and the position (seq). Nothing
else can be changed this way; use node update for one node's other fields.

Name each node as you would for node get: by its URN
(hrn:node:<root>:<memory>:<loc>), its ID, its event code URN, or its loc
together with -m. Give at least one field to change, and --reason, which is
recorded in each changed node's version history. --dry-run reports what would
change and writes nothing.

--tag replaces the whole tag set; --clear-tags empties it. A blank --type or
--tag is refused. --object-type ""
and --clear-object-type both take a record out of its collection. A field and
its --clear flag cannot be combined.

The batch is not all-or-nothing: each node is changed on its own, so one node
can be refused while the others are changed. One line is printed per node, in
the order given:

  UPDATED       changed, with its new revision number
  WOULD_UPDATE  a dry run: would be changed
  UNCHANGED     already has these values
  SKIPPED       refused, with the server's reason code
  UNAVAILABLE   not found, or not visible to you (the server does not say which)

--json prints {dryRun, results: [{ref, status, reason, revision}]}, with null
for a reason or revision that does not apply. ref is the reference as it was
sent: a bare loc comes back as its full node URN, and an event code URN as you
typed it.

Exit status, after the results are printed: 0 when every node is UPDATED,
WOULD_UPDATE or UNCHANGED; 1 when any node is SKIPPED; otherwise 4 when any
node is UNAVAILABLE.

The server takes at most 50 nodes per request and refuses a longer list, as it
does the same reference given twice. A server without batch updates is reported
and nothing is written.

A server fault is not a refusal. If the server fails partway (an internal error
or a lost answer), the nodes it handled before the fault stay written, and the
error does not list them. Run with --dry-run first: it judges every node and
the authoring claim as the real run would and writes nothing. After a fault, run
the same command again: the nodes already changed then read UNCHANGED.

One authoring claim (--authored-with) covers the whole batch, a dry run
included, and is recorded for every node the batch changes.`,
		Example: `  amalit node update-batch findings:a findings:b -m hrn:mem:acme.com:kb --tag review --reason "triage"
  amalit node update-batch hrn:node:acme.com:kb:findings:a hrn:node:acme.com:kb:findings:b --type info --reason "retype" --dry-run
  amalit node update-batch findings:a -m hrn:mem:acme.com:kb --clear-seq --reason "unorder" --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return exitcode.Newf(exitcode.Usage, "specify at least one node ref")
			}
			changed := cmd.Flags().Changed
			for _, c := range []struct {
				set, clear  bool
				name, other string
			}{
				{changed("tag"), clearTags, "--tag", "--clear-tags"},
				{changed("object-type"), clearObjectType, "--object-type", "--clear-object-type"},
				{changed("seq"), clearSeq, "--seq", "--clear-seq"},
			} {
				if c.set && c.clear {
					return exitcode.Newf(exitcode.Usage, "%s cannot be combined with %s", c.name, c.other)
				}
			}
			// A batch writes up to 50 nodes, so a value that can only be a slip
			// is refused here rather than sent to every one of them.
			if changed("type") && strings.TrimSpace(nodeType) == "" {
				return exitcode.Newf(exitcode.Usage, "--type must not be blank")
			}
			for _, tag := range tags {
				if strings.TrimSpace(tag) == "" {
					return exitcode.Newf(exitcode.Usage, "--tag must not be blank (use --clear-tags to remove every tag)")
				}
			}
			if changed("seq") && (seq < math.MinInt32 || seq > math.MaxInt32) {
				return exitcode.Newf(exitcode.Usage, "--seq must be between %d and %d", math.MinInt32, math.MaxInt32)
			}
			// Only what was asked for goes into the patch: a nil field keeps
			// the stored value.
			var patch gqltypes.NodeClassificationPatch
			if changed("type") {
				patch.NodeType = &nodeType
			}
			if changed("tag") {
				patch.Tags = &tags
			}
			if clearTags {
				patch.Tags = &[]string{}
			}
			if changed("object-type") {
				// "" is node update's spelling of the clear, and is sent as it
				// sends it: the server stores a blank objectType as null
				// (hadron-server#725, normalizeObjectType on every node write).
				raw, err := json.Marshal(objectType)
				if err != nil {
					return err
				}
				patch.ObjectType = raw
			}
			if clearObjectType {
				patch.ObjectType = json.RawMessage("null")
			}
			if changed("seq") {
				patch.Seq = json.RawMessage(strconv.Itoa(seq))
			}
			if clearSeq {
				patch.Seq = json.RawMessage("null")
			}
			if patch.NodeType == nil && patch.Tags == nil && patch.ObjectType == nil && patch.Seq == nil {
				return exitcode.Newf(exitcode.Usage, "nothing to change — pass --type, --tag, --clear-tags, --object-type, --clear-object-type, --seq or --clear-seq")
			}
			if strings.TrimSpace(reason) == "" {
				return exitcode.Newf(exitcode.Usage, "--reason is required")
			}
			// As in `node get`: a qualified ref the server would refuse exits 2
			// before any request.
			for _, ref := range args {
				if cmdutil.IsEventCodeRef(ref) || !cmdutil.IsQualifiedNodeRef(ref) {
					continue
				}
				if _, err := cmdutil.BatchNodeRef("", ref); err != nil {
					return err
				}
			}

			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			// Bare locs take the saved active memory when -m is absent (cli#1236).
			memory = cmdutil.MemoryOrActive(f, cmd, memory, args...)
			if memory, err = cmdutil.ResolveMemoryRefForNodes(cmd, client, memory); err != nil {
				return err
			}
			resolved, absent, err := resolveEventCodeRefs(cmd, client, memory, args)
			if err != nil {
				return err
			}
			// Repeats are kept: the server judges them.
			sendable := make([]string, 0, len(resolved))
			for _, ref := range resolved {
				out, err := cmdutil.BatchNodeRef(memory, ref)
				if err != nil {
					return err
				}
				sendable = append(sendable, out)
			}

			dto := updateBatchDTO{DryRun: dryRun, Results: []updateBatchEntryDTO{}}
			if len(sendable) > 0 {
				// One claim for the whole call (cli#4129), the dry run's too: the
				// server judges it once, before any node is read. Nil is omitted.
				input := &gen.UpdateNodesInput{Nodes: sendable, Patch: &patch, Reason: reason, AuthoredWith: cmdutil.AuthoredWith(cmd.Context())}
				if dryRun {
					input.DryRun = &dryRun
				}
				resp, err := gen.UpdateNodes(cmd.Context(), client, input)
				if err != nil {
					return updateBatchError(err, dryRun)
				}
				if resp == nil || resp.UpdateNodes == nil || len(resp.UpdateNodes.Results) != len(sendable) {
					return exitcode.Newf(exitcode.Error, "updateNodes did not return one result per node; check the nodes before relying on this change")
				}
				dto.DryRun = resp.UpdateNodes.DryRun
				for _, r := range resp.UpdateNodes.Results {
					dto.Results = append(dto.Results, updateBatchEntryDTO{
						Ref: r.Ref, Status: string(r.Status), Reason: r.Reason, Revision: r.Revision,
					})
				}
			}
			dto.Results = withEventCodes(args, absent, dto.Results)
			dto.Warnings = cmdutil.CollectedReverseLinkWarnings(cmd.Context())

			if err := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				return renderUpdateBatch(w, dto)
			}); err != nil {
				return err
			}
			return updateBatchExit(dto.Results)
		},
	}
	cmd.Flags().StringVarP(&memory, "memory", "m", "", "memory (hrn:mem:<root>:<slug>) to resolve a bare <loc> against; when omitted, the active memory (memory set-active)")
	cmd.Flags().StringVar(&nodeType, "type", "", "new node type")
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "replace tags (repeatable)")
	cmd.Flags().BoolVar(&clearTags, "clear-tags", false, "remove every tag")
	cmd.Flags().StringVar(&objectType, "object-type", "", `new collection for the records ("" makes them ordinary nodes)`)
	cmd.Flags().BoolVar(&clearObjectType, "clear-object-type", false, "make the records ordinary nodes")
	cmd.Flags().IntVar(&seq, "seq", 0, "position among sibling nodes, lower first (0 is a real position)")
	cmd.Flags().BoolVar(&clearSeq, "clear-seq", false, "remove the position")
	cmd.Flags().StringVar(&reason, "reason", "", "why this change is made (required; recorded in version history)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report what would change without writing")
	return cmd
}

// updateBatchError renders a failed updateNodes call.
func updateBatchError(err error, dryRun bool) error {
	mapped := api.MapError(err)
	switch {
	case api.IsUpdateNodesUnsupported(err):
		return api.WithCause(exitcode.Newf(exitcode.FromError(mapped),
			"this server does not support batch updates yet; nothing was written"), err)
	case api.IsRefusedBeforeCommit(err) || api.RequestNotProcessed(err):
		return mapped
	case dryRun:
		return api.WithCause(exitcode.Newf(exitcode.FromError(mapped), "%s (this was a dry run: nothing was written)", mapped), err)
	}
	// Each node is its own transaction, so a fault or a lost answer can follow
	// writes that stand.
	return api.WithCause(exitcode.Newf(exitcode.FromError(mapped),
		"%s (some nodes may already have been changed; running this again is safe, and they then read UNCHANGED)", mapped), err)
}

// withEventCodes puts the rows back under the refs as given: an event code was
// sent as its node's id, and one that names nothing was not sent at all.
func withEventCodes(args, absent []string, rows []updateBatchEntryDTO) []updateBatchEntryDTO {
	gone := map[string]bool{}
	for _, ref := range absent {
		gone[ref] = true
	}
	out := make([]updateBatchEntryDTO, 0, len(args))
	next := 0
	for _, ref := range args {
		switch {
		case gone[ref]:
			out = append(out, updateBatchEntryDTO{Ref: ref, Status: string(gen.UpdateNodesStatusUnavailable)})
			continue
		case cmdutil.IsEventCodeRef(ref):
			rows[next].Ref = ref
		}
		out = append(out, rows[next])
		next++
	}
	return out
}

func renderUpdateBatch(w io.Writer, dto updateBatchDTO) error {
	for _, r := range dto.Results {
		line := output.SanitizeLine(r.Status) + "  " + output.SanitizeLine(r.Ref)
		switch {
		case r.Status == string(gen.UpdateNodesStatusSkipped) && r.Reason != nil:
			line += "  " + output.SanitizeLine(*r.Reason)
		case r.Status == string(gen.UpdateNodesStatusUpdated) && r.Revision != nil:
			line += fmt.Sprintf("  revision %d", *r.Revision)
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

// updateBatchExit is 0 only when every node is in the asked state (or would be).
// A refusal outranks an unavailable node; a status this CLI does not know is
// not read as success.
func updateBatchExit(rows []updateBatchEntryDTO) error {
	unavailable := false
	for _, r := range rows {
		switch gen.UpdateNodesStatus(r.Status) {
		case gen.UpdateNodesStatusUpdated, gen.UpdateNodesStatusWouldUpdate, gen.UpdateNodesStatusUnchanged:
		case gen.UpdateNodesStatusUnavailable:
			unavailable = true
		default:
			return exitcode.Silent(exitcode.Error)
		}
	}
	if unavailable {
		return exitcode.Silent(exitcode.NotFound)
	}
	return nil
}
