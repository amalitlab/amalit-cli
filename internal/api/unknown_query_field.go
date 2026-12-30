package api

import (
	"errors"
	"strings"

	"github.com/Khan/genqlient/graphql"
)

// IsUnknownQueryField permits a read-only compatibility path only for an exact
// parsed unknown root-field rejection. Prose mentioning a field, mixed errors,
// resolver paths, data-partials and 5xx envelopes never qualify. Callers must
// also reject a populated typed result beside a 200 errors envelope.
func IsUnknownQueryField(err error, field string) bool {
	return IsUnknownTypeField(err, "Query", field)
}

// IsUnknownTypeField is IsUnknownQueryField for a field of any type: the exact parsed validation rejection `Cannot
// query field "<field>" on type "<typeName>".` and nothing else. A server older than the field answers it for a root
// field (typeName "Query" or "Mutation") or a nested one (cli#4634: WorkerDesiredState.modelReportVersion). It is read
// from the error's parsed shape, never from prose elsewhere in a message.
//
// inputTypes are the operation's own input types (cli#4664). An operation that declares a variable of an input type the
// older server lacks is answered with TWO validation errors, `Unknown type "<Input>".` beside the field error (graphql
// 16.13.1 validate against a schema without the field), so each such error is accepted, but only for a name the caller
// passed and only beside the field error itself. Every other rule holds for every error: nothing else qualifies, the
// path is empty, the extension code is empty or GRAPHQL_VALIDATION_FAILED.
func IsUnknownTypeField(err error, typeName, field string, inputTypes ...string) bool {
	list := graphQLErrors(err)
	if len(list) == 0 {
		return false
	}
	// gqlerror.List.As itself traverses entries, so reject nulls before
	// asking errors.As for a different envelope type.
	for _, e := range list {
		if e == nil {
			return false
		}
	}
	var h *graphql.HTTPError
	if errors.As(err, &h) && (h.StatusCode != 400 || h.Response.Data != nil) {
		return false
	}
	prefix := `Cannot query field "` + field + `" on type "` + typeName + `".`
	sawField := false
	for _, e := range list {
		if len(e.Path) != 0 {
			return false
		}
		switch {
		case strings.HasPrefix(e.Message, prefix):
			sawField = true
		case isUnknownInputType(e.Message, inputTypes):
		default:
			return false
		}
		code := extensionCode(e)
		if code != "" && code != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
	}
	return sawField
}

// isUnknownInputType reports whether msg is `Unknown type "<T>".` for one of the named input types.
func isUnknownInputType(msg string, names []string) bool {
	for _, n := range names {
		if strings.HasPrefix(msg, `Unknown type "`+n+`".`) {
			return true
		}
	}
	return false
}
