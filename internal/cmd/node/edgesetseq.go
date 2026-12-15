package node

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/spf13/cobra"

	"github.com/Khan/genqlient/graphql"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// edgeSetSeqField is `node get --json`'s edgeSetSeq (hadron-cli#3938,
// hadron-server#6049): the node's edge-set marker, to compare with the marker an
// edge save returned (edge create|update|rm --json sourceEdgeSetSeq). A node
// read whose marker is at least as large includes that save.
//
// It prints as the number (0 is a real marker: no edge write recorded yet) or
// as null (the server answered null: an inherited, branch-only or install view,
// or the server predates the field: a client given null re-reads the edges). The
// key exists only on a read that asked for it, so `node next --json` and the
// other callers of detailDTO do not grow a key they cannot fill.
type edgeSetSeqField struct {
	read bool
	seq  *int
}

func (e edgeSetSeqField) IsZero() bool { return !e.read }

func (e edgeSetSeqField) MarshalJSON() ([]byte, error) {
	if e.seq == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*e.seq)
}

func (e *edgeSetSeqField) UnmarshalJSON(b []byte) error {
	e.read = true
	e.seq = nil
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil
	}
	return json.Unmarshal(b, &e.seq)
}

// readEdgeSetSeqs reads the edge-set marker of the nodes sel names, keyed by
// node id. It is called BEFORE the content read: a marker read first is at or
// below the edge list read after it, so comparing it with a save's marker can
// only make a client re-read, never trust a list that lacks the save.
//
// A server without the field (a validation refusal of edgeSetSeq or nodeBatch
// alone: nothing ran) yields a nil map, so every node reports null. Any other
// failure is mapped and returned; it is never read as "no marker".
func readEdgeSetSeqs(cmd *cobra.Command, client graphql.Client, sel revisionSelector) (map[string]*int, error) {
	out := map[string]*int{}
	ask := func(refs []string, memory, prefix *string) (*gen.NodeEdgeSetSeqsNodeBatchNodeBatchResult, error) {
		resp, err := gen.NodeEdgeSetSeqs(cmd.Context(), client, refs, memory, prefix)
		if err != nil {
			return nil, err
		}
		if resp.NodeBatch == nil {
			return nil, exitcode.Newf(exitcode.Error, "the server returned no result for the node edge-set marker read")
		}
		for _, n := range resp.NodeBatch.Nodes {
			if n != nil {
				out[n.Id] = n.EdgeSetSeq
			}
		}
		return resp.NodeBatch, nil
	}
	fail := func(err error) (map[string]*int, error) {
		if api.IsFrameworkValidationRejectingSuccessor(err, "edgeSetSeq", nil, nil) ||
			api.IsFrameworkValidationRejectingSuccessor(err, "nodeBatch", nil, nil) {
			return nil, nil
		}
		var coded *exitcode.CodedError
		if errors.As(err, &coded) {
			return nil, err
		}
		return nil, api.MapError(err)
	}
	// byRefs follows a byte-capped answer through its omitted refs, as
	// liveRevisions does; a pass that makes no progress ends the loop.
	byRefs := func(refs []string) error {
		for start := 0; start < len(refs); start += api.NodeBatchCap {
			end := min(start+api.NodeBatchCap, len(refs))
			pending := refs[start:end]
			for len(pending) > 0 {
				r, err := ask(pending, nil, nil)
				if err != nil {
					return err
				}
				if r == nil || !r.Truncated || len(r.Omitted) == 0 {
					break
				}
				if len(r.Omitted) >= len(pending) {
					return exitcode.Newf(exitcode.Error, "the server made no progress reading node edge-set markers: it left out all %d requested nodes", len(pending))
				}
				pending = r.Omitted
			}
		}
		return nil
	}
	var err error
	if sel.prefix != nil {
		var r *gen.NodeEdgeSetSeqsNodeBatchNodeBatchResult
		if r, err = ask(nil, sel.memory, sel.prefix); err == nil && r != nil && r.Truncated {
			err = byRefs(r.Omitted)
		}
	} else {
		err = byRefs(sel.refs)
	}
	if err != nil {
		return fail(err)
	}
	return out, nil
}
