package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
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
	// Type is the edge's type as the server answered it (cli#3919); "" when the
	// server predates the field, so a caller shows nothing rather than a guess.
	Type string
}

// markerRefused reports the validation refusal of the marker field (and
// nothing else) of a document that selects requireField.
func markerRefused(err error, requireField string) bool {
	return IsFrameworkValidationRejectingSuccessor(err, requireField, nil, nil)
}

// marked operations select two fields a server may lack: the marker
// (hadron-server#6049) and the edge type (hadron-server#6773). Either one, or both
// in one envelope, is the one refusal the plain operation answers (cli#3919).
func markedFieldsRefused(err error) bool {
	return IsFrameworkValidationRejectingSuccessor(err, "sourceEdgeSetSeq", []string{"type"}, nil) ||
		IsFrameworkValidationRejectingSuccessor(err, "type", []string{"sourceEdgeSetSeq"}, nil)
}

// edgeSaved builds the result from one answer's fields; the generated answer
// types differ per operation, so each caller reads its own endpoints.
func edgeSaved(id string, name *string, loc string, run *bool, prio int, data *json.RawMessage, seq *int, typ, sID, sLoc, tID, tLoc string) *EdgeSaved {
	return &EdgeSaved{ID: id, Name: name, Loc: loc, IsRunnable: run, Priority: prio, Data: data, SourceEdgeSetSeq: seq, Type: typ,
		SourceID: sID, SourceLoc: sLoc, TargetID: tID, TargetLoc: tLoc}
}

// CreateEdgeWithMarker is gen.CreateEdge plus Edge.sourceEdgeSetSeq and Edge.type.
// A nil edge with a nil error means the server answered no edge.
//
// A non-nil edgeType sends the typed operation, the only one whose document names
// the `type` argument, and its refusal is the answer: a server that lacks the
// argument cannot store the type, so falling back would drop what the user asked
// for (cli#3919). A nil edgeType sends the Marked operation and, on the
// field-specific refusal, the plain one, as before.
func CreateEdgeWithMarker(ctx context.Context, client graphql.Client, sourceRef, targetRef, name string, loc, description *string, isRunnable *bool, priority *int, condition, data *json.RawMessage, edgeType *string) (*EdgeSaved, error) {
	if edgeType != nil {
		resp, err := gen.CreateEdgeTyped(ctx, client, sourceRef, targetRef, name, loc, description, isRunnable, priority, condition, data, *edgeType)
		if err != nil {
			return nil, err
		}
		e := resp.CreateEdge
		if e == nil {
			return nil, nil
		}
		var sID, sLoc, tID, tLoc string
		if e.Source != nil {
			sID, sLoc = e.Source.Id, e.Source.Loc
		}
		if e.Target != nil {
			tID, tLoc = e.Target.Id, e.Target.Loc
		}
		return edgeSaved(e.Id, e.Name, e.Loc, e.IsRunnable, e.Priority, e.Data, e.SourceEdgeSetSeq, e.Type, sID, sLoc, tID, tLoc), nil
	}
	resp, err := gen.CreateEdgeMarked(ctx, client, sourceRef, targetRef, name, loc, description, isRunnable, priority, condition, data)
	if err == nil {
		e := resp.CreateEdge
		if e == nil {
			return nil, nil
		}
		var sID, sLoc, tID, tLoc string
		if e.Source != nil {
			sID, sLoc = e.Source.Id, e.Source.Loc
		}
		if e.Target != nil {
			tID, tLoc = e.Target.Id, e.Target.Loc
		}
		return edgeSaved(e.Id, e.Name, e.Loc, e.IsRunnable, e.Priority, e.Data, e.SourceEdgeSetSeq, e.Type, sID, sLoc, tID, tLoc), nil
	}
	if !markedFieldsRefused(err) {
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
	var sID, sLoc, tID, tLoc string
	if e.Source != nil {
		sID, sLoc = e.Source.Id, e.Source.Loc
	}
	if e.Target != nil {
		tID, tLoc = e.Target.Id, e.Target.Loc
	}
	return edgeSaved(e.Id, e.Name, e.Loc, e.IsRunnable, e.Priority, e.Data, nil, "", sID, sLoc, tID, tLoc), nil
}

// UpdateEdgeWithMarker is gen.UpdateEdge plus Edge.sourceEdgeSetSeq and
// Edge.type, with the same typed / marked / plain choice as CreateEdgeWithMarker.
// An unset edgeType leaves the stored type as it is (the argument is omitted).
func UpdateEdgeWithMarker(ctx context.Context, client graphql.Client, edgeID string, name, loc, description *string, isRunnable *bool, priority *int, condition, data *json.RawMessage, edgeType *string) (*EdgeSaved, error) {
	if edgeType != nil {
		resp, err := gen.UpdateEdgeTyped(ctx, client, edgeID, name, loc, description, isRunnable, priority, condition, data, *edgeType)
		if err != nil {
			return nil, err
		}
		e := resp.UpdateEdge
		if e == nil {
			return nil, nil
		}
		var sID, sLoc, tID, tLoc string
		if e.Source != nil {
			sID, sLoc = e.Source.Id, e.Source.Loc
		}
		if e.Target != nil {
			tID, tLoc = e.Target.Id, e.Target.Loc
		}
		return edgeSaved(e.Id, e.Name, e.Loc, e.IsRunnable, e.Priority, e.Data, e.SourceEdgeSetSeq, e.Type, sID, sLoc, tID, tLoc), nil
	}
	resp, err := gen.UpdateEdgeMarked(ctx, client, edgeID, name, loc, description, isRunnable, priority, condition, data)
	if err == nil {
		e := resp.UpdateEdge
		if e == nil {
			return nil, nil
		}
		var sID, sLoc, tID, tLoc string
		if e.Source != nil {
			sID, sLoc = e.Source.Id, e.Source.Loc
		}
		if e.Target != nil {
			tID, tLoc = e.Target.Id, e.Target.Loc
		}
		return edgeSaved(e.Id, e.Name, e.Loc, e.IsRunnable, e.Priority, e.Data, e.SourceEdgeSetSeq, e.Type, sID, sLoc, tID, tLoc), nil
	}
	if !markedFieldsRefused(err) {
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
	var sID, sLoc, tID, tLoc string
	if e.Source != nil {
		sID, sLoc = e.Source.Id, e.Source.Loc
	}
	if e.Target != nil {
		tID, tLoc = e.Target.Id, e.Target.Loc
	}
	return edgeSaved(e.Id, e.Name, e.Loc, e.IsRunnable, e.Priority, e.Data, nil, "", sID, sLoc, tID, tLoc), nil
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
