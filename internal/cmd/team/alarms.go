package team

// `team alarms` — the per-task join of a team's alarms (cli#1829): each alarm
// in effect beside its task's handle, title and status, the assignee and the
// assignee's roster state. Client-side composition over reads that already
// exist (the roster, the App's tasks, the alarm stream); the server decides
// what "in effect" means (cor:agt:050:20) and the CLI never re-derives it.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// alarmRosterDTO is the assignee's roster entry exactly as the server returns
// it (cor:agt:050:22): state is the server's TeamRosterState, never relabelled.
// "No session" is checkStatus NO_SESSION (with its reason) or liveSession false.
type alarmRosterDTO struct {
	State       string           `json:"state"`
	Bound       bool             `json:"bound"`
	LiveSession bool             `json:"liveSession"`
	CheckStatus *channelCheckDTO `json:"checkStatus"`
}

type alarmTaskDTO struct {
	ID     string `json:"id"`
	Handle string `json:"handle"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

type teamAlarmDTO struct {
	ID                string        `json:"id"`
	Type              string        `json:"type"`
	Severity          string        `json:"severity"`
	CreatedAt         string        `json:"createdAt"`
	AgeSeconds        int64         `json:"ageSeconds"`
	AcknowledgedAt    *string       `json:"acknowledgedAt"`
	AcknowledgedBy    *taskPartyDTO `json:"acknowledgedBy"`
	EscalationEndedAt *string       `json:"escalationEndedAt"`
	Task              alarmTaskDTO  `json:"task"`
	Assignee          *taskPartyDTO `json:"assignee"`
	// AssigneeRoster is null for a task with no assignee, a user assignee, or
	// a worker the roster does not list (it lists active workers only).
	AssigneeRoster *alarmRosterDTO `json:"assigneeRoster"`
	// With --all only: the task's acknowledged alarms and the age of its last
	// recorded activity — an acknowledgement stops the climb, not the stall.
	TaskAcknowledgedAlarms *int   `json:"taskAcknowledgedAlarms,omitempty"`
	TaskActivityAgeSeconds *int64 `json:"taskActivityAgeSeconds,omitempty"`
}

type teamAlarmsDTO struct {
	AppID string `json:"appId"`
	// Scope is "team" (with Coordinator) or "app" (every task of the App).
	Scope             string         `json:"scope"`
	Coordinator       *taskPartyDTO  `json:"coordinator"`
	CoordinatorSource string         `json:"coordinatorSource,omitempty"`
	All               bool           `json:"all"`
	Alarms            []teamAlarmDTO `json:"alarms"`
	// Incomplete is present only when the alarm walk stopped early.
	Incomplete *alarmCountsDTO `json:"incomplete,omitempty"`
}

func newCmdTeamAlarms(f *cmdutil.Factory) *cobra.Command {
	var team, since string
	var all bool
	var timeout time.Duration
	var types, statuses []string
	cmd := &cobra.Command{
		Use:   "alarms [--team[=worker:<ref>]] [--all] [--type <t>,...] [--status <s>,...] [--since <time>] [--timeout <d>]",
		Short: "Alarms in effect on a team's tasks, with each task and its assignee's roster state",
		Long: `List the task-stall alarms IN EFFECT, one row per alarm, each beside its task's
handle, title and status, the assignee, and the assignee's roster state: the
walk from task list to per-task events to task get to roster, in one command.

SCOPE is the one "team" means in ` + "`team task list --team`" + `: bare --team is the bound
worker's team, --team=worker:<ref> another coordinator's. Without --team the
view is every task of the App.

IN EFFECT is the server's answer: unacknowledged and with no escalation end
recorded, the same filter as ` + "`team events --alarms-in-effect`" + `. The CLI never
works it out itself. --all lists every alarm instead, acknowledged or past its
escalation end, and adds per task the number of its acknowledged alarms
(ACKED) and the age of its last recorded activity (IDLE): an acknowledgement
stops the climb, not the stall. ACKED counts only the alarms this command's
walk read — a lower bound whenever the walk is incomplete — and IDLE is
absent, not zero, when the task's own timestamp is unreadable: an unknown age
is not a zero one.

Only alarms on a task appear; task-less alarms (dark-worker,
alarm.lead-cadence, start-failing, alarm.relaunch-stuck) are read with
` + "`team events --alarms`" + `. Tasks are PENDING and STARTED unless --status names
others, so an alarm on a finished task is not listed by default.

The roster state is the server's TeamRosterState as returned (YOUR_MOVE ...
NOT_LAUNCHABLE), not relabelled, with the check status beside it
(NO_SESSION and its reason say the assignee has no session). An assignee the
roster does not list, or a person, has none.

