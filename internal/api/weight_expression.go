package api

import "regexp"

var weightExpressionRejectedRE = regexp.MustCompile(`^(?:Unknown argument "weightExpression" on field "Mutation\.(?:createAgent|updateAgent)"|Cannot query field "weightExpression" on type ")`)

// IsWeightExpressionUnsupported reports whether err is a server that predates the weight expression (hadron-cli#4407,
// hadron-server#8214) refusing the write by validation, before running anything: EVERY error is a validation failure
// naming weightExpression as an unknown argument of createAgent/updateAgent or an unknown field. One other error, or a
// business refusal, makes it false, so a real refusal is never read as an old server. A rejected document changes
// nothing.
func IsWeightExpressionUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 {
		return false
	}
	for _, e := range list {
		if e == nil || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" || !weightExpressionRejectedRE.MatchString(e.Message) {
			return false
		}
	}
	return true
}
