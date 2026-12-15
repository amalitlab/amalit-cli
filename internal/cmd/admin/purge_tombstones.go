package admin

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// maxPurgeRefs is the server's cap on one purgeDeletedAgents call (1 to 50).
const maxPurgeRefs = 50

type purgeCountDTO struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type purgeTargetDTO struct {
	Ref             string          `json:"ref"`
	AgentID         *string         `json:"agentId"`
	AgentURN        *string         `json:"agentUrn"`
	SystemMemoryID  *string         `json:"systemMemoryId"`
	SystemMemoryURN *string         `json:"systemMemoryUrn"`
	Purgeable       bool            `json:"purgeable"`
	Blockers        []purgeCountDTO `json:"blockers"`
	Removes         []purgeCountDTO `json:"removes"`
}

// purgeReportDTO is the stable --json shape: the server's AgentPurgeReport,
// field for field (cli#3557). The CLI adds nothing to it.
type purgeReportDTO struct {
	Applied     bool             `json:"applied"`
	AuditID     *string          `json:"auditId"`
	LeftInPlace []string         `json:"leftInPlace"`
	Notes       []string         `json:"notes"`
	Targets     []purgeTargetDTO `json:"targets"`
}

func purgeCounts[T any](in []*T, kind func(*T) string, count func(*T) int) []purgeCountDTO {
	out := []purgeCountDTO{}
	for _, c := range in {
		if c != nil {
			out = append(out, purgeCountDTO{Kind: kind(c), Count: count(c)})
		}
	}
	return out
}

type (
	purgeBlockerNode = gen.PurgeDeletedAgentsPurgeDeletedAgentsAgentPurgeReportTargetsAgentPurgeTargetBlockersAgentPurgeCount
	purgeRemoveNode  = gen.PurgeDeletedAgentsPurgeDeletedAgentsAgentPurgeReportTargetsAgentPurgeTargetRemovesAgentPurgeCount
)

// toPurgeReportDTO validates the report against what was asked before it is
// shown: a report that contradicts the request must never read as success.
func toPurgeReportDTO(r *gen.PurgeDeletedAgentsPurgeDeletedAgentsAgentPurgeReport, apply bool, requested []string) (purgeReportDTO, error) {
	verify := ""
	if apply {
		verify = "; the apply's outcome is unknown, so verify before retrying"
	}
	audit := ""
	if apply && r.AuditId != nil && strings.TrimSpace(*r.AuditId) != "" {
		// An apply that wrote an audit row must never lose its id with the report.
		audit = fmt.Sprintf(" (reported audit id: %s)", output.SafeCell(*r.AuditId))
	}
	bad := func(why string) (purgeReportDTO, error) {
		return purgeReportDTO{}, exitcode.Newf(exitcode.Error, "the server's purge report is inconsistent (%s); not reporting it%s%s", why, audit, verify)
	}
	if r.Applied != apply {
		return bad(fmt.Sprintf("applied=%t for a request with apply=%t", r.Applied, apply))
	}
	if len(r.Targets) == 0 {
		return bad("no targets")
	}
	if apply && (r.AuditId == nil || strings.TrimSpace(*r.AuditId) == "") {
		return bad("an applied report without an audit id")
	}
	// The server reports each named Agent once, by the ref as the caller named
	// it, and drops a second name for the same Agent (an id and its URN): so a
	// report may carry fewer targets than refs, but never one that was not asked
	// for, and never the same ref twice.
	want := map[string]bool{}
	for _, a := range requested {
		want[a] = true
	}
	seen := map[string]bool{}
	for _, t := range r.Targets {
		if t != nil && (!want[t.Ref] || seen[t.Ref]) {
			return bad("a target that was not asked for, or one reported twice")
		}
		if t != nil {
			seen[t.Ref] = true
		}
	}
	for _, t := range r.Targets {
		if t == nil {
			return bad("a null target")
		}
		if t.Purgeable != (len(t.Blockers) == 0) {
			return bad("purgeable contradicts the blockers")
		}
		if apply && !t.Purgeable {
			return bad("an applied report with a refused target")
		}
		for _, c := range t.Blockers {
			if c == nil {
				return bad("a null blocker count")
			}
			if strings.TrimSpace(c.Kind) == "" || c.Count < 0 {
				return bad("a blocker with no kind or a negative count")
			}
		}
		for _, c := range t.Removes {
			if c == nil {
				return bad("a null removal count")
			}
			if strings.TrimSpace(c.Kind) == "" || c.Count < 0 {
				return bad("a removal with no kind or a negative count")
			}
		}
	}
	d := purgeReportDTO{
		Applied: r.Applied, AuditID: r.AuditId,
		LeftInPlace: append([]string{}, r.LeftInPlace...),
		Notes:       append([]string{}, r.Notes...),
		Targets:     []purgeTargetDTO{},
	}
	for _, t := range r.Targets {
		if t == nil {
			return d, exitcode.Newf(exitcode.Error, "the server returned an incomplete purge report; not reporting it")
		}
		d.Targets = append(d.Targets, purgeTargetDTO{
			Ref: t.Ref, AgentID: t.AgentId, AgentURN: t.AgentUrn,
			SystemMemoryID: t.SystemMemoryId, SystemMemoryURN: t.SystemMemoryUrn,
			Purgeable: t.Purgeable,
			Blockers:  purgeCounts(t.Blockers, func(c *purgeBlockerNode) string { return c.Kind }, func(c *purgeBlockerNode) int { return c.Count }),
			Removes:   purgeCounts(t.Removes, func(c *purgeRemoveNode) string { return c.Kind }, func(c *purgeRemoveNode) int { return c.Count }),
		})
	}
	return d, nil
}

