package team

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// cli#3901: a READY head can still carry seat findings nobody gave a disposition, and the delivery
// is then sent back. `pr readiness` and `pr ready` say so beside their answer. It is a notice: it
// changes no verdict and no exit code, and a read that fails is reported, never counted as zero.

// prUndisposedPageBound stops a list that never ends; at the server's page cap it is far past any
// build task's seats.
const prUndisposedPageBound = 50

type prUndisposedTaskDTO struct {
	ID     string `json:"id"`
	Handle string `json:"handle"`
	Count  int    `json:"count"`
}

// prUndisposedDTO is `undisposedFindings` in --json. Count is null when the findings could not be
// counted, and Unavailable then says why.
type prUndisposedDTO struct {
	Count       *int                  `json:"count"`
	Tasks       []prUndisposedTaskDTO `json:"tasks"`
	Unavailable *string               `json:"unavailable"`
}

// prUndisposedFindings reads the undisposed seat findings of one build task. It returns no error:
// the caller already holds the answer it was asked for.
func prUndisposedFindings(ctx context.Context, client graphql.Client, buildRef string) *prUndisposedDTO {
	tasks, total, err := readPRUndisposed(ctx, client, buildRef)
	if err != nil {
		reason := err.Error()
		return &prUndisposedDTO{Tasks: []prUndisposedTaskDTO{}, Unavailable: &reason}
	}
	return &prUndisposedDTO{Count: &total, Tasks: tasks}
}

func readPRUndisposed(ctx context.Context, client graphql.Client, buildRef string) ([]prUndisposedTaskDTO, int, error) {
	build, err := gen.PRBuildTask(ctx, client, buildRef)
	if err != nil {
		return nil, 0, mapTaskError(err)
	}
	if build == nil || build.AgentTask == nil || build.AgentTask.Id == "" || build.AgentTask.AppId == "" {
		return nil, 0, exitcode.Newf(exitcode.NotFound, "the build task is not readable")
	}
	tasks, total, offset := []prUndisposedTaskDTO{}, 0, 0
	for range prUndisposedPageBound {
		r, err := gen.PRUndisposedSeats(ctx, client, build.AgentTask.AppId, build.AgentTask.Id, teamEventPageCap, offset)
		if err != nil {
			return nil, 0, mapTaskError(err)
		}
		if r == nil || r.AgentTasksPage == nil || r.AgentTasksPage.Items == nil {
			return nil, 0, malformedTaskPage("the page or its items are missing")
		}
		page := r.AgentTasksPage
		if page.HasMore == nil {
			return nil, 0, malformedTaskPage("the page does not say whether more remain")
		}
		if len(page.Items) == 0 && *page.HasMore {
			return nil, 0, malformedTaskPage("an empty page claims more remain")
		}
		for _, item := range page.Items {
			if item == nil || item.Result == nil || item.Result.Findings == nil || item.Result.Findings.Total == nil ||
				item.FindingDispositions == nil || item.FindingDispositions.Total == nil {
				return nil, 0, malformedTaskPage("a task came without its finding totals")
			}
			// Zero or less: disposed between the list's filter and these totals.
			if n := *item.Result.Findings.Total - *item.FindingDispositions.Total; n > 0 {
				tasks = append(tasks, prUndisposedTaskDTO{ID: item.Id, Handle: item.Handle, Count: n})
				total += n
			}
		}
		if !*page.HasMore {
			return tasks, total, nil
		}
		offset += len(page.Items)
	}
	return nil, 0, malformedTaskPage("the list did not end")
}

// renderPRUndisposed prints the one notice line, or nothing when there is nothing to say.
func renderPRUndisposed(w io.Writer, d *prUndisposedDTO) error {
	switch {
	case d == nil:
		return nil
	case d.Unavailable != nil:
		_, err := fmt.Fprintf(w, "notice: seat findings without a disposition could not be counted: %s\n", output.SafeCell(strings.Join(strings.Fields(*d.Unavailable), " ")))
		return err
	case *d.Count == 0:
		return nil
	}
	handles := make([]string, len(d.Tasks))
	for i, task := range d.Tasks {
		handles[i] = output.SafeCell(task.Handle)
	}
	noun := "seat findings have"
	if *d.Count == 1 {
		noun = "seat finding has"
	}
	_, err := fmt.Fprintf(w, "notice: %d %s no disposition, on %s (hadron team task dispose-finding)\n", *d.Count, noun, strings.Join(handles, ", "))
	return err
}