--type filters alarm types (e.g. stall.not-started), repeatable or comma
separated. --since is an RFC 3339 time: only alarms strictly after it. Rows are
newest alarm first. The walk pages the stream itself to its end; if it cannot
finish, the output says it is incomplete and --json carries "incomplete": the
marker names the last event read (or that none was) and, on a page-limit stop,
the cursor to resume from (lastEventId/resumeCursor). A cursor the walk has
already used, repeated immediately or cycling, stops as a stall and offers no
cursor — it is known not to make progress.

Only the tasks of the statuses shown are read (the server filters them), so an
App's finished tasks cost nothing. --timeout bounds the whole read (default
` + alarmsTimeoutDefault.String() + `, 0 for none): a stage that has not finished by
then is named on a line "incomplete: the task read did not finish within <d>"
(the task read gets three quarters of --timeout, the alarm read all of it)
(or the alarm read; both when both), the alarms read so far are listed (one whose task was not read, by its ids), --json carries
"incomplete" with the stage, and the exit is 7.`,
		Example: `  amalit team alarms --team
  amalit team alarms --team=worker:Eden --status STARTED
  amalit team alarms --team --all --type stall.no-progress,stall.owner-unreactive --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			teamGiven := cmd.Flags().Changed("team")
			if teamGiven && team != teamFlagBound {
				p, err := parseTaskPartyFlag("--team", team)
				if err != nil {
					return err
				}
				if p.Worker == nil {
					return exitcode.Newf(exitcode.Usage, "--team names a worker (worker:<id, URN or name>); the value given is not shown")
				}
			}
			wanted := map[string]bool{}
			if len(statuses) == 0 {
				wanted["PENDING"], wanted["STARTED"] = true, true
			}
			for _, s := range statuses {
				if !taskStatuses[strings.ToUpper(s)] {
					return exitcode.Newf(exitcode.Usage, "--status takes %s", taskStatusDoc)
				}
				wanted[strings.ToUpper(s)] = true
			}
			for _, ty := range types {
				if strings.TrimSpace(ty) == "" {
					return exitcode.Newf(exitcode.Usage, "--type takes alarm types such as stall.not-started, got an empty value")
				}
			}
			if cmd.Flags().Changed("since") {
				if _, err := time.Parse(time.RFC3339, since); err != nil {
					return exitcode.Newf(exitcode.Usage, "--since takes an RFC 3339 timestamp, e.g. 2026-10-12T00:00:00Z")
				}
			}
			if timeout < 0 {
				return exitcode.Newf(exitcode.Usage, "--timeout takes a duration such as 30s, or 0 for no bound; a negative one is not a bound")
			}
			// The clock starts here, so the roster read is inside the bound too (cli#4743).
			start := time.Now()
			b, err := readBindingOrNilWithApp(ctx, f)
			if err != nil && !errors.Is(err, errNoWorktree) {
				return err
			}
			if teamGiven && team == teamFlagBound && (b == nil || b.WorkerID == "") {
				return exitcode.Newf(exitcode.Usage, "a bare --team means the bound worker's team, and this worktree has no worker session — name one with --team=worker:<ref>")
			}
			scope, err := resolveTeamAppScope(ctx, f, b)
			if err != nil {
				return err
			}
			appLabel := lazyAppLabel(ctx, f, scope)
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			rosterCtx, cancelRoster := boundedBy(ctx, start, timeout)
			defer cancelRoster()
			rosterResp, err := gen.TeamAlarmRoster(rosterCtx, client, scope.Ref)
			if err != nil {
				if deadlineHit(ctx, rosterCtx) {
					return exitcode.Newf(exitcode.Unavailable, "the roster read did not finish within %s: nothing was read; try again, or raise --timeout", timeout)
				}
				return mapTaskError(err)
			}
			if rosterResp.TeamRoster == nil {
				return exitcode.Newf(exitcode.Error, "the server returned no roster for the App; nothing was read")
			}
			workers := []rosterWorker{}
			rosterByWorker := map[string]*alarmRosterDTO{}
			for _, w := range rosterResp.TeamRoster.Workers {
				if w == nil || w.Worker == nil {
					continue
				}
				rw := rosterWorker{party: *partyDTO(w.Worker)}
				if w.ReportsTo != nil {
					rw.reportsTo = w.ReportsTo.Id
				}
				workers = append(workers, rw)
				entry := &alarmRosterDTO{State: string(w.State), Bound: w.Bound, LiveSession: w.LiveSession}
				if w.CheckStatus != nil {
					entry.CheckStatus = channelCheckFromFields(w.CheckStatus.ChannelCheckFields)
				}
				rosterByWorker[rw.party.ID] = entry
			}
			dto := teamAlarmsDTO{AppID: rosterResp.TeamRoster.AppId, Scope: "app", All: all, Alarms: []teamAlarmDTO{}}
			var inTeam map[string]bool
			if teamGiven {
				var coordinatorRef, source string
				if team == teamFlagBound {
					// Only a bare --team reads the binding (guarded above).
					coordinatorRef, source = b.WorkerID, "the bound worker"
				} else {
					_, coordinatorRef, _ = strings.Cut(team, ":")
					source = "from --team"
				}
				coordinator, members, ok := resolveTeam(workers, coordinatorRef)
				if !ok {
					return exitcode.Newf(exitcode.NotFound, "the worker (the ref given is not shown) is not on the roster of the App (the roster lists active workers; a retired worker leads no team here)")
				}
				inTeam = map[string]bool{}
				for _, m := range members {
					inTeam[m.ID] = true
				}
				dto.Scope, dto.Coordinator, dto.CoordinatorSource = "team", &coordinator, source
			}
			// cli#4743: ask the server for the statuses shown, not for every task of the App (87,221 of them, in 437 serial
			// pages, when the view kept 472). The two stages share one bound: the task read gets three quarters of it.
			taskCtx, cancelTasks := boundedBy(ctx, start, timeout*3/4)
			defer cancelTasks()
			tasks, err := readTasksPartial(taskCtx, f, scope.Ref, nil, statusFilter(wanted))
			tasksIncomplete := false
			if err != nil {
				if !deadlineHit(ctx, taskCtx) {
					return err
				}
				tasksIncomplete = true
			}
			if inTeam != nil && !tasksIncomplete {
				// A team's tasks include every descendant of a selected task, so a live child of a finished parent needs the
				// parent: the ancestors are read, as `team task list --team` does (cli#3664), and shown only if their status is.
				// A separate value: readAncestors returns none on an error, and the tasks already read must not be lost with it.
				withAncestors, aerr := readAncestors(taskCtx, client, rosterResp.TeamRoster.AppId, tasks)
				switch {
				case aerr == nil:
					tasks = withAncestors
				case deadlineHit(ctx, taskCtx):
					tasksIncomplete = true
				default:
					return aerr
				}
			}
			var inScope map[string]string
			if inTeam != nil {
				inScope = selectTeamTasks(tasks, inTeam)
			}
			byID := map[string]taskDTO{}
			readStatus := map[string]string{}
			for _, t := range tasks {
				readStatus[t.ID] = t.Status
				if inScope != nil {
					if _, ok := inScope[t.ID]; !ok {
						continue
					}
				}
				if wanted[t.Status] {
					byID[t.ID] = t
				}
			}

			walkCtx, cancelWalk := boundedBy(ctx, start, timeout)
			defer cancelWalk()
			events, stop, err := walkAlarms(walkCtx, client, f.IOStreams.ErrOut, rosterResp.TeamRoster.AppId, !all, since, types)
			if err != nil {
				return err
			}
			if stop != nil {
				dto.Incomplete = &alarmCountsDTO{Complete: false, Reason: stop.Reason, LastEventID: stop.LastEventID, ResumeCursor: stop.ResumeCursor, Pages: stop.Pages}
			}
			// The stages the bound ended, in reading order: both can be, and each is named (the walk's own fields stay as they were).
			var unfinished []string
			if tasksIncomplete {
				unfinished = append(unfinished, "tasks")
			}
			if stop != nil && stop.Reason == alarmStopDeadline {
				unfinished = append(unfinished, "alarms")
			}
			if len(unfinished) > 0 {
				if dto.Incomplete == nil {
					dto.Incomplete = &alarmCountsDTO{Complete: false, Reason: alarmStopDeadline}
				}
				dto.Incomplete.Stage, dto.Incomplete.Stages = unfinished[0], unfinished
				if tasksIncomplete {
					n := len(tasks)
					dto.Incomplete.TasksRead = &n
				}
			}
			now := time.Now()
			ackedByTask := map[string]int{}
			for _, e := range events {
				if e.AcknowledgedAt != nil && e.TaskId != nil {
					ackedByTask[*e.TaskId]++
				}
			}
			for _, e := range events {
				if e.TaskId == nil {
					continue
				}
				t, ok := byID[*e.TaskId]
				if !ok {
					// A task read that did not finish cannot say whether this alarm's task is shown: unless the task was read and its
					// status is not one asked for, the row is kept by its ids, so the event id an owner needs for `team alarm ack`
					// is not lost with the task (cli#4743).
					if st, read := readStatus[*e.TaskId]; tasksIncomplete && (!read || wanted[st]) {
						dto.Alarms = append(dto.Alarms, idOnlyAlarmRow(e, now))
					}
					continue
				}
				row := alarmRowBase(e, now)
				row.Task, row.Assignee = alarmTaskDTO{ID: t.ID, Handle: t.Handle, Title: t.Title, Status: t.Status}, t.Assignee
				if t.Assignee != nil && t.Assignee.Kind == string(gen.AgentTaskPartyKindWorker) {
					row.AssigneeRoster = rosterByWorker[t.Assignee.ID]
				}
				if all {
					n := ackedByTask[t.ID]
					row.TaskAcknowledgedAlarms = &n
					if age, _, aerr := taskAge(t, now); aerr == nil {
						secs := int64(age / time.Second)
						row.TaskActivityAgeSeconds = &secs
					}
				}
				dto.Alarms = append(dto.Alarms, row)
			}

			werr := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if _, err := fmt.Fprintf(w, "app: %s\n", appLabel()); err != nil {
					return err
				}
				if dto.Coordinator != nil {
					if _, err := fmt.Fprintf(w, "team: %s (%s)\n", partyCell(dto.Coordinator), dto.CoordinatorSource); err != nil {
						return err
					}
				}
				if dto.Incomplete != nil && len(dto.Incomplete.Stages) > 0 {
					if _, err := fmt.Fprintf(w, "%s\n", incompleteLine(dto.Incomplete.Stages, timeout, len(tasks), len(events))); err != nil {
						return err
					}
				}
				if stop != nil && stop.Reason != alarmStopDeadline {
					if _, err := fmt.Fprintf(w, "alarms: the list is INCOMPLETE (paging stopped: %s %s after %d pages); more alarms may exist\n", stop.Reason, stop.stopPoint(), stop.Pages); err != nil {
						return err
					}
				}
				if len(dto.Alarms) == 0 {
					// An incomplete walk proves nothing about the pages it never
					// read: "none in effect" would be a claim outrunning its evidence.
					if stop != nil {
						_, err := fmt.Fprintln(w, "no alarms found in the pages read")
						return err
					}
					if all {
						_, err := fmt.Fprintln(w, "no alarms")
						return err
					}
					_, err := fmt.Fprintln(w, "no alarms in effect")
					return err
				}
				return renderTeamAlarms(w, dto, all)
			})
			if werr != nil {
				return werr
			}
			if dto.Incomplete != nil && len(dto.Incomplete.Stages) > 0 {
				return exitcode.Newf(exitcode.Unavailable, "%s: what was read is shown, and is incomplete; %s", incompleteClauses(dto.Incomplete.Stages, timeout), incompleteAdvice(dto.Incomplete.Stages))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&team, "team", "", "a coordinator's team: bare for the bound worker, or --team=worker:<ref> (default: every task of the App)")
	cmd.Flags().Lookup("team").NoOptDefVal = teamFlagBound
	cmd.Flags().BoolVar(&all, "all", false, "every alarm, acknowledged or past its escalation end too; adds ACKED and IDLE per task")
	cmd.Flags().StringSliceVar(&types, "type", nil, "alarm type filter, repeatable or comma separated (e.g. stall.not-started)")
	cmd.Flags().StringSliceVar(&statuses, "status", nil, "task status filter, repeatable ("+taskStatusDoc+"; default PENDING and STARTED)")
	cmd.Flags().StringVar(&since, "since", "", "RFC 3339 time; alarms strictly after it")
	cmd.Flags().DurationVar(&timeout, "timeout", alarmsTimeoutDefault, "bound for the whole read, e.g. 30s; 0 for none (a stage not finished by then is named, and the exit is 7)")
	return cmd
}

