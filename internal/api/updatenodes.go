package api

import "strings"

// IsUpdateNodesUnsupported reports a server without updateNodes
// (hadron-server#332): every error is the framework's own validation of the
// mutation field or its input type, so nothing ran.
func IsUpdateNodesUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 {
		return false
	}
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
		if !strings.HasPrefix(e.Message, `Cannot query field "updateNodes" on type "Mutation".`) &&
			!strings.HasPrefix(e.Message, `Unknown type "UpdateNodesInput".`) {
			return false
		}
	}
	return true
}
