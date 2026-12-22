package team

// The three project reports of server#6313 beside teamMetrics' others: the
// blockers and last activity of each started project, and the projects not
// started. Everything is the server's value, copied; the CLI derives nothing.

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// A server from before server#6313 rejects the whole document at once: the three
// new fields and the task type their fragment names (and, older still, "named",
// which the fallback then reports itself).
var (
	metricsOtherFallbackFields = []string{"blockers", "lastActivityAt", "named"}
	metricsFallbackTypes       = []string{"TeamMetricsTaskRef"}
)

const metricsNewUnavailable = "Blockers, last activity and projects not started: not available from this server"

type metricsTaskRefDTO struct {
	ID       string           `json:"id"`
	Handle   string           `json:"handle"`
	Name     *string          `json:"name"`
	Assignee *metricsOwnerDTO `json:"assignee"`
}

type metricsBlockerDTO struct {
	Blocked metricsTaskRefDTO `json:"blocked"`
	Blocker metricsTaskRefDTO `json:"blocker"`
}

type metricsBlockersDTO struct {
	Total     int                 `json:"total"`
	Truncated bool                `json:"truncated"`
	Entries   []metricsBlockerDTO `json:"entries"`
}

type metricsNotStartedProjectDTO struct {
	Project    metricsProjectDTO `json:"project"`
	CreatedAt  string            `json:"createdAt"`
	AgeSeconds int               `json:"ageSeconds"`
}

type metricsNotStartedDTO struct {
	Total     int                           `json:"total"`
	Truncated bool                          `json:"truncated"`
	Items     []metricsNotStartedProjectDTO `json:"items"`
}

// metricsFromFull maps the full answer: the reports both documents share go
// through metricsFromGen (the two generated types have the same JSON), then the
// three new fields are added. The keys are set only here, so a server without
// the fields leaves them out of --json rather than sending a null that would
// read as "not visible".
func metricsFromFull(m *gen.TeamMetricsFullTeamMetrics) (metricsDTO, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return metricsDTO{}, exitcode.Newf(exitcode.Error, "reading the server's answer: %v", err)
	}
	var base gen.TeamMetricsTeamMetrics
	if err := json.Unmarshal(b, &base); err != nil {
		return metricsDTO{}, exitcode.Newf(exitcode.Error, "reading the server's answer: %v", err)
	}
	dto, err := metricsFromGen(&base)
	if err != nil {
		return dto, err
	}
	if pr := m.Projects; pr != nil && dto.Projects != nil {
		i := 0
		for _, it := range pr.Items {
			if it == nil {
				continue // metricsFromGen skipped it too, so the rows still pair
			}
			if i >= len(dto.Projects.Items) {
				return dto, exitcode.Newf(exitcode.Error, "the server returned a malformed answer: the project rows do not pair; nothing was printed")
			}
			row := &dto.Projects.Items[i]
			i++
			last := it.LastActivityAt
			row.LastActivityAt = &last
			// A null blockers is not "none": the server's list is never null, and "none" would be a false all-clear.
			bl := it.Blockers
			if bl == nil {
				return dto, exitcode.Newf(exitcode.Error, "the server returned a malformed answer: a started project without its blockers; nothing was printed")
			}
			if bl.Total < 0 || len(bl.Entries) > bl.Total {
				return dto, exitcode.Newf(exitcode.Error, "the server returned a malformed answer: blockers with a total of %d beside %d entries; nothing was printed", bl.Total, len(bl.Entries))
			}
			blockers := &metricsBlockersDTO{Total: bl.Total, Truncated: bl.Truncated, Entries: []metricsBlockerDTO{}}
			for _, e := range bl.Entries {
				if e == nil || e.Blocked == nil || e.Blocker == nil {
					return dto, exitcode.Newf(exitcode.Error, "the server returned a malformed answer: a blocker entry without both tasks; nothing was printed")
				}
				blockers.Entries = append(blockers.Entries, metricsBlockerDTO{
					Blocked: taskRefFromGen(e.Blocked.TeamMetricsTaskRefFields),
					Blocker: taskRefFromGen(e.Blocker.TeamMetricsTaskRefFields),
				})
			}
			row.Blockers = blockers
		}
	}
	var notStarted *metricsNotStartedDTO
	if ns := m.ProjectsNotStarted; ns != nil {
		notStarted = &metricsNotStartedDTO{Total: ns.Total, Truncated: ns.Truncated, Items: []metricsNotStartedProjectDTO{}}
		for _, it := range ns.Items {
			if it == nil {
				continue
			}
			p := metricsNotStartedProjectDTO{CreatedAt: it.CreatedAt, AgeSeconds: it.AgeSeconds}
			if it.Project != nil {
				p.Project = projectFromGen(it.Project.TeamMetricsProjectFields)
			}
			notStarted.Items = append(notStarted.Items, p)
		}
	}
	dto.ProjectsNotStarted = &notStarted
	return dto, nil
}

