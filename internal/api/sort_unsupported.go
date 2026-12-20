package api

import "regexp"

var (
	sortArgRE  = regexp.MustCompile(`^Unknown argument "sort" on field "Query\.(agentTasksPage|assets|memoryAssets)"`)
	sortTypeRE = regexp.MustCompile(`^Unknown type "(AgentTask|Asset)Sort(Input|Field)"`)
)

// IsSortUnsupported reports whether err is a server from before hadron-server#6967 rejecting a list document for
// naming `sort` (cli#4126): every error in the envelope is a pathless GRAPHQL_VALIDATION_FAILED and at least one is
// the unknown `sort` argument or its input type. Nothing was read. A refusal of the sort itself (a field twice,
// BAD_USER_INPUT, a cursor with a sort) is a resolver error and is never this: it must surface as the server
// worded it. An envelope that arrived in a 5xx is not it either (FromNon200Envelope).
func IsSortUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 || FromNon200Envelope(err) {
		return false
	}
	sorted := false
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
		sorted = sorted || sortArgRE.MatchString(e.Message) || sortTypeRE.MatchString(e.Message)
	}
	return sorted
}
