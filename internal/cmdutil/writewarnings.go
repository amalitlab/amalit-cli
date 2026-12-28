package cmdutil

import (
	"context"
	"fmt"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// Advice the server files on a write that succeeded (cli#4533, widening of cli#3927):
// the warning's code and text as sent, and the existing link a warning is about when
// the server names one (edge.create.reverse-exists, hadron-server#378). Every writer
// that shows it shares this shape: a `warnings` array under --json, one stderr line per
// warning in both modes.

// WarningDTO is one warning as --json shows it. EdgeURN has no omitempty: null says the
// server named no link, and a blank edgeUrn counts as none.
type WarningDTO struct {
	Code    string  `json:"code"`
	Text    string  `json:"text"`
	EdgeURN *string `json:"edgeUrn"`
}

// WarningDTOs projects warnings for --json; never nil, so no warning renders as [].
func WarningDTOs(ws []api.ResponseWarning) []WarningDTO {
	out := []WarningDTO{}
	for _, w := range ws {
		d := WarningDTO{Code: w.Code, Text: w.Text}
		if w.EdgeURN != nil && strings.TrimSpace(*w.EdgeURN) != "" {
			d.EdgeURN = w.EdgeURN
		}
		out = append(out, d)
	}
	return out
}

// ReverseLinkCode is the warning a write returns when an edge with the same name already
// points the other way (hadron-server#378, #6948).
const ReverseLinkCode = "edge.create.reverse-exists"

// CollectedReverseLinkWarnings is the reverse-link warnings the sink installed in ctx holds
// now, as DTOs: nil when there are none or the context has no sink, so a --json field
// tagged omitempty leaves a write's output byte-identical when the server sent no such
// warning. Other advice stays on stderr alone, as the node-write hook has always kept it
// (cli#1142); the hook prints every warning, this one only picks what --json adds.
func CollectedReverseLinkWarnings(ctx context.Context) []WarningDTO {
	sink := api.WarningSinkFrom(ctx)
	if sink == nil {
		return nil
	}
	var picked []api.ResponseWarning
	for _, w := range sink.All() {
		if w.Code == ReverseLinkCode {
			picked = append(picked, w)
		}
	}
	if len(picked) == 0 {
		return nil
	}
	return WarningDTOs(picked)
}

// WarningLine is the stderr line for one warning. The server's text passes through
// output.SafeCell.
func WarningLine(w WarningDTO) string {
	line := fmt.Sprintf("warning: [%s] %s", output.SafeCell(w.Code), output.SafeCell(w.Text))
	if w.EdgeURN != nil {
		line += fmt.Sprintf(" (existing link: %s)", output.SafeCell(*w.EdgeURN))
	}
	return line
}

// WriteWarnings prints one stderr line per warning and never fails the command: advice
// must not turn a committed write into an error or a retry.
func WriteWarnings(f *Factory, ws []WarningDTO) {
	for _, w := range ws {
		_, _ = fmt.Fprintln(f.IOStreams.ErrOut, WarningLine(w))
	}
}
