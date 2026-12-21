package api

// CarriedFinishServerFloor is the UTC day hadron-server merged the carried finish (ruling 0241, hadron-server#6637,
// 2026-12-15): `finishAgentTask` taking `AgentTaskResultInput.carriedWords` and the result answering `carriedWords` and
// `carriedBy`. A server released before it has neither (cli#3761).
const CarriedFinishServerFloor = "2026-12-15"

// IsCarriedFinishUnsupported reports whether err is an older server refusing a finish because it does not know
// `carriedWords`: a coercion refusal of the input before any resolver ran, so nothing was finished. hadron-server
// conceals the field name on every variable-coercion failure (cli#3352), so that answer counts too; the caller has
// already checked everything else it sends (the outcome's charset, a non-blank quotation), so the one skew-prone
// input left is the carried words.
func IsCarriedFinishUnsupported(err error) bool {
	return IsUnknownInputFieldOnly(err, "AgentTaskResultInput", "carriedWords") || IsConcealedVariableInput(err)
}

// IsCarriedReadUnsupported reports whether err is an older server refusing the narrow carried read by validation: it
// has no `carriedWords` or `carriedBy` on a task result, so no task of its can have been finished by a carrier.
func IsCarriedReadUnsupported(err error) bool {
	return IsFrameworkValidationOnlyFor(err, "carriedWords", "carriedBy")
}
