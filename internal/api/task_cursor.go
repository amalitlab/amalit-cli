package api

import "regexp"

// agentTasksAfterRE and nextCursorRE read the two rejections an older server
// gives a document that names the cursor (hadron-server#2753): the argument on
// agentTasksPage and the field on its page. Both are validation errors, which a
// server raises before it runs anything.
var (
	agentTasksAfterRE = regexp.MustCompile(`^Unknown argument "after" on field "Query\.agentTasksPage"`)
	nextCursorRE      = regexp.MustCompile(`^Cannot query field "nextCursor" on type "AgentTaskPage"`)
)

// IsAgentTasksCursorUnsupported reports whether err is an older server rejecting
// a task-list document for naming `after` or `nextCursor` (cli#3986): every error
// in the envelope is a GRAPHQL_VALIDATION_FAILED with no path, and at least one
// is one of those two. The older server may refuse something else in the same
// document; validation is before execution, so the offset twin then answers for
// itself. A refused cursor is a different error (BAD_USER_INPUT from the
// resolver) and is never this: it must surface. An envelope that arrived in a
// 5xx is not it either (FromNon200Envelope).
func IsAgentTasksCursorUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 || FromNon200Envelope(err) {
		return false
	}
	cursor := false
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
		cursor = cursor || agentTasksAfterRE.MatchString(e.Message) || nextCursorRE.MatchString(e.Message)
	}
	return cursor
}
