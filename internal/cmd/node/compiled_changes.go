package node

import (
	"fmt"
	"io"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

// maxCompiledChangesRefs is the server's cap on refs per compiledPromptPartChanges
// call (cor:agt:040:12, #9117). Over it the CLI refuses locally and sends nothing.
const maxCompiledChangesRefs = 50

// noAnswerLine is the ONE line printed for a ref that got no answer. The server
// leaves out a ref the caller cannot read, a ref that names no node and a node
// that is not a compiled prompt alike, and so does the CLI: no step may tell
// them apart (cli#4617, no oracle for visibility).
const noAnswerLine = "no answer (not readable, or not a compiled prompt)"

type compiledChangePartDTO struct {
	Order  int    `json:"order"`
	Parent *int   `json:"parent"`
	Kind   string `json:"kind"`
	NodeID string `json:"nodeId"`
	RevNo  int    `json:"revNo"`
	Change string `json:"change"`
}

type compiledChangeResultDTO struct {
	Ref    string                  `json:"ref"`
	NodeID string                  `json:"nodeId"`
	RevNo  *int                    `json:"revNo"`
	Change string                  `json:"change"`
	Parts  []compiledChangePartDTO `json:"parts"`
	// typed is the ref as the person wrote it, for the text table's REF column
	// only; --json keeps Ref (the normalised ref) and never carries it.
	typed string
}

type compiledChangesDTO struct {
	Results    []compiledChangeResultDTO `json:"results"`
	Unanswered []string                  `json:"unanswered"`
}

func newCmdCompiledChanges(f *cmdutil.Factory) *cobra.Command {
	var memory string
	var showAll bool
	cmd := &cobra.Command{
		Use:   "compiled-changes <compiled-node-ref>...",
		Short: "Show whether a compile run now would change a compiled boot prompt (maintainers)",
		Long: `For maintainers of Agent boot prompts. amalit agent compile builds a boot prompt
from several source notes and saves it as a revision of a compiled node. This
command asks, for each compiled node you name, whether a compile run now would
change anything: it compares each source, include or replacing node the last
compile recorded with what that node is now. It writes nothing and shows no
text. (amalit node provenance lists what one revision was built from; this
says whether that is still current.)

Name each compiled node by its id or URN (a bare loc needs -m), up to 50 refs
(a ref given twice is asked once; a 32-digit id typed in capitals is read as
the same id in lower case). Each URN ref costs one lookup before the single
compile-state query, so a list of 50 URNs makes 50 small lookups (ids make
none). Each answered node shows its revision, one
overall CHANGE and how many parts changed:
  CHANGED    at least one part changed
  UNKNOWN    no part changed that could be checked, but at least one part
             cannot be checked (you cannot read it, or what its address names
             cannot be checked now), or the node has no usable compile record.
             UNKNOWN is never the same as UNCHANGED.
  UNCHANGED  every part is unchanged
Below the table, each node that is not UNCHANGED lists its parts that are not
UNCHANGED; --parts lists every part of every node.

A ref that gets no answer prints one line, "no answer (not readable, or not a
compiled prompt)", and appears under "unanswered" in --json. The same line
covers a node you cannot read, a ref that names no node and a node that is not
a compiled prompt, so it does not reveal which. The command exits 4 only when
no ref was answered.

The exit code reports the read, not the change: it is 0 whatever CHANGE says,
so a script reads CHANGE (--json: results[].change). More than 50 refs, or a
list too large for the server (BOOT_PROMPT_CHANGES_LIST_TOO_LARGE), is
refused and nothing is computed.`,
		Example: "  amalit node compiled-changes hrn:node:acme.com:iris-system:boot:compiled\n  amalit node compiled-changes boot:compiled -m hrn:mem:acme.com:iris-system --json\n  amalit node compiled-changes <id> <id> --parts",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			memory = cmdutil.MemoryOrActive(f, cmd, memory, args...)
			// Normalise every ref locally first; a repeat is asked once.
			var refs []string
			typedOf := map[string]string{}
			for _, a := range args {
				ref, err := cmdutil.BatchNodeRef(memory, lowerBareID(a))
				if err != nil {
					return err
				}
				if _, dup := typedOf[ref]; !dup {
					typedOf[ref] = strings.TrimSpace(a)
					refs = append(refs, ref)
				}
			}
			if len(refs) > maxCompiledChangesRefs {
				return exitcode.Newf(exitcode.Usage, "at most %d refs per call (%d given); split the list", maxCompiledChangesRefs, len(refs))
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			// The server answers by node id and leaves a ref out when it cannot
			// answer, so map each ref to an id first. A URN that names nothing
			// is just another ref with no answer.
			dto := compiledChangesDTO{Results: []compiledChangeResultDTO{}, Unanswered: []string{}}
			idOf := map[string]string{}
			var ids []string
			askedID := map[string]bool{}
			for _, ref := range refs {
				id, err := cmdutil.ResolveNodeURN(cmd, client, ref)
				if err != nil {
					// A ref that names nothing, that the caller may not see or that is
					// not a node is a ref with no answer, like one the server leaves
					// out; anything else (sign-in, transport, a server fault) fails the call.
					switch exitcode.FromError(err) {
					case exitcode.NotFound, exitcode.Forbidden, exitcode.Usage:
						continue
					}
					return err
				}
				idOf[ref] = id
				if !askedID[id] {
					askedID[id] = true
					ids = append(ids, id)
				}
			}
			answers := map[string]*gen.CompiledPromptPartChangesCompiledPromptPartChanges{}
			if len(ids) > 0 {
				resp, err := gen.CompiledPromptPartChanges(cmd.Context(), client, ids)
				if err != nil {
					return api.MapError(err)
				}
				for _, a := range resp.CompiledPromptPartChanges {
					if a == nil || !askedID[a.NodeId] {
						return exitcode.Newf(exitcode.Error, "server returned an answer for a node that was not asked")
					}
					if _, dup := answers[a.NodeId]; !dup {
						answers[a.NodeId] = a
					}
				}
			}
			for _, ref := range refs {
				// One pass in the order asked, so the order of "unanswered" says
				// nothing about why a ref has no answer.
				id, ok := idOf[ref]
				if !ok {
					dto.Unanswered = append(dto.Unanswered, ref)
					continue
				}
				a := answers[id]
				if a == nil {
					dto.Unanswered = append(dto.Unanswered, ref)
					continue
				}
				row := compiledChangeResultDTO{Ref: ref, NodeID: a.NodeId, RevNo: a.RevNo, Change: string(a.Change), Parts: []compiledChangePartDTO{}, typed: typedOf[ref]}
				for _, p := range a.Parts {
					if p == nil {
						return exitcode.Newf(exitcode.Error, "server returned an invalid part")
					}
					row.Parts = append(row.Parts, compiledChangePartDTO{Order: p.Order, Parent: p.Parent, Kind: p.Kind, NodeID: p.NodeId, RevNo: p.RevNo, Change: string(p.Change)})
				}
				dto.Results = append(dto.Results, row)
			}
			if err := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return renderCompiledChanges(w, dto, showAll) }); err != nil {
				return err
			}
			if len(dto.Results) == 0 {
				return exitcode.Newf(exitcode.NotFound, "no ref was answered: %s", noAnswerLine)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&memory, "memory", "m", "", "memory for a bare compiled-node loc; defaults to the active memory (memory set-active)")
	cmd.Flags().BoolVar(&showAll, "parts", false, "list every part of every node, not only the parts that are not UNCHANGED")
	return cmd
}

// lowerBareID reads a 32-digit hex id typed in capitals as the id the server
// holds (lower case). It touches nothing else: any other spelling goes on
// unchanged, so a ref's meaning never depends on its case.
func lowerBareID(ref string) string {
	t := strings.TrimSpace(ref)
	if len(t) != 32 {
		return ref
	}
	for _, c := range t {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return ref
		}
	}
	return strings.ToLower(t)
}