func countsText(cs []purgeCountDTO) string {
	if len(cs) == 0 {
		return "—"
	}
	parts := make([]string, 0, len(cs))
	for _, c := range cs {
		parts = append(parts, fmt.Sprintf("%s×%d", output.SafeCell(c.Kind), c.Count))
	}
	return strings.Join(parts, ", ")
}

func blockersText(bs []api.PurgeBlocker) string {
	cs := make([]purgeCountDTO, 0, len(bs))
	for _, b := range bs {
		cs = append(cs, purgeCountDTO{Kind: b.Kind, Count: b.Count})
	}
	return countsText(cs)
}

// purgeRefusalError is the whole-apply refusal: exit 5, the code and every
// refused ref in the text, the server's extensions.refused unchanged in the
// --json envelope.
type purgeRefusalError struct {
	msg string
	raw any
}

func (e *purgeRefusalError) Error() string { return e.msg }
func (e *purgeRefusalError) RefusalExtensions() map[string]any {
	return map[string]any{"code": "AGENT_PURGE_REFUSED", "refused": e.raw}
}

func newCmdPurgeTombstones(f *cmdutil.Factory) *cobra.Command {
	var apply bool
	cmd := &cobra.Command{
		Use:   "purge-tombstones <agent>... [--apply]",
		Short: "Permanently remove soft-deleted Agents (platform admin; dry run by default)",
		Long: `Permanently remove named soft-deleted Agents, with their own soft-deleted system
memories and the URN aliases that point at either, so their URNs can be taken
again. This is a client of the server's purge: the
server decides what is purgeable and what is removed, and this command adds no
rule of its own.

Platform admin only. Anyone else is refused FORBIDDEN (exit 8) with one
refusal that reads the same whether or not the target exists.

Give 1 to 50 Agents, each by id or canonical URN (never an old address). There
is no filter: only what you name is considered.

Without --apply this is a dry run that removes nothing. For each named Agent it
prints what an apply would remove (by kind and count), or the references that
refuse it (by kind and count). A refused Agent exits 5 after the whole report is
printed, so the others in the list are still shown. --apply is the only way to
delete. With --apply, one refused Agent refuses the whole call: nothing is
removed, the refusal is AGENT_PURGE_REFUSED (exit 5) and the text names each
refused Agent and its blockers. A successful apply prints the audit id.

A run against production needs its own grant in the authorizations register;
merging or installing this command authorizes none.

--json is the server's report, field for field (an empty list is []): applied, auditId, leftInPlace, notes
and targets (ref, agentId, agentUrn, systemMemoryId, systemMemoryUrn,
purgeable, blockers, removes). It prints nothing the server did not send. An inconsistent report (applied
does not match the request, no targets, an applied report with no audit id) is
an error, never success; after an apply, verify before retrying.`,
		Example: `  hadron admin purge-tombstones hrn:agent:acme.com:retired
  hadron admin purge-tombstones hrn:agent:acme.com:retired 01a2786662057790be9c520786aec4d6 --apply --json`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return exitcode.Newf(exitcode.Usage, "name at least one Agent (id or canonical URN); there is no filter")
			}
			if len(args) > maxPurgeRefs {
				return exitcode.Newf(exitcode.Usage, "%d Agents named; the server takes at most %d per call", len(args), maxPurgeRefs)
			}
			for _, a := range args {
				if strings.TrimSpace(a) == "" {
					return exitcode.Newf(exitcode.Usage, "an Agent ref is empty; give an id or canonical URN")
				}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.PurgeDeletedAgents(cmd.Context(), client, &gen.PurgeDeletedAgentsInput{Apply: &apply, Refs: args})
			if err != nil {
				if refusal, ok := api.AgentPurgeRefused(err); ok {
					return purgeRefused(refusal)
				}
				return api.MapError(err)
			}
			if resp == nil || resp.PurgeDeletedAgents == nil {
				return exitcode.Newf(exitcode.Error, "the server returned no purge report; whether anything was removed is unknown%s", map[bool]string{true: ", so verify before retrying", false: ""}[apply])
			}
			report, err := toPurgeReportDTO(resp.PurgeDeletedAgents, apply, args)
			if err != nil {
				return err
			}
			if err := output.Write(f.IOStreams, f.JSON, report, func(w io.Writer) error {
				return renderPurgeReport(w, report)
			}); err != nil {
				if apply {
					// The delete already happened: say so, and where the proof is.
					audit := "unknown"
					if report.AuditID != nil {
						audit = output.SafeCell(*report.AuditID)
					}
					return exitcode.Newf(exitcode.Error, "the purge WAS applied (audit %s) but its report could not be written: %v", audit, err)
				}
				return err
			}
			// A dry run that shows a refused Agent is not a clean answer: the
			// same names with --apply would be refused whole.
			if n := distinctCount(args); len(report.Targets) < n {
				fmt.Fprintf(f.IOStreams.ErrOut, "note: targets reported: %[2]d (distinct refs supplied: %[1]d): refs that name the same Agent (an id and its URN) are merged into one target\n", n, len(report.Targets))
			}
			var refused []string
			for _, t := range report.Targets {
				if !t.Purgeable {
					refused = append(refused, output.SafeCell(t.Ref))
				}
			}
			if len(refused) > 0 {
				return exitcode.Newf(exitcode.Conflict, "AGENT_PURGE_REFUSED: %d of %d named Agents cannot be purged: %s", len(refused), len(report.Targets), strings.Join(refused, ", "))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "Delete for real (default is a dry run that removes nothing)")
	return cmd
}

func distinctCount(refs []string) int {
	seen := map[string]bool{}
	for _, r := range refs {
		seen[r] = true
	}
	return len(seen)
}

func purgeRefused(r api.AgentPurgeRefusal) error {
	var b strings.Builder
	b.WriteString("AGENT_PURGE_REFUSED: nothing was removed")
	switch {
	case r.Malformed:
		b.WriteString(" (the server's refusal details could not be read; the raw extensions are in the --json error)")
	case len(r.Refused) == 0:
		b.WriteString(" (a system memory could not be purged)")
	}
	if !r.Malformed {
		for _, x := range r.Refused {
			fmt.Fprintf(&b, "\n  %s: %s", output.SafeCell(x.Ref), blockersText(x.Blockers))
		}
	}
	return exitcode.New(exitcode.Conflict, &purgeRefusalError{msg: b.String(), raw: r.Raw})
}

// firstErrWriter keeps the first write failure so a renderer can print freely
// and still report it: after an irreversible apply, a half-written report must
// not read as success.
type firstErrWriter struct {
	w   io.Writer
	err error
}

func (f *firstErrWriter) Write(p []byte) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	n, err := f.w.Write(p)
	f.err = err
	return n, err
}

func renderPurgeReport(out io.Writer, r purgeReportDTO) error {
	w := &firstErrWriter{w: out}
	if r.Applied {
		audit := "—"
		if r.AuditID != nil {
			audit = output.SafeCell(*r.AuditID)
		}
		fmt.Fprintf(w, "Applied: the named Agents were removed (audit %s)\n", audit)
	} else {
		fmt.Fprintln(w, "Dry run: nothing was removed. Add --apply to delete.")
	}
	t := output.NewTable(w, "AGENT", "PURGEABLE", "REMOVES", "BLOCKED BY")
	for _, tg := range r.Targets {
		t.Row(output.SafeCell(tg.Ref), fmt.Sprint(tg.Purgeable), countsText(tg.Removes), countsText(tg.Blockers))
	}
	if err := t.Flush(); err != nil {
		return err
	}
	for _, l := range r.LeftInPlace {
		fmt.Fprintf(w, "left in place: %s\n", output.SafeCell(l))
	}
	for _, n := range r.Notes {
		fmt.Fprintf(w, "note: %s\n", output.SafeCell(n))
	}
	return w.err
}
