package node

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
	"io"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// edgeFlagUsage is the --edge help shared by node add and node update.
const edgeFlagUsage = `an outgoing edge, repeatable: <name>=<target>, or a JSON object with target (required), name, loc, description, runnable, type (a free-form label, relation when left off; nothing routes on it)`

// edgeSpec is the JSON form of --edge. Unknown keys are refused, so a typo
// in a key name is an error rather than an edge silently missing that field.
type edgeSpec struct {
	Target      string  `json:"target"`
	Name        *string `json:"name"`
	Loc         *string `json:"loc"`
	Description *string `json:"description"`
	Runnable    *bool   `json:"runnable"`
	// Type is the edge's type (cor:dmo:060:03, cli#3919): omitted when absent, so the
	// server's default (relation) applies; nothing routes on it.
	Type *string `json:"type"`
}

// parseEdgeFlags turns --edge values into the node-write edge inputs
// (cli#1341). The target is any form NodeEdgeInput.targetId takes (a node id,
// a node URN, or a loc in the node's own memory): the server resolves it.
// Every malformed value is a usage error before anything is sent.
func parseEdgeFlags(values []string) ([]*gqltypes.NodeEdgeInput, error) {
	out := []*gqltypes.NodeEdgeInput{}
	for _, raw := range values {
		v := strings.TrimSpace(raw)
		if v == "" {
			return nil, exitcode.Newf(exitcode.Usage, "--edge is empty: give <name>=<target> or a JSON object. Nothing was sent")
		}
		if strings.HasPrefix(v, "{") {
			var spec edgeSpec
			dec := json.NewDecoder(bytes.NewReader([]byte(v)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&spec); err != nil {
				return nil, exitcode.Newf(exitcode.Usage, "--edge (the value given is not shown) is not a valid edge object (keys: target, name, loc, description, runnable, type; name, loc, target, description and type are strings, runnable is true or false). Nothing was sent")
			}
			// A second Decode must hit EOF: More() reads a stray `]` or `}`
			// as the end of a container and would let `{…}]` through.
			var rest json.RawMessage
			if err := dec.Decode(&rest); !errors.Is(err, io.EOF) {
				return nil, exitcode.Newf(exitcode.Usage, "--edge (the value given is not shown) has trailing text after the JSON object. Nothing was sent")
			}
			if strings.TrimSpace(spec.Target) == "" {
				return nil, exitcode.Newf(exitcode.Usage, "--edge (the value given is not shown) has no target. Nothing was sent")
			}
			if spec.Type != nil && strings.TrimSpace(*spec.Type) == "" {
				return nil, exitcode.Newf(exitcode.Usage, "--edge (the value given is not shown) has an empty type: leave \"type\" out for the default (relation). Nothing was sent")
			}
			out = append(out, &gqltypes.NodeEdgeInput{
				TargetRef: strings.TrimSpace(spec.Target), Name: spec.Name, Loc: spec.Loc,
				Description: spec.Description, IsRunnable: spec.Runnable, Type: spec.Type,
			})
			continue
		}
		name, target, ok := strings.Cut(v, "=")
		name, target = strings.TrimSpace(name), strings.TrimSpace(target)
		if !ok || name == "" || target == "" {
			return nil, exitcode.Newf(exitcode.Usage, "--edge must be <name>=<target> (or a JSON object); the value given is not shown. Nothing was sent")
		}
		out = append(out, &gqltypes.NodeEdgeInput{TargetRef: target, Name: &name})
	}
	return out, nil
}