func renderCompiledChanges(w io.Writer, dto compiledChangesDTO, showAll bool) error {
	if len(dto.Results) > 0 {
		t := output.NewTable(w)
		t.Row("REF", "COMPILED NODE", "REVISION", "CHANGE", "CHANGED", "UNKNOWN", "PARTS")
		for _, r := range dto.Results {
			rev := "-"
			if r.RevNo != nil {
				rev = fmt.Sprint(*r.RevNo)
			}
			changed, unknown := 0, 0
			for _, p := range r.Parts {
				switch p.Change {
				case string(gen.CompiledPartChangeChanged):
					changed++
				case string(gen.CompiledPartChangeUnchanged):
				default: // UNKNOWN, and any word this CLI does not know, never reads as unchanged
					unknown++
				}
			}
			t.Row(output.SafeCell(r.typed), output.SafeCell(r.NodeID), rev, output.SafeCell(r.Change), fmt.Sprint(changed), fmt.Sprint(unknown), fmt.Sprint(len(r.Parts)))
		}
		if err := t.Flush(); err != nil {
			return err
		}
	}
	for _, r := range dto.Results {
		var rows []compiledChangePartDTO
		for _, p := range r.Parts {
			if showAll || p.Change != string(gen.CompiledPartChangeUnchanged) {
				rows = append(rows, p)
			}
		}
		if len(rows) == 0 || (!showAll && r.Change == string(gen.CompiledPartChangeUnchanged)) {
			continue
		}
		if _, err := fmt.Fprintf(w, "\nparts of %s:\n", output.SafeCell(r.NodeID)); err != nil {
			return err
		}
		t := output.NewTable(w)
		t.Row("ORDER", "PARENT", "KIND", "NODE", "REVISION", "CHANGE")
		for _, p := range rows {
			parent := "-"
			if p.Parent != nil {
				parent = fmt.Sprint(*p.Parent)
			}
			t.Row(fmt.Sprint(p.Order), parent, output.SafeCell(p.Kind), output.SafeCell(p.NodeID), fmt.Sprint(p.RevNo), output.SafeCell(p.Change))
		}
		if err := t.Flush(); err != nil {
			return err
		}
	}
	if len(dto.Unanswered) > 0 {
		if len(dto.Results) > 0 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		for _, ref := range dto.Unanswered {
			if _, err := fmt.Fprintf(w, "%s: %s\n", output.SafeCell(strings.TrimSpace(ref)), noAnswerLine); err != nil {
				return err
			}
		}
	}
	return nil
}
