package api

import "regexp"

// The two validation refusals a server from before hadron-server#6226 gives
// the RunChatTurnOptions document (cli#3737): runChatTurn has no aiConfigChoice
// argument, and its userMessage is the non-null String! the document's nullable
// variable cannot be used for.
var (
	chatTurnUnknownChoiceRE = regexp.MustCompile(`^Unknown argument "aiConfigChoice" on field "Mutation\.runChatTurn"`)
	chatTurnNullableMsgRE   = regexp.MustCompile(`^Variable "\$userMessage" of type "String" used in position expecting type "String!"`)
)

// IsChatTurnOptionsUnsupported reports whether err is the framework's own
// validation refusal of the welcome / per-turn choice document by a server that
// lacks those capabilities: EVERY error is GRAPHQL_VALIDATION_FAILED, carries no
// path (a resolver ran, so the turn may have been recorded), and is one of the two
// refusals above. Validation runs before anything executes, so nothing was
// stored and no model was called. Any other error, a mix, and an envelope that
// arrived in a 5xx (a gateway can answer 502 after the server committed the
// write, cli#1495) are not this, and keep their own handling.
func IsChatTurnOptionsUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 || FromNon200Envelope(err) {
		return false
	}
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
		if !chatTurnUnknownChoiceRE.MatchString(e.Message) && !chatTurnNullableMsgRE.MatchString(e.Message) {
			return false
		}
	}
	return true
}