const alarmsTimeoutDefault = 24 * time.Second

// alarmStopDeadline is a walk or task read the --timeout bound ended (cli#4743).
const alarmStopDeadline = "deadline"

// boundedBy is ctx limited to d after start; d of 0 or less is no bound.
func boundedBy(ctx context.Context, start time.Time, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, start.Add(d))
}

// deadlineHit is true when the bound, not the caller, ended the read.
func deadlineHit(parent, bounded context.Context) bool {
	return parent.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded)
}

// alarmRowBase is the part of a row every alarm has, before its task is known.
func alarmRowBase(e *gen.AgentTeamEventFields, now time.Time) teamAlarmDTO {
	row := teamAlarmDTO{ID: e.Id, Type: e.Type, CreatedAt: e.CreatedAt, AcknowledgedAt: e.AcknowledgedAt,
		AcknowledgedBy: partyDTO(e.AcknowledgedBy), EscalationEndedAt: e.EscalationEndedAt}
	if e.Severity != nil {
		row.Severity = string(*e.Severity)
	}
	if at, perr := time.Parse(time.RFC3339Nano, e.CreatedAt); perr == nil {
		row.AgeSeconds = int64(now.Sub(at) / time.Second)
	}
	return row
}

// idOnlyAlarmRow is an alarm whose task was not read: its ids, nothing about the task.
func idOnlyAlarmRow(e *gen.AgentTeamEventFields, now time.Time) teamAlarmDTO {
	row := alarmRowBase(e, now)
	row.Task = alarmTaskDTO{ID: *e.TaskId}
	return row
}

