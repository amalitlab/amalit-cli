package api

import "strings"

// IsReadMarkUnsupported reports whether err is a server older than
// amalit-server#8458 refusing a chat read because it selects readMark
// (cor:dmo:090:06, cli#4490): a validation envelope with no path in which at
// least one error rejects the field `readMark` and every other one is the same
// older server's refusal of the acknowledgement-suppression argument an
// attributed read also carries. The caller retries the same read on the
// document without readMark; anything else, a refusal that names another field
// included, is the read's own failure.
func IsReadMarkUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 || FromNon200Envelope(err) {
		return false
	}
	sawMark := false
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
			return false
		}
		if m := rejectedFieldRE.FindStringSubmatch(e.Message); m != nil && m[1] == "readMark" {
			sawMark = true
			continue
		}
		if strings.HasPrefix(e.Message, `Unknown argument "advanceReadState" on field "Query.teamChatMessages".`) {
			continue
		}
		return false
	}
	return sawMark
}
