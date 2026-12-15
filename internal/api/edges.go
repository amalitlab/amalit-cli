package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Khan/genqlient/graphql"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
)

// Edge-set marker wrappers (hadron-cli#3938, hadron-server#6049).
//
// Each one sends the operation that selects the marker FIRST and only when the
// server refuses that very field at validation (so nothing ran) sends the plain
// operation, which every server answers. No probe goes before the call, and a
// write is never re-sent after any other answer: a refusal, a missing edge, an
// auth failure, a 5xx, or a validation failure naming anything but the marker
// field comes back to the caller as the error it is.
//
// The test is field-specific on purpose. IsSchemaSkew matches ANY validation
// failure, so a document this build got wrong elsewhere would be re-sent as if
// the marker were the problem.

// EdgeSaved is what createEdge / updateEdge answered, free of generated types.
// SourceEdgeSetSeq is nil when the server answered null OR the server predates
// the field; the two read the same to a client (re-read the edges).
type EdgeSaved struct {
	ID         string
	Name       *string
	Loc        string
	IsRunnable *bool
	Priority   int
	Data       *json.RawMessage
	SourceID   string
	SourceLoc  string
	TargetID   string
	TargetLoc  string
	// SourceEdgeSetSeq is a pointer so that 0 (the marker before any recorded
	// edge write) stays distinct from null.
	SourceEdgeSetSeq *int
}

// markerRefused reports the validation refusal of the marker field (and
// nothing else) of a document that selects requireField.
func markerRefused(err error, requireField string) bool {
	return IsFrameworkValidationRejectingSuccessor(err, requireField, nil, nil)
}

// CreateEdgeWithMarker is gen.CreateEdge plus Edge.sourceEdgeSetSeq. A nil edge
// with a nil error means the server answered no edge.
func CreateEdgeWithMarker(ctx context.Context, client graphql.Client, sourceRef, targetRef, name string, loc, description *string, isRunnable *bool, priority *int, condition, data *json.RawMessage) (*EdgeSaved, error) {
	resp, err := gen.CreateEdgeMarked(ctx, client, sourceRef, targetRef, name, loc, description, isRunnable, priority, condition, data)
	if err == nil {
		e := resp.CreateEdge
		if e == nil {
			return nil, nil
		}
		out := &EdgeSaved{ID: e.Id, Name: e.Name, Loc: e.Loc, IsRunnable: e.IsRunnable, Priority: e.Priority, Data: e.Data, SourceEdgeSetSeq: e.SourceEdgeSetSeq}
		if e.Source != nil {
			out.SourceID, out.SourceLoc = e.Source.Id, e.Source.Loc
		}
		if e.Target != nil {
			out.TargetID, out.TargetLoc = e.Target.Id, e.Target.Loc
		}
		return out, nil
	}
	if !markerRefused(err, "sourceEdgeSetSeq") {
		return nil, err
	}
	plain, err := gen.CreateEdge(ctx, client, sourceRef, targetRef, name, loc, description, isRunnable, priority, condition, data)
	if err != nil {
		return nil, err
	}
	e := plain.CreateEdge
	if e == nil {
		return nil, nil
	}
	out := &EdgeSaved{ID: e.Id, Name: e.Name, Loc: e.Loc, IsRunnable: e.IsRunnable, Priority: e.Priority, Data: e.Data}
	if e.Source != nil {
		out.SourceID, out.SourceLoc = e.Source.Id, e.Source.Loc
	}
	if e.Target != nil {
		out.TargetID, out.TargetLoc = e.Target.Id, e.Target.Loc
	}
	return out, nil
}

// UpdateEdgeWithMarker is gen.UpdateEdge plus Edge.sourceEdgeSetSeq, with the
// same fallback as CreateEdgeWithMarker.
func UpdateEdgeWithMarker(ctx context.Context, client graphql.Client, edgeID string, name, loc, description *string, isRunnable *bool, priority *int, condition, data *json.RawMessage) (*EdgeSaved, error) {
	resp, err := gen.UpdateEdgeMarked(ctx, client, edgeID, name, loc, description, isRunnable, priority, condition, data)
	if err == nil {
		e := resp.UpdateEdge
		if e == nil {
			return nil, nil
		}
		out := &EdgeSaved{ID: e.Id, Name: e.Name, Loc: e.Loc, IsRunnable: e.IsRunnable, Priority: e.Priority, Data: e.Data, SourceEdgeSetSeq: e.SourceEdgeSetSeq}
		if e.Source != nil {
			out.SourceID, out.SourceLoc = e.Source.Id, e.Source.Loc
		}
		if e.Target != nil {
			out.TargetID, out.TargetLoc = e.Target.Id, e.Target.Loc
		}
		return out, nil
	}
	if !markerRefused(err, "sourceEdgeSetSeq") {
		return nil, err
	}
	plain, err := gen.UpdateEdge(ctx, client, edgeID, name, loc, description, isRunnable, priority, condition, data)
	if err != nil {
		return nil, err
	}
	e := plain.UpdateEdge
	if e == nil {
		return nil, nil
	}
	out := &EdgeSaved{ID: e.Id, Name: e.Name, Loc: e.Loc, IsRunnable: e.IsRunnable, Priority: e.Priority, Data: e.Data}
	if e.Source != nil {
		out.SourceID, out.SourceLoc = e.Source.Id, e.Source.Loc
	}
	if e.Target != nil {
		out.TargetID, out.TargetLoc = e.Target.Id, e.Target.Loc
	}
	return out, nil
}

// RemoveEdgeOrDelete deletes an edge through removeEdge and returns the source
// node's marker the delete left (nil when the server answered null). Against a
// server without removeEdge (a validation refusal of that mutation field alone,
// so nothing ran) it uses deleteEdge and the marker is nil.
func RemoveEdgeOrDelete(ctx context.Context, client graphql.Client, edgeRef string) (*int, error) {
	resp, err := gen.RemoveEdge(ctx, client, edgeRef)
	if err == nil {
		// A non-null field a conforming server never sends as null, but the
		// generated field is a pointer: a nil is an error, never a second delete.
		if resp.RemoveEdge == nil {
			return nil, errors.New("removeEdge returned no result")
		}
		return resp.RemoveEdge.SourceEdgeSetSeq, nil
	}
	if !markerRefused(err, "removeEdge") {
		return nil, err
	}
	if _, err := gen.DeleteEdge(ctx, client, edgeRef); err != nil {
		return nil, err
	}
	return nil, nil
}
