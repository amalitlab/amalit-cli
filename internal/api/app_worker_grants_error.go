package api

import "strings"

// cli#4119: `team grant app-worker-list` reads Query.appWorkerGrants, which
// hadron-server#6159 retires with the App grant record. A server that no longer
// has it answers with the validator refusing the field, and the document's
// AppGrantName / AppGrantState variable types when the enum went with it.
const (
	appWorkerGrantsFieldRefusal = `Cannot query field "appWorkerGrants" on type "Query".`
)

var appWorkerGrantsTypeRefusals = []string{`Unknown type "AppGrantName".`, `Unknown type "AppGrantState".`}

func messageIs(msg, exact string) bool { return msg == exact || strings.HasPrefix(msg, exact+" ") }

// IsAppWorkerGrantsReadGone reports whether every error in err is the validator
// refusing the appWorkerGrants field, or one of the two types the document names,
// with no path and those exact messages, and at least one is the field refusal.
// Nothing broader is read as "the server lacks the read": a server that has the
// field but not an argument or enum (`Unknown argument "state" on field
// "Query.appWorkerGrants"`, `Value "x" does not exist in "AppGrantName" enum`) is a
// different mismatch and keeps its own mapping, as does a 5xx (cli#3603) or any
// mixed envelope.
func IsAppWorkerGrantsReadGone(err error) bool {
	if FromNon200Envelope(err) {
		return false
	}
	list := graphQLErrors(err)
	if len(list) == 0 {
		return false
	}
	sawField := false
	for _, e := range list {
		if e == nil || len(e.Path) != 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
		matched := false
		if messageIs(e.Message, appWorkerGrantsFieldRefusal) {
			sawField, matched = true, true
		}
		for _, t := range appWorkerGrantsTypeRefusals {
			if messageIs(e.Message, t) {
				matched = true
			}
		}
		if !matched {
			return false
		}
	}
	return sawField
}
