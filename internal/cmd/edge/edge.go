// Package edge implements `hadron edge ...` — directed, labeled
// connections between two nodes.
package edge

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// edgeDTO is the stable --json shape for an edge (spec 037 — first-class
// edges: name is optional, loc is the identity).
type edgeDTO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Loc        string `json:"loc"`
	IsRunnable bool   `json:"isRunnable"`
	Priority   int    `json:"priority"`
	SourceID   string `json:"sourceId"`
	SourceLoc  string `json:"sourceLoc"`
	TargetID   string `json:"targetId"`
	TargetLoc  string `json:"targetLoc"`
	// SourceEdgeSetSeq is the source node's edge-set marker as this save's own
	// transaction left it (hadron-server#6049). A pointer with NO omitempty: 0
	// is a real marker (nothing recorded before this write) and prints as 0;
	// null means the server answered null (the edge is held in another memory
	// than its source's) or predates the field, and tells a client to re-read
	// the node's edges.
	SourceEdgeSetSeq *int `json:"sourceEdgeSetSeq"`
}

// edgeDTOFrom maps a created/updated edge result into the DTO. The mutation
// projections share the same field set (id, name, loc, isRunnable, priority,
// source, target).
func edgeDTOFrom(e *api.EdgeSaved) edgeDTO {
	n := ""
	if e.Name != nil {
		n = *e.Name
	}
	run := false
	if e.IsRunnable != nil {
		run = *e.IsRunnable
	}
	return edgeDTO{
		ID: e.ID, Name: n, Loc: e.Loc, IsRunnable: run, Priority: e.Priority,
		SourceID: e.SourceID, SourceLoc: e.SourceLoc, TargetID: e.TargetID, TargetLoc: e.TargetLoc,
		SourceEdgeSetSeq: e.SourceEdgeSetSeq,
	}
}

func NewCmdEdge(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "edge <command>",
		Aliases: []string{"edges"},
		Short:   "Link two nodes, see a node's links, change or remove a link",
		Long: `An edge is a one-way link from one node (a note) to another, with a
relationship name such as routes-to or supersedes. Edges connect your notes:

  edge create   link two nodes
  edge list     see what a node links to and what links to it, or list edges
  edge get      show one edge
  edge update   change a link's name or settings
  edge rm       remove a link (neither node is deleted)

Edges are addressed by an edge id, which edge create prints and edge list
shows in its EDGE-ID column.

An edge can also carry settings that only automation reads (flows and
runnable tasks): runnable, priority, condition and data. An ordinary link
needs none of them; edge create --help explains each.`,
		Example: `  hadron edge create -m hrn:mem:acme.com:kb --from findings:flaky-ci --to start-here --name routes-to
  hadron edge list start-here -m hrn:mem:acme.com:kb`,
	}
	cmd.AddCommand(newCmdLs(f))
	cmd.AddCommand(newCmdGet(f))
	cmd.AddCommand(newCmdAdd(f))
	cmd.AddCommand(newCmdUpdate(f))
	cmd.AddCommand(newCmdRm(f))
	return cmd
}

// parseJSONFlag parses an explicitly-set JSON-valued flag. Callers
// only invoke it when the flag was passed, so an empty value is a
// usage error rather than a silent no-op.
func parseJSONFlag(name, value string) (*json.RawMessage, error) {
	if !json.Valid([]byte(value)) {
		return nil, exitcode.Newf(exitcode.Usage, "--%s must be valid JSON", name)
	}
	raw := json.RawMessage(value)
	return &raw, nil
}
