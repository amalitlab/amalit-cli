package api

import "regexp"

// rosterPeopleFieldRE names the three TeamRoster fields cli#4357 reads that hadron-server#7905 introduced.
var rosterPeopleFieldRE = regexp.MustCompile(`^Cannot query field "(people|peopleTotal|peopleTruncated)" on type "TeamRoster"\.`)

// RosterPeopleUnsupported reports whether err is exactly a server before hadron-server#7905 refusing the
// TeamRosterPeople document: every error in the envelope is a pathless GRAPHQL_VALIDATION_FAILED "Cannot query field"
// for TeamRoster.people, peopleTotal or peopleTruncated, and there is at least one. Anything else (a refusal, a
// resolver error, a transport failure, an error mixed in, an envelope that came in a 5xx) is not skew and stays an error.
func RosterPeopleUnsupported(err error) bool {
	if err == nil || FromNon200Envelope(err) {
		return false
	}
	list := graphQLErrors(err)
	if len(list) == 0 {
		return false
	}
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" || !rosterPeopleFieldRE.MatchString(e.Message) {
			return false
		}
	}
	return true
}