// stageBound is the part of --timeout a stage gets: the task read three quarters, the alarm read the whole (it starts later).
func stageBound(stage string, timeout time.Duration) time.Duration {
	if stage == "tasks" {
		return timeout * 3 / 4
	}
	return timeout
}

func incompleteClauses(stages []string, timeout time.Duration) string {
	parts := make([]string, 0, len(stages))
	for _, st := range stages {
		noun := "alarm"
		if st == "tasks" {
			noun = "task"
		}
		parts = append(parts, fmt.Sprintf("the %s read did not finish within %s", noun, stageBound(st, timeout)))
	}
	return strings.Join(parts, "; ")
}

// incompleteLine is the stdout line a bounded stage leaves: "incomplete: <stage> did not finish", with what was read.
func incompleteLine(stages []string, timeout time.Duration, tasks, events int) string {
	line := "incomplete: " + incompleteClauses(stages, timeout)
	for _, st := range stages {
		if st == "tasks" {
			line += fmt.Sprintf(" (%d tasks read; an alarm whose task was not read, or whose team could not be worked out from the part that was, is listed by its ids)", tasks)
		} else {
			line += fmt.Sprintf(" (%d alarm events read; more alarms may exist)", events)
		}
	}
	return line
}

// incompleteAdvice names what narrows each stage: --type and --since filter the alarm read, never the task read.
func incompleteAdvice(stages []string) string {
	var hints []string
	for _, st := range stages {
		if st == "tasks" {
			hints = append(hints, "narrow the task read with --status")
		} else {
			hints = append(hints, "narrow the alarm read with --type or --since")
		}
	}
	return strings.Join(hints, ", ") + ", or raise --timeout"
}

