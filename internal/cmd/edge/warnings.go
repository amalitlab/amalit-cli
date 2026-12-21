package edge

// Edge-create advice (cli#3927, hadron-server#378; cor:dmo:060:03): createEdge may
// SUCCEED with the warning edge.create.reverse-exists when an edge with the same
// name already points the other way. The warning's own `edgeUrn` field names that
// existing link. Both modes print it on stderr after the unchanged receipt, as
// nodewarnings.go does (cli#4222); --json also has an always-present `warnings`
// array beside the edge (`[]` when the server sent none, an older one included).
// Unknown codes are shown too. The array carries the server's code and text as
// sent; the stderr line passes them through output.SafeCell. The exit code is
// unchanged, and a refused create shows no warning, because nothing is shown
// after a refusal.

import (
	"fmt"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// edgeWarningDTO is one warning as --json shows it. EdgeURN has no omitempty:
// null says the server named no link, and an empty or whitespace-only edgeUrn
// counts as none (cli#4246, cli#4309).
type edgeWarningDTO struct {
	Code    string  `json:"code"`
	Text    string  `json:"text"`
	EdgeURN *string `json:"edgeUrn"`
}

// edgeAddDTO is the --json shape of `edge add`: the edge as before, plus its
// warnings ([] when none).
type edgeAddDTO struct {
	edgeDTO
	Warnings []edgeWarningDTO `json:"warnings"`
}

// edgeWarningsFor projects the warnings the sink filed under one mutation's
// response key; we send no aliases, so the key is the mutation field's name.
func edgeWarningsFor(sink *api.WarningSink, key string) []edgeWarningDTO {
	out := []edgeWarningDTO{}
	for _, w := range sink.For(key) {
		out = append(out, edgeWarningDTO{Code: w.Code, Text: w.Text, EdgeURN: linkURN(w.EdgeURN)})
	}
	return out
}

// linkURN is the one place a blank edgeUrn becomes "no link": nil when the URN is
// missing, empty or only whitespace, otherwise the URN as sent. The DTO and the
// stderr line both read the result, so --json and the line cannot disagree.
func linkURN(urn *string) *string {
	if urn == nil || strings.TrimSpace(*urn) == "" {
		return nil
	}
	return urn
}

// writeEdgeWarnings prints one stderr line per warning: the code and the server's
// text, then the existing link's URN when the server gave one. It never fails the
// command: advice must not turn a committed write into an error or a retry.
func writeEdgeWarnings(f *cmdutil.Factory, warnings []edgeWarningDTO) {
	for _, w := range warnings {
		line := fmt.Sprintf("warning: [%s] %s", output.SafeCell(w.Code), output.SafeCell(w.Text))
		if w.EdgeURN != nil {
			line += fmt.Sprintf(" (existing link: %s)", output.SafeCell(*w.EdgeURN))
		}
		_, _ = fmt.Fprintln(f.IOStreams.ErrOut, line)
	}
}
