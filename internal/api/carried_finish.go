package api

// CarriedFinishServerFloor is the UTC day hadron-server merged the carried finish (ruling 0241, hadron-server#6637,
// 2026-12-15): `finishAgentTask` taking `AgentTaskResultInput.carriedWords` and the result answering `carriedWords` and
// `carriedBy`. It is the merge day, not a release date, and no server release tag names it yet (cli#4356): a server
// released after the merge has the feature, one released before it has neither (cli#3761). The text the user reads
// therefore says "released after the carried finish merged", with the day beside it, not "on or after" a date that
// the merge alone does not prove. Name a release here once a tagged server carries it.
const CarriedFinishServerFloor = "2026-12-15"

// CarriedFinishServerNeed is the requirement as the help and the refusals word it: a date, no issue number (the help
// citation rule, cli#2525).
const CarriedFinishServerNeed = "a server released after the carried finish merged (" + CarriedFinishServerFloor + ")"

// IsCarriedFinishUnsupported reports whether err is an older server refusing a finish because it names `carriedWords`
// as a field its `AgentTaskResultInput` does not define: a coercion refusal of the input before any resolver ran, so
// nothing was finished. Only that exact answer counts. The concealed coercion answer (cli#3352) does not: it names no
// input, so it is [IsCarriedFinishInputRefused], and the caller must not claim from it that the server is old (#4251).
func IsCarriedFinishUnsupported(err error) bool {
	return IsUnknownInputFieldOnly(err, "AgentTaskResultInput", "carriedWords")
}

// IsCarriedFinishInputRefused reports whether err is the server's concealed refusal of a variable's value
// ("Invalid GraphQL variable input.", cli#3352): it names no input, so the carried words are one possible cause among
// the inputs the finish sends, not a proven one. Nothing was finished.
func IsCarriedFinishInputRefused(err error) bool {
	return IsConcealedVariableInput(err)
}

// IsCarriedReadUnsupported reports whether err is an older server refusing the narrow carried read by validation: it
// has no `carriedWords` or `carriedBy` on a task result, so no task of its can have been finished by a carrier.
func IsCarriedReadUnsupported(err error) bool {
	return IsFrameworkValidationOnlyFor(err, "carriedWords", "carriedBy")
}
