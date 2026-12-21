package api

import (
	"regexp"
	"slices"
)

// The two validation refusals a server from before hadron-server#6226 gives
// the RunChatTurnOptions document (cli#3737): runChatTurn has no aiConfigChoice
// argument, and its userMessage is the non-null String! the document's nullable
// variable cannot be used for.
var (
	chatTurnUnknownChoiceRE = regexp.MustCompile(`^Unknown argument "aiConfigChoice" on field "Mutation\.runChatTurn"`)
	chatTurnNullableMsgRE   = regexp.MustCompile(`^Variable "\$userMessage" of type "String" used in position expecting type "String!"`)
	// A server from before hadron-server#3951, given the RunChatTurnRetrieval document.
	chatTurnUnknownQueryRE = regexp.MustCompile(`^Unknown argument "retrievalQuery" on field "Mutation\.runChatTurn"`)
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
	return onlyValidationRefusals(err, chatTurnUnknownChoiceRE, chatTurnNullableMsgRE)
}

// IsChatTurnRetrievalUnsupported is the same test for the RunChatTurnRetrieval
// document (amalit-cli#4189): at least one refusal names retrievalQuery, and a
// server older still may add the other two.
func IsChatTurnRetrievalUnsupported(err error) bool {
	if !onlyValidationRefusals(err, chatTurnUnknownQueryRE, chatTurnUnknownChoiceRE, chatTurnNullableMsgRE) {
		return false
	}
	for _, e := range graphQLErrors(err) {
		if chatTurnUnknownQueryRE.MatchString(e.Message) {
			return true
		}
	}
	return false
}

func onlyValidationRefusals(err error, allowed ...*regexp.Regexp) bool {
	list := graphQLErrors(err)
	if len(list) == 0 || FromNon200Envelope(err) {
		return false
	}
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
		if !slices.ContainsFunc(allowed, func(re *regexp.Regexp) bool { return re.MatchString(e.Message) }) {
			return false
		}
	}
	return true
}
