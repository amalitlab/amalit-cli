package api

import "regexp"

// WaitingTaskWeightServerFloor is the server floor of the waiting-task weight and the worker-load
// preview (hadron-cli#3894, hadron-server#6500): the UTC day that server PR merged to main, the
// house convention for a floor (merged is not necessarily served). One date for the flag, the
// `agent get` line, `team worker load` and their tests, so the help, the refusal and the agent
// contract cannot name different days.
const WaitingTaskWeightServerFloor = "2026-12-15"

var waitingTaskWeightRejectedRE = regexp.MustCompile(`^(?:Unknown argument "waitingTaskWeight" on field "Mutation\.(?:createAgent|updateAgent)"|Cannot query field "waitingTaskWeight" on type ")`)

// IsWaitingTaskWeightUnsupported reports whether err is a server that predates the waiting-task
// weight refusing the write by validation, before running anything: EVERY error is a validation
// failure naming the weight as an unknown argument of createAgent/updateAgent or an unknown field.
// One other error, or a business refusal, makes it false, so a real refusal is never read as an
// old server. A rejected document changes nothing. It recognises a server that has the document's
// other fields and lacks only the weight; a much older server also rejects those, every error then
// names another field, this returns false, and the user sees that server's own validation text.
func IsWaitingTaskWeightUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 {
		return false
	}
	for _, e := range list {
		if e == nil || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" || !waitingTaskWeightRejectedRE.MatchString(e.Message) {
			return false
		}
	}
	return true
}
