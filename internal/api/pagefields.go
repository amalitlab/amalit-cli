package api

import (
	"context"
	"reflect"
	"sync"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// PageSize and MaxPages are the page constants of listpaged.go (cli#4632): the server's cap of 200 rows a page
// (cor:api:120:04) and the page bound of one list read; a longer list ends the read with a loud error (cli#4633).

var pageFieldSupport sync.Map // graphql.Client -> bool

// PageFieldsSupported reports whether the server has the page fields of
// amalit-server#9359 (Node.outgoingEdgesPage, Node.incomingEdgesPage,
// CommentThread.repliesPage). Introspection is off on the server, so it asks
// with one probe document holding only those fields. A server validates a
// document before running any of it, so a GRAPHQL_VALIDATION_FAILED answer
// with no execution path can only be about a field of the probe: the page
// fields are unknown. An error at an execution path means the document ran, so the
// fields exist. The decision reads the error code and path, never the
// message. Any other failure is returned, not read as "unsupported". The
// answer is kept per client, so a command probes at most once.
func PageFieldsSupported(ctx context.Context, client graphql.Client) (bool, error) {
	cacheable := reflect.TypeOf(client).Comparable()
	if cacheable {
		if v, ok := pageFieldSupport.Load(client); ok {
			return v.(bool), nil
		}
	}
	_, err := gen.PageFieldsProbe(ctx, client)
	supported := err == nil
	if err != nil {
		list := graphQLErrors(err)
		if len(list) == 0 {
			return false, err
		}
		unsupported := false
		for _, e := range list {
			if e == nil {
				return false, err
			}
			code := extensionCode(e)
			switch {
			case len(e.Path) == 0 && code == "GRAPHQL_VALIDATION_FAILED":
				unsupported = true
			case len(e.Path) > 0 && code != "GRAPHQL_VALIDATION_FAILED":
				// An error AT a field path is an execution error: the document passed validation and ran, so the
				// page fields exist (the probe's commentThreads answers COMMENT_TARGET_NOT_FOUND for its
				// placeholder ref on a server that has them; cli#4633 QA F1).
			default:
				return false, err
			}
		}
		supported = !unsupported
	}
	if cacheable {
		pageFieldSupport.Store(client, supported)
	}
	return supported, nil
}

// ReadAllPages reads a paged list to its end. fetch returns the rows from
// offset and whether more follow. An empty page that claims more would loop
// forever, so it is an error; so is a list past MaxPages. what names the list
// in the message ("edges of <node>", "replies of <thread>").
func ReadAllPages[T any](ctx context.Context, what string, fetch func(offset int) ([]T, bool, error)) ([]T, error) {
	all := []T{}
	for page := 0; page < MaxPages; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, more, err := fetch(len(all))
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if !more {
			return all, nil
		}
		if len(rows) == 0 {
			return nil, exitcode.Newf(exitcode.Unavailable, "the server reported more %s but returned an empty page at row %d; no complete list was read", what, len(all))
		}
	}
	return nil, exitcode.Newf(exitcode.Usage, "%s: more than %d pages of %d rows (%d rows read); no complete list was read. Narrow the read or page it yourself", what, MaxPages, PageSize, len(all))
}

// EdgePage is one page of one direction of a node's edges: its rows and whether more follow.
type EdgePage[T any] struct {
	Items   []T
	HasMore bool
}

// readEdgePages reads a node's edges to the end in both directions, starting at the given offsets (rows before them
// are already in hand). fetch asks one round: a direction already read to its end is asked with limit 0. found is false
// when the node is not readable (the commands read the node itself first and report it missing there). Pages of
// PageSize, at most MaxPages rounds; an empty page that claims more, or a list past the bound, is a loud error.
func readEdgePages[O, I any](ctx context.Context, ref string, outFrom, inFrom int, needOut, needIn bool,
	fetch func(outLimit, outOffset, inLimit, inOffset int) (out *EdgePage[O], in *EdgePage[I], found bool, err error),
) (outRows []O, inRows []I, found bool, err error) {
	outRows, inRows = []O{}, []I{}
	doneOut, doneIn := !needOut, !needIn
	for round := 0; !doneOut || !doneIn; round++ {
		if round >= MaxPages {
			return nil, nil, false, exitcode.Newf(exitcode.Usage, "edges of %s: more than %d pages of %d rows; no complete list was read. Narrow the read or page it yourself", ref, MaxPages, PageSize)
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, false, err
		}
		ol, il := 0, 0
		if !doneOut {
			ol = PageSize
		}
		if !doneIn {
			il = PageSize
		}
		out, in, ok, err := fetch(ol, outFrom+len(outRows), il, inFrom+len(inRows))
		if err != nil {
			return nil, nil, false, err
		}
		if !ok {
			if len(outRows) > 0 || len(inRows) > 0 {
				// The node was readable on an earlier page: it was deleted or hidden while its edges were being read, and a
				// list cut short there must not pass for the whole one.
				return nil, nil, false, exitcode.Newf(exitcode.Conflict, "node %s disappeared while its edges were being read (%d outgoing, %d incoming rows read); no complete list was read, run the command again", ref, len(outRows), len(inRows))
			}
			return outRows, inRows, false, nil
		}
		if !doneOut {
			if out == nil {
				return nil, nil, false, errNoPage
			}
			outRows = append(outRows, out.Items...)
			if !out.HasMore {
				doneOut = true
			} else if len(out.Items) == 0 {
				return nil, nil, false, exitcode.Newf(exitcode.Unavailable, "the server reported more outgoing edges of %s but returned an empty page at row %d; no complete list was read", ref, outFrom+len(outRows))
			}
		}
		if !doneIn {
			if in == nil {
				return nil, nil, false, errNoPage
			}
			inRows = append(inRows, in.Items...)
			if !in.HasMore {
				doneIn = true
			} else if len(in.Items) == 0 {
				return nil, nil, false, exitcode.Newf(exitcode.Unavailable, "the server reported more incoming edges of %s but returned an empty page at row %d; no complete list was read", ref, inFrom+len(inRows))
			}
		}
	}
	return outRows, inRows, true, nil
}