func taskRefFromGen(t gen.TeamMetricsTaskRefFields) metricsTaskRefDTO {
	out := metricsTaskRefDTO{ID: t.Id, Handle: t.Handle, Name: t.Name}
	if a := t.Assignee; a != nil {
		out.Assignee = &metricsOwnerDTO{ID: a.Id, Kind: string(a.Kind), Name: a.Name, URN: a.Urn}
	}
	return out
}

// taskRefLabel is a task as a line names it: the handle, the name when it is
// readable, and the assignee ("unassigned" without one).
func taskRefLabel(t metricsTaskRefDTO) string {
	label := output.SafeCell(t.Handle)
	if t.Name != nil && *t.Name != "" {
		label += " " + output.SafeCell(*t.Name)
	}
	who := "unassigned"
	if a := t.Assignee; a != nil {
		who = a.ID
		if a.Name != nil && *a.Name != "" {
			who = *a.Name
		}
		who = output.SafeCell(who)
	}
	return label + " (" + who + ")"
}

// renderProjectExtras writes a started project's last activity and blockers;
// nothing when the server has no such fields (the report says so once).
func renderProjectExtras(line func(int, string, ...any), it metricsProjectRowDTO) {
	if it.LastActivityAt != nil {
		if at := *it.LastActivityAt; at == nil {
			line(2, "last activity: no activity")
		} else {
			line(2, "last activity: %s", output.SafeCell(*at))
		}
	}
	bl := it.Blockers
	if bl == nil {
		return
	}
	if bl.Total == 0 {
		line(2, "blockers: none")
		return
	}
	head := fmt.Sprintf("blockers: %d", bl.Total)
	if bl.Truncated {
		head += fmt.Sprintf(" (first %d of %d shown)", len(bl.Entries), bl.Total)
	}
	line(2, "%s", head)
	for _, e := range bl.Entries {
		line(3, "%s blocked by %s", taskRefLabel(e.Blocked), taskRefLabel(e.Blocker))
	}
}

// renderNotStarted writes the projects not started, apart from the started ones.
// The age is the server's ageSeconds as of asOf, never recomputed.
func renderNotStarted(line func(int, string, ...any), dto metricsDTO, label func(metricsProjectDTO) string) {
	if dto.ProjectsNotStarted == nil {
		line(0, "%s", metricsNewUnavailable)
		line(0, "")
		return
	}
	ns := *dto.ProjectsNotStarted
	switch {
	case ns == nil:
		line(0, "Projects not started: %s", metricsNotVisible)
	case ns.Total == 0 && len(ns.Items) == 0:
		line(0, "Projects not started: none")
	default:
		head := fmt.Sprintf("Projects not started: %d", ns.Total)
		if ns.Truncated {
			head += fmt.Sprintf(" (first %d of %d shown)", len(ns.Items), ns.Total)
		}
		line(0, "%s", head)
		for _, it := range ns.Items {
			line(1, "%s: created %s, age %s", label(it.Project), output.SafeCell(it.CreatedAt), metricsAge(it.AgeSeconds))
		}
	}
	line(0, "")
}

// metricsAge spells the server's age in seconds as days, hours and minutes.
func metricsAge(seconds int) string {
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	var parts []string
	d, h, m := seconds/86400, seconds%86400/3600, seconds%3600/60
	if d > 0 {
		parts = append(parts, fmt.Sprintf("%dd", d))
	}
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	return strings.Join(parts, " ")
}
