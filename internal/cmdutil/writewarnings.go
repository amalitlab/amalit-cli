package cmdutil

import (
	"context"
	"fmt"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// Advice the server files on a write that succeeded (cli#4533, widening of cli#3927): the
// warning's code and text as sent, and the existing link a warning is about when the server
// names one (edge.create.reverse-exists, hadron-server#378). Every writer that shows it shares
// these rules (cli#4606):
//
//   - One failed-command rule. A warning is advice on a write that COMMITTED, so it is shown
//     whenever its write committed, even when the command then fails (a later write refused, a
//     batch with a failed entry, a receipt that cannot be written): on stderr always, and in
//     --json wherever a receipt is printed. A write that did not commit files no warning.
//   - One filter. stderr gets one line per distinct warning of the command's own mutation
//     fields, any code. --json's `warnings` holds the reverse-link warnings of those same fields
//     (ReverseLinkWarnings), and `edge add`'s always-present array holds every code of its one.
//     A real `node update`'s `warnings` also lists the CLI's own advisories first (cli#4694, which supersedes
//     this rule for them only): they are not the server's, so this filter does not touch them.
//   - Every line that carries an edgeUrn ends with (existing link: <urn>), whatever the code:
//     the server's edgeUrn field IS the link the warning is about.
//
// WarningDTO is one warning as --json shows it. EdgeURN has no omitempty: null says the
// server named no link, and a blank edgeUrn counts as none.
type WarningDTO struct {
	Code    string  `json:"code"`
	Text    string  `json:"text"`
	EdgeURN *string `json:"edgeUrn"`
}

// WarningDTOs projects warnings for stderr and --json, in the server's order, each distinct
// warning once: two with the same code, text and link are one (a response that lists a warning
// twice, or two writes of one command that draw the same advice, show it once, in both modes).
// A blank edgeUrn is no link. The slice is never nil, so a field WITHOUT omitempty (`edge add`'s
// `warnings`) renders no warning as []; a field with omitempty leaves the key out, which is
// what the other writers do, and those take ReverseLinkWarnings, which is nil when empty.
func WarningDTOs(ws []api.ResponseWarning) []WarningDTO {
	out := []WarningDTO{}
	seen := map[string]bool{}
	for _, w := range ws {
		d := WarningDTO{Code: w.Code, Text: w.Text}
		link := ""
		if w.EdgeURN != nil && strings.TrimSpace(*w.EdgeURN) != "" {
			d.EdgeURN = w.EdgeURN
			link = *w.EdgeURN
		}
		// The NUL joins fields no server text can run together: the three cannot collide.
		key := w.Code + "\x00" + w.Text + "\x00" + link
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}

// ReverseLinkCode is the warning a write returns when an edge with the same name already
// points the other way (hadron-server#378, #6948).
const ReverseLinkCode = "edge.create.reverse-exists"

// ReverseLinkWarnings is what a writer's --json `warnings` key holds (cli#4533, #4606): the
// reverse-link warnings among ws, each once, and nil when there are none, so a field tagged
// omitempty leaves the output byte-identical to a server that sent no such warning. ws is the
// warnings of the command's OWN write, never a wider set: the sink the caller reads is filtered
// by response key (api.WithWarningSinkForFields), here by code. The same writers print EVERY
// code of those warnings on stderr (WarningDTOs), as the node-write hook always has
// (cli#1142); `edge add` shows every code in both.
func ReverseLinkWarnings(ws []api.ResponseWarning) []WarningDTO {
	var picked []api.ResponseWarning
	for _, w := range ws {
		if w.Code == ReverseLinkCode {
			picked = append(picked, w)
		}
	}
	if len(picked) == 0 {
		return nil
	}
	return WarningDTOs(picked)
}

// CollectedReverseLinkWarnings is ReverseLinkWarnings of the warnings the sink installed in ctx
// holds now (the node-write hook's, filtered to the node writers' mutation fields); nil when
// there is no sink or no such warning.
func CollectedReverseLinkWarnings(ctx context.Context) []WarningDTO {
	sink := api.WarningSinkFrom(ctx)
	if sink == nil {
		return nil
	}
	return ReverseLinkWarnings(sink.All())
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
// must not turn a committed write into an error or a retry. It is called whether or not the
// command went on to fail (see the first rule above).
func WriteWarnings(f *Factory, ws []WarningDTO) {
	for _, w := range ws {
		_, _ = fmt.Fprintln(f.IOStreams.ErrOut, WarningLine(w))
	}
}
