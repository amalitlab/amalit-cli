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
	"strings"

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
	Position      int                  `json:"position"`
	Named         bool                 `json:"named"`
	Pick          *dryRunPickDTO       `json:"pick"`
	FailureReason *string              `json:"failureReason"`
	Candidates    []dryRunCandidateDTO `json:"candidates"`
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
func previewItemFromTask(task json.RawMessage, positions *[]int) (*gen.PreviewAgentTaskMatchItemInput, error) {
	var item gen.PreviewAgentTaskMatchItemInput
	if err := json.Unmarshal(task, &item); err != nil {
		return nil, exitcode.Newf(exitcode.Usage, "--dry-run: reading the task's match fields: %v", err)
	}
	if positions != nil {
		item.BlockedByPositions = *positions
	}
	return &item, nil
}

// dryRunItemsFromBatch maps each --batch-file item to its preview item.
func dryRunItemsFromBatch(items []*gqltypes.CreateAgentTasksItemInput) ([]*gen.PreviewAgentTaskMatchItemInput, error) {
	out := make([]*gen.PreviewAgentTaskMatchItemInput, 0, len(items))
	for i, it := range items {
		p, err := previewItemFromTask(it.Task, it.BlockedByPositions)
		if err != nil {
			return nil, exitcode.Newf(exitcode.Usage, "task %d of %d: %v", i+1, len(items), err)
		}
		out = append(out, p)
	}
	return out, nil
}

// dryRunItemFromInput maps the single-create flags' input to a preview item.
func dryRunItemFromInput(input *gen.CreateAgentTaskInput) (*gen.PreviewAgentTaskMatchItemInput, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, exitcode.Newf(exitcode.Usage, "--dry-run: %v", err)
	}
	return previewItemFromTask(raw, nil)
}

// runTaskDryRun sends the one read and prints the answer.
func runTaskDryRun(ctx context.Context, f *cmdutil.Factory, appRef string, distinct *bool, items []*gen.PreviewAgentTaskMatchItemInput, mapErr func(error) error) error {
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
	dto := taskDryRunDTO{DryRun: true, TakenAt: p.TakenAt, Note: dryRunSnapshotNote, Items: []dryRunItemDTO{}}
	if p.Refusal != nil {
		dto.Refusal = &dryRunRefusalDTO{Position: p.Refusal.Position, Reason: p.Refusal.Reason}
	}
	for _, it := range p.Items {
		d := dryRunItemDTO{Position: it.Position, Named: it.Named, FailureReason: it.FailureReason, Candidates: []dryRunCandidateDTO{}}
		if it.Pick != nil {
			d.Pick = &dryRunPickDTO{Name: it.Pick.Name, WorkerID: it.Pick.WorkerId, Family: it.Pick.Family, Live: it.Pick.Live, NeedsHostStart: it.Pick.NeedsHostStart}
		}
		for _, c := range it.Candidates {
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

func writeDryRunText(w io.Writer, dto taskDryRunDTO) error {
	if _, err := fmt.Fprintf(w, "dry run: nothing was created, no worker was claimed (%s; taken %s)\n", dto.Note, output.SafeLine(dto.TakenAt, 40)); err != nil {
		return err
	}
	for _, it := range dto.Items {
		var head string
		switch {
		case it.Named:
			head = "names its assignee: nothing is matched"
		case it.Pick != nil:
			state := "live"
			if it.Pick.NeedsHostStart {
				state = "has no open session: needs a host start"
			} else if !it.Pick.Live {
				state = "not live"
			}
			head = fmt.Sprintf("would pick %s (%s), %s", output.SafeCell(it.Pick.Name), output.SafeCell(it.Pick.Family), state)
		default:
			reason := "unknown"
			if it.FailureReason != nil {
				reason = output.SafeCell(*it.FailureReason)
			}
			head = "no match: " + reason
		}
		if _, err := fmt.Fprintf(w, "%d. %s\n", it.Position, head); err != nil {
			return err
		}
		var eligible []string
		for _, c := range it.Candidates {
			switch {
			case c.Eligible:
				eligible = append(eligible, output.SafeCell(c.Name))
			default:
				why := strings.Join(sanitizeAll(c.Reasons), ", ")
				if c.TakenByPosition != nil {
					why += fmt.Sprintf(" by task %d", *c.TakenByPosition)
				}
				if why == "" {
					why = "out (no reason named)"
				}
				if _, err := fmt.Fprintf(w, "   out: %s: %s\n", output.SafeCell(c.Name), why); err != nil {
					return err
				}
			}
		}
		if len(eligible) > 0 {
			if _, err := fmt.Fprintf(w, "   eligible, ranked after the pick: %s\n", strings.Join(eligible, ", ")); err != nil {
				return err
			}
		}
	}
	if dto.Refusal != nil {
		if _, err := fmt.Fprintf(w, "the real call would be REFUSED at task %d (%s): a batch is all or none, so nothing would be created\n", dto.Refusal.Position, output.SafeCell(dto.Refusal.Reason)); err != nil {
			return err
		}
	}
	return nil
}

func sanitizeAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = output.SafeCell(s)
	}
	return out
}
