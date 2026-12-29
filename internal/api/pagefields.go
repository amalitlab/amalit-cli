package api

import (
	"context"
	"reflect"
	"sync"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// PageSize is the rows asked of a page field per call: the server's own cap
// (cor:api:120:04 serves any larger limit as this), so a read costs the fewest
// round trips the contract allows.
const PageSize = 200

// MaxPages bounds one list read. PageSize x MaxPages is 20,000 rows; a list
// that is longer ends the read with a loud error rather than an endless loop
// or a silently short list (cli#4633).
const MaxPages = 100

var pageFieldSupport sync.Map // graphql.Client -> bool

// PageFieldsSupported reports whether the server has the page fields of
// amalit-server#9359 (Node.outgoingEdgesPage, Node.incomingEdgesPage,
// CommentThread.repliesPage). Introspection is off on the server, so it asks
// with one probe document holding only those fields. A server validates a
// document before running any of it, so a GRAPHQL_VALIDATION_FAILED answer
// with no execution path can only be about a field of the probe: the page
// fields are unknown. The decision reads the error code and path, never the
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
		for _, e := range list {
			if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
				return false, err
			}
		}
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