// walkAlarms reads the App's alarm events newest-first to the server's page
// end. inEffect is the server's own filter (cor:agt:050:20); the rows are
// returned as the server sent them. A walk that cannot finish returns an
// alarmWalkStop rather than a silent truncation.
func walkAlarms(ctx context.Context, client graphql.Client, errOut io.Writer, appID string, inEffect bool, since string, types []string) ([]*gen.AgentTeamEventFields, *alarmWalkStop, error) {
	var out []*gen.AgentTeamEventFields
	var before *string
	pageSize := teamEventPageCap
	seen := map[string]bool{}
	// Cursors already paged from: a revisit is a stall, not progress. The
	// server's cursor is an event id (`team events --after` takes one), so a
	// revisit is the same position again, not a new one.
	cursors := map[string]bool{}
	// last is the last event id read anywhere in the walk, not just this page,
	// so an empty final page cannot erase what earlier pages read.
	last := ""
	stop := func(reason, lastEventID, resumeCursor string, pages int) ([]*gen.AgentTeamEventFields, *alarmWalkStop, error) {
		s := &alarmWalkStop{Reason: reason, LastEventID: lastEventID, ResumeCursor: resumeCursor, Pages: pages}
		fmt.Fprintf(errOut, "note: alarm paging stopped (%s) %s without exhausting the stream; the list is incomplete\n", reason, s.stopPoint())
		return out, s, nil
	}
	for pages := 1; ; pages++ {
		resp, err := gen.AgentTeamEventsPage(ctx, client, appID, nil, before, boolPtr(true), nil, boolPtr(true), boolPtr(inEffect), &pageSize, optStr(since), nil, types)
		if err != nil {
			// The bound ran out inside this request: what the earlier pages read is returned, marked incomplete (cli#4743).
			if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return stop(alarmStopDeadline, last, "", pages-1)
			}
			return nil, nil, api.MapError(err)
		}
		page := resp.AgentTeamEventsPage
		if page == nil {
			return nil, nil, exitcode.Newf(exitcode.Error, "the server returned no alarm page; the list cannot be trusted")
		}
		for _, e := range page.Events {
			if e == nil {
				continue
			}
			last = e.Id
			if seen[e.Id] {
				continue
			}
			seen[e.Id] = true
			ev := e.AgentTeamEventFields
			out = append(out, &ev)
		}
		if !page.HasMore {
			return out, nil, nil
		}
		next := ""
		if page.NextCursor != nil {
			next = *page.NextCursor
		}
		if next == "" {
			return stop(alarmStopCursorStalled, last, "", pages)
		}
		// A cursor the walk has already paged from — the immediate repeat, or
		// a longer A→B→A cycle — can only re-read pages it has read (cli#2349:
		// the old check caught only the immediate repeat and paged a cycle to
		// the page bound). Its cursor is NOT offered as a resume point: the
		// walk just proved it does not progress (cli#2349 BLIND P2).
		if cursors[next] {
			return stop(alarmStopCursorStalled, last, "", pages)
		}
		if pages >= alarmPageLimit {
			return stop(alarmStopPageLimit, last, next, pages)
		}
		cursors[next] = true
		before = &next
	}
}

