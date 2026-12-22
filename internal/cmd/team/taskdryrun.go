package team

// `amalit team task create --dry-run` (cli#3820, hadron-server#6431, cor:agt:060:10):
// ask the platform who the matcher would pick for each task, and why every other
// candidate is out, without creating anything. One read, `previewAgentTaskMatch`;
// no mutation is ever sent, so no task, event or assignment exists afterwards and
// no worker is claimed. The answer is a snapshot, and the output says so.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// dryRunSnapshotNote is printed with every dry run: the answer is a moment in
// time, not a reservation (the issue's acceptance).
const dryRunSnapshotNote = "a snapshot, not a reservation: a real create a moment later can pick another worker"

type dryRunPickDTO struct {
	Name           string `json:"name"`
	WorkerID       string `json:"workerId"`
	Family         string `json:"family"`
	Live           bool   `json:"live"`
	NeedsHostStart bool   `json:"needsHostStart"`
}

type dryRunCandidateDTO struct {
	Name            string   `json:"name"`
	WorkerID        string   `json:"workerId"`
	Eligible        bool     `json:"eligible"`
	Reasons         []string `json:"reasons"`
	TakenByPosition *int     `json:"takenByPosition"`
}

type dryRunItemDTO struct {
	Position int  `json:"position"`
	Named    bool `json:"named"`
	// MatchRequested: a real create would run the match now (match: true). When false the
	// task is left unassigned for the matcher's automatic run, and the pick is who that
	// match would pick, not who the create assigns.
	MatchRequested bool                 `json:"matchRequested"`
	backlog        bool                 // text only: a backlog task is never matched
	Pick           *dryRunPickDTO       `json:"pick"`
	FailureReason  *string              `json:"failureReason"`
	Candidates     []dryRunCandidateDTO `json:"candidates"`
}

type dryRunRefusalDTO struct {
	Position int    `json:"position"`
	Reason   string `json:"reason"`
}

// taskDryRunDTO is the stable --json shape of a dry run.
type taskDryRunDTO struct {
	DryRun  bool              `json:"dryRun"` // always true: nothing was written
	TakenAt string            `json:"takenAt"`
	Note    string            `json:"note"`
	Refusal *dryRunRefusalDTO `json:"refusal"`
	Items   []dryRunItemDTO   `json:"items"`
}

