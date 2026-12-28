package edge

// Edge-create advice (cli#3927, hadron-server#378; cor:dmo:060:03): createEdge may
// SUCCEED with the warning edge.create.reverse-exists when an edge with the same
// name already points the other way. The warning's own `edgeUrn` field names that
// existing link. Both modes print it on stderr after the unchanged receipt, as
// nodewarnings.go does (cli#4222); --json also has an always-present `warnings`
// array beside the edge (`[]` when the server sent none, an older one included).
// Unknown codes are shown too, in both. The array carries the server's code and text
// as sent; the stderr line passes them through output.SafeCell. The exit code is
// unchanged, and a refused create shows no warning, because nothing was committed.
// The warning types and lines are cmdutil's (writewarnings.go), shared with every
// other writer (cli#4606); this file keeps only what is edge-specific.

import (
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// edgeAddDTO is the --json shape of `edge add`: the edge as before, plus its
// warnings ([] when none).
type edgeAddDTO struct {
	edgeDTO
	Warnings []cmdutil.WarningDTO `json:"warnings"`
}

// ownWarnings is every warning the sink filed under one mutation's response key
// (we send no aliases, so the key is the mutation field's name): what stderr
// prints for the command, and what `edge add`'s --json array holds.
func ownWarnings(sink *api.WarningSink, key string) []cmdutil.WarningDTO {
	return cmdutil.WarningDTOs(sink.For(key))
}
