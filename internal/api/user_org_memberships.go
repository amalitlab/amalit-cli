package api

import "regexp"

// UserOrganizationMembershipsServerFloor is the server floor of User.organizationMemberships
// (hadron-cli#3921, hadron-server#840 / #6757): the UTC day that server PR merged to main, the house
// convention for a floor (merged is not necessarily served; the first version bump, 0.93.0, came the
// same day). One date for the help, the refusal and their tests, so they cannot name different days.
const UserOrganizationMembershipsServerFloor = "2026-12-16"

var userOrganizationMembershipsRejectedRE = regexp.MustCompile(`^Cannot query field "organizationMemberships(Withheld)?" on type "User"`)

// IsUserOrganizationMembershipsUnsupported reports whether err is a server that predates
// User.organizationMemberships refusing the read by validation, before running anything: EVERY error is a
// validation failure naming that field as unknown on User. A validation error is the whole document's, so
// the sub-selections of the unknown field are never reported separately. One other error, or a business
// refusal, makes it false, so a real refusal (FORBIDDEN, a transport failure) is never read as an old server.
// It recognises a server that has the document's other fields (`me`, `authContext`, `user`) and lacks only
// the list (a document that also asks for organizationMembershipsWithheld is refused for BOTH names by a server
// that has neither, and either name counts here); a much older server rejects those too, every error then names another field, this returns
// false, and the user sees that server's own validation text.
func IsUserOrganizationMembershipsUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 {
		return false
	}
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" || !userOrganizationMembershipsRejectedRE.MatchString(e.Message) {
			return false
		}
	}
	return true
}

var userOrganizationMembershipsWithheldRejectedRE = regexp.MustCompile(`^Cannot query field "organizationMembershipsWithheld" on type "User"`)

// IsUserOrganizationMembershipsWithheldUnsupported reports whether err is a server that predates
// User.organizationMembershipsWithheld (hadron-server#7504) refusing the read by validation, before running
// anything: EVERY error is a validation failure naming that field as unknown on User. One other error, a
// validation refusal of any other field, or a business refusal makes it false, so a real refusal or a different
// validation failure is never read as an old server (hadron-cli#4182).
func IsUserOrganizationMembershipsWithheldUnsupported(err error) bool {
	list := graphQLErrors(err)
	if len(list) == 0 {
		return false
	}
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" || !userOrganizationMembershipsWithheldRejectedRE.MatchString(e.Message) {
			return false
		}
	}
	return true
}