// previewItemFromTask turns one task's create input, as JSON, into the preview's
// item: the preview takes only the fields that decide the match, so the rest
// (title, description, references) is dropped by the decode. The same JSON a real
// create would send is the source, so the two cannot disagree about a field.
func previewItemFromTask(task json.RawMessage, positions *[]int) (*gen.PreviewAgentTaskMatchItemInput, dryRunAsk, error) {
	var none dryRunAsk
	var item gen.PreviewAgentTaskMatchItemInput
	if err := json.Unmarshal(task, &item); err != nil {
		return nil, none, exitcode.Newf(exitcode.Usage, "--dry-run: reading the task's match fields: %v", err)
	}
	var m struct {
		Match  *bool  `json:"match"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(task, &m); err != nil {
		return nil, none, exitcode.Newf(exitcode.Usage, "--dry-run: reading the task's match field: %v", err)
	}
	if positions != nil {
		item.BlockedByPositions = *positions
	}
	return &item, dryRunAsk{match: m.Match != nil && *m.Match, backlog: strings.EqualFold(m.Status, "backlog")}, nil
}

// dryRunAsk is what a create asks of the matcher, which the preview does not take.
type dryRunAsk struct{ match, backlog bool }

// dryRunItemsFromBatch maps each --batch-file item to its preview item.
func dryRunItemsFromBatch(items []*gqltypes.CreateAgentTasksItemInput) ([]*gen.PreviewAgentTaskMatchItemInput, []dryRunAsk, error) {
	out := make([]*gen.PreviewAgentTaskMatchItemInput, 0, len(items))
	asks := make([]dryRunAsk, 0, len(items))
	for i, it := range items {
		p, a, err := previewItemFromTask(it.Task, it.BlockedByPositions)
		if err != nil {
			return nil, nil, exitcode.Newf(exitcode.Usage, "task %d of %d: %v", i+1, len(items), err)
		}
		out = append(out, p)
		asks = append(asks, a)
	}
	return out, asks, nil
}

// dryRunItemFromInput maps the single-create flags' input to a preview item.
func dryRunItemFromInput(input *gen.CreateAgentTaskInput) (*gen.PreviewAgentTaskMatchItemInput, dryRunAsk, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, dryRunAsk{}, exitcode.Newf(exitcode.Usage, "--dry-run: %v", err)
	}
	return previewItemFromTask(raw, nil)
}

// runTaskDryRun sends the one read and prints the answer.
func runTaskDryRun(ctx context.Context, f *cmdutil.Factory, appRef string, distinct *bool, items []*gen.PreviewAgentTaskMatchItemInput, asks []dryRunAsk, mapErr func(error) error) error {
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	resp, err := gen.AgentTaskMatchPreview(ctx, client, appRef, distinct, items)
	if err != nil {
		// A server from before hadron-server#6633 has no such query: say so, and that
		// nothing was written (a dry run never writes), rather than a bare validation error.
		// Such a server lacks the input type too, so the framework answers with two
		// errors (the unknown type and the unknown field): one refusal, not a mix.
		if api.IsFrameworkValidationRejectingSuccessor(err, "previewAgentTaskMatch", []string{"previewAgentTaskMatch"}, []string{"PreviewAgentTaskMatchItemInput"}) {
			return exitcode.Newf(exitcode.Usage, "--dry-run needs a newer server that has the match preview (hadron-server#6431); nothing was created")
		}
		return mapErr(err)
	}
	if resp == nil {
		return exitcode.Newf(exitcode.Usage, "the server answered the match preview with nothing; nothing was created")
	}
	p := resp.PreviewAgentTaskMatch
	if p == nil {
		return exitcode.Newf(exitcode.Usage, "the server answered the match preview with nothing; nothing was created")
	}
	dto := taskDryRunDTO{DryRun: true, TakenAt: p.TakenAt, Note: dryRunSnapshotNote, Items: []dryRunItemDTO{}}
	if len(p.Items) < len(asks) {
		return exitcode.Newf(exitcode.Usage, "the server answered the match preview for %d of %d tasks; nothing was created", len(p.Items), len(asks))
	}
	if p.Refusal != nil {
		dto.Refusal = &dryRunRefusalDTO{Position: p.Refusal.Position, Reason: p.Refusal.Reason}
	}
	for i, it := range p.Items {
		if it == nil {
			return exitcode.Newf(exitcode.Usage, "the server answered the match preview with an empty task; nothing was created")
		}
		d := dryRunItemDTO{Position: it.Position, Named: it.Named, MatchRequested: i < len(asks) && asks[i].match, backlog: i < len(asks) && asks[i].backlog, FailureReason: it.FailureReason, Candidates: []dryRunCandidateDTO{}}
		if it.Pick != nil {
			d.Pick = &dryRunPickDTO{Name: it.Pick.Name, WorkerID: it.Pick.WorkerId, Family: it.Pick.Family, Live: it.Pick.Live, NeedsHostStart: it.Pick.NeedsHostStart}
		}
		for _, c := range it.Candidates {
			if c == nil {
				return exitcode.Newf(exitcode.Usage, "the server answered the match preview with an empty candidate; nothing was created")
			}
			reasons := make([]string, 0, len(c.Reasons))
			for _, r := range c.Reasons {
				reasons = append(reasons, string(r))
			}
			d.Candidates = append(d.Candidates, dryRunCandidateDTO{Name: c.Name, WorkerID: c.WorkerId, Eligible: c.Eligible, Reasons: reasons, TakenByPosition: c.TakenByPosition})
		}
		dto.Items = append(dto.Items, d)
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writeDryRunText(w, dto) })
}

// dryRunReasonGloss says in words what each reason the server names means, for the
// person reading the text; --json keeps the bare code. A code not listed prints as it
// is (the server's list is closed but additive).
var dryRunReasonGloss = map[string]string{
	"ENDING_SESSION":       "its session is ending",
	"FAMILY_EXCLUDED":      "its model family is excluded by the task",
	"FAMILY_UNAVAILABLE":   "none of the families the task allows is available in the App",
	"HOLDS_TASK":           "it already holds a task",
	"MODEL_GROUP_MISMATCH": "its model group is not one the task allows",
	"NAME_EXCLUDED":        "the task excludes it by name",
	"NOT_HELD":             "no person holds the worker",
	"NO_FAMILY":            "it runs on no model family the task allows, and no host can start it",
	"NO_LONGER_FREE":       "it was free in the snapshot but the final check refused it",
	"RETIRED":              "it is retired",
	"STALLED":              "it is stalled",
	"STOP_SIGNAL":          "a stop signal holds it back",
	"TAKEN_IN_BATCH":       "another task of this call has it",
	"TIER_BELOW_MINIMUM":   "its tier is below the task's minimum",
	"TIER_UNKNOWN":         "its tier is unknown, so the task's tier floor cannot be met",
	"UNAVAILABLE":          "it is marked unavailable",
	"USES_NO_TASKS":        "it takes no tasks",
	// Why a whole match failed; the server names these as a plain string.
	"NOBODY_FREE":           "no eligible worker is free for work",
	"NO_ROLE":               "no worker has a role the task asks for",
	"REQUIREMENTS_EXCLUDED": "the task's requirements rule every worker out",
	"TEAM_POOL_EMPTY":       "the named team has no worker to match",
}

func glossReason(code string) string {
	safe := output.SafeCell(code)
	if g, ok := dryRunReasonGloss[code]; ok {
		return safe + " (" + g + ")"
	}
	return safe
}

func writeDryRunText(w io.Writer, dto taskDryRunDTO) error {
	if _, err := fmt.Fprintf(w, "dry run: nothing was created, no worker was claimed\n%s; taken %s\n", capitalise(dto.Note), output.SafeLine(dto.TakenAt, 40)); err != nil {
		return err
	}
	many := len(dto.Items) > 1
	// Every task unmatched, none asked to match, none named or backlog: the same
	// "without --match" note would repeat per task, so say it once for the batch.
	// A refused batch creates nothing, so "a real create leaves these unassigned"
	// would contradict the refusal line: it keeps the per-task notes.
	batchNote := many && dto.Refusal == nil
	for _, it := range dto.Items {
		if !it.wantsUnmatchedNote() {
			batchNote = false
		}
	}
	for _, it := range dto.Items {
		var head string
		switch {
		case it.Named:
			head = "names its assignee: nothing is matched"
		case it.Pick != nil:
			state := "live"
			if it.Pick.NeedsHostStart {
				state = "has no open session: a host would start it"
			} else if !it.Pick.Live {
				state = "has a session that is not live now"
			}
			head = fmt.Sprintf("would pick %s (%s), %s", output.SafeCell(it.Pick.Name), output.SafeCell(it.Pick.Family), state)
		default:
			reason := "unknown"
			if it.FailureReason != nil {
				reason = glossReason(*it.FailureReason)
			}
			head = "no match: " + reason
		}
		prefix := ""
		if many {
			prefix = fmt.Sprintf("%d. ", it.Position)
		}
		if _, err := fmt.Fprintf(w, "%s%s\n", prefix, head); err != nil {
			return err
		}
		if it.Pick == nil && !it.Named {
			hint := "loosen the task's requirements"
			if slices.ContainsFunc(it.Candidates, func(c dryRunCandidateDTO) bool { return !c.Eligible }) {
				hint = "see the out: lines for why"
			}
			if _, err := fmt.Fprintf(w, "   to get a match, %s\n", hint); err != nil {
				return err
			}
		}
		if !it.Named && !it.MatchRequested && !batchNote {
			note := "without --match (match: true) this stays unassigned; the pick is the automatic match's"
			switch {
			case it.backlog:
				note = "a backlog task is not matched until it is made ready"
			case it.Pick == nil:
				note = "without --match (match: true) a real create leaves this unassigned for the automatic match"
			}
			if _, err := fmt.Fprintf(w, "   %s\n", note); err != nil {
				return err
			}
		}
		var eligible []string
		for _, c := range it.Candidates {
			if c.Eligible {
				eligible = append(eligible, output.SafeCell(c.Name))
				continue
			}
			why := make([]string, 0, len(c.Reasons))
			placed := false
			for _, r := range c.Reasons {
				if r == "TAKEN_IN_BATCH" && c.TakenByPosition != nil {
					why = append(why, fmt.Sprintf("%s (taken by task %d)", r, *c.TakenByPosition))
					placed = true
					continue
				}
				why = append(why, glossReason(r))
			}
			if c.TakenByPosition != nil && !placed {
				why = append(why, fmt.Sprintf("taken by task %d", *c.TakenByPosition))
			}
			line := strings.Join(why, ", ")
			if line == "" {
				line = "out (no reason named)"
			}
			if _, err := fmt.Fprintf(w, "   out: %s: %s\n", output.SafeCell(c.Name), line); err != nil {
				return err
			}
		}
		if len(eligible) > 0 {
			if _, err := fmt.Fprintf(w, "   eligible, ranked after the pick: %s\n", strings.Join(eligible, ", ")); err != nil {
				return err
			}
		}
	}
	if batchNote {
		if _, err := fmt.Fprintln(w, "without --match (match: true) a real create leaves these tasks unassigned for the automatic match"); err != nil {
			return err
		}
	}
	if dto.Refusal != nil {
		if _, err := fmt.Fprintf(w, "the real call would be REFUSED at task %d (%s): a batch is all or none, so nothing would be created\n", dto.Refusal.Position, glossReason(dto.Refusal.Reason)); err != nil {
			return err
		}
	}
	return nil
}

// wantsUnmatchedNote reports whether the task is one a real create would leave
// unassigned for the automatic match: not named, not asked to match, not backlog,
// and no pick. Only such tasks can share the one batch-level note.
func (it dryRunItemDTO) wantsUnmatchedNote() bool {
	return !it.Named && !it.MatchRequested && !it.backlog && it.Pick == nil
}

func capitalise(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// dryRunIgnoredFlags names the flags the user gave that do not decide the match, so
// the dry run says it ignored them instead of seeming to have checked them.
func dryRunIgnoredFlags(cmd *cobra.Command) []string {
	var out []string
	for _, name := range []string{"start-by", "finish-by", "project", "is-project", "finish-with-child", "close-session", "no-close-session", "tag", "external-id", "ref", "end-condition", "properties", "description", "source"} {
		if cmd.Flags().Changed(name) {
			out = append(out, name)
		}
	}
	return out
}