func renderTeamAlarms(w io.Writer, dto teamAlarmsDTO, all bool) error {
	headers := []string{"ALARM", "AGE", "TYPE", "ACK", "TASK", "STATUS", "TITLE", "ASSIGNEE", "ROSTER"}
	if all {
		headers = append(headers, "ACKED", "IDLE")
	}
	t := output.NewTable(w, headers...)
	for _, a := range dto.Alarms {
		ack := "open"
		if a.AcknowledgedAt != nil {
			ack = "✓"
			if a.AcknowledgedBy != nil {
				ack += " " + partyCell(a.AcknowledgedBy)
			}
		}
		assignee := "—"
		if a.Assignee != nil {
			assignee = partyCell(a.Assignee)
		}
		roster := "—"
		if a.AssigneeRoster != nil {
			roster = a.AssigneeRoster.State
			if a.AssigneeRoster.CheckStatus != nil {
				roster += " · " + channelCheckLabel(a.AssigneeRoster.CheckStatus)
			}
		}
		cells := []string{output.SafeCell(a.ID), idleCell(a.AgeSeconds), output.SafeCell(a.Type), output.SafeCell(ack),
			taskRef(a.Task.Handle, output.SafeCell(a.Task.ID)), output.SafeCell(a.Task.Status), output.SafeCell(a.Task.Title),
			output.SafeCell(assignee), output.SafeCell(roster)}
		if all {
			acked, idle := "—", "—"
			if a.TaskAcknowledgedAlarms != nil {
				acked = fmt.Sprint(*a.TaskAcknowledgedAlarms)
			}
			if a.TaskActivityAgeSeconds != nil {
				idle = idleCell(*a.TaskActivityAgeSeconds)
			}
			cells = append(cells, acked, idle)
		}
		t.Row(cells...)
	}
	return t.Flush()
}
