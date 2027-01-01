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
func IsUnknownTypeField(err error, typeName, field string) bool {
	return IsUnknownTypeFieldWithInputs(err, typeName, field)
}

// IsUnknownTypeFieldWithInputs is IsUnknownTypeField for an operation that declares variables of types an older server
// does not know either (amalit-cli#4664). graphql-js then answers one `Unknown type "<T>".` for each of them next to the
// field error, so the real shape of an older server is several errors. The caller names the operation's own variable
// types (inputTypes); every error must be either the field rejection or an unknown-type rejection of one of those, and
// the field rejection must be among them: an unknown type alone is not the door, and a type the caller did not name is
// not accepted (so an operation that gains another variable type must name it, or its older-server answer reads as a
// real error: it fails safe). The same envelope rules apply: no resolver path, a validation code or none, no data, nothing but 400.
func IsUnknownTypeFieldWithInputs(err error, typeName, field string, inputTypes ...string) bool {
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
		code := extensionCode(e)
		if code != "" && code != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
		switch {
		case strings.HasPrefix(e.Message, prefix):
			sawField = true
		case isUnknownInputType(e.Message, inputTypes):
		default:
			return false
		}
	}
	return sawField
}

func isUnknownInputType(message string, inputTypes []string) bool {
	for _, t := range inputTypes {
		if strings.HasPrefix(message, `Unknown type "`+t+`".`) {
			return true
		}
	}
	return false
}
