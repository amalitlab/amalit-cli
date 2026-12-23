package team

// cli#4357 (server #7038 / #7905): the people of the team report. They come from a read of their own, so a server
// before #7905, which rejects the unknown fields, still answers the roster; that one rejection is tolerated and
// nothing else is. The CLI derives nothing: order, ages and cuts are the server's.

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// loadRosterPeople fills dto's people. On a server that does not serve them People stays nil (null in --json), which is
// told apart from [] (no one, or a reader who may not read the App's tasks).
func loadRosterPeople(ctx context.Context, client graphql.Client, appRef string, dto *rosterDTO) error {
	resp, err := gen.TeamRosterPeople(ctx, client, appRef)
	if err != nil {
		if api.RosterPeopleUnsupported(err) {
			return nil
		}
		// Not "this server is older": the read failed. Say so, keep the failure's exit code and server code; the caller
		// still shows the workers it has read (text view).
		mapped := api.MapError(err)
		dto.PeopleError = mapped.Error()
		return api.WithServerCode(exitcode.New(exitcode.FromError(mapped), fmt.Errorf("team roster: the people read failed (the workers were read): %w", mapped)), err)
	}
	if resp == nil || resp.TeamRoster == nil {
		dto.PeopleError = "the server answered the people read with no roster"
		return exitcode.Newf(exitcode.Error, "team roster: the people read failed (the workers were read): %s", dto.PeopleError)
	}
	r := resp.TeamRoster
	dto.People = []rosterPersonDTO{}
	dto.PeopleTotal = r.PeopleTotal
	dto.PeopleTruncated = r.PeopleTruncated
	asOf := r.AsOf
	dto.PeopleAsOf = &asOf
	for _, p := range r.People {
		if p == nil {
			continue
		}
		person := rosterPersonDTO{
			UserID: p.UserId, Handle: p.Handle, Name: p.Name, FormerMember: p.FormerMember,
			OpenTaskCount: p.OpenTaskCount, TasksTruncated: p.TasksTruncated, Tasks: []rosterPersonTaskDTO{},
		}
		for _, t := range p.Tasks {
			if t == nil {
				continue
			}
			person.Tasks = append(person.Tasks, rosterPersonTaskDTO{
				ID: t.Id, Handle: t.Handle, Title: t.Title, Status: string(t.Status), Blocked: t.Blocked, AgeSeconds: t.AgeSeconds, Since: t.Since,
			})
		}
		dto.People = append(dto.People, person)
	}
	return nil
}

// sameInstant reports whether two server timestamps name one moment, however spelled (Z or +00:00, with or without a
// fractional part). Text that is not an RFC 3339 time is compared as written.
func sameInstant(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)
	if errA != nil || errB != nil {
		return a == b
	}
	return ta.Equal(tb)
}

// ageSecondsLabel is a task's age for display: <1m, 12m, 5h, 3d4h, 2d.
func ageSecondsLabel(sec int) string {
	switch {
	case sec < 60:
		return "<1m"
	case sec < 3600:
		return strconv.Itoa(sec/60) + "m"
	case sec < 86400:
		return strconv.Itoa(sec/3600) + "h"
	}
	d, h := sec/86400, sec%86400/3600
	if h == 0 {
		return strconv.Itoa(d) + "d"
	}
	return strconv.Itoa(d) + "d" + strconv.Itoa(h) + "h"
}

func personLabel(p rosterPersonDTO) string {
	handle := ""
	if p.Handle != nil && *p.Handle != "" {
		handle = "@" + *p.Handle
	}
	var label string
	switch {
	case p.Name != nil && *p.Name != "" && handle != "":
		label = *p.Name + " (" + handle + ")"
	case p.Name != nil && *p.Name != "":
		label = *p.Name
	case handle != "":
		label = handle
	default:
		label = p.UserID
	}
	label = output.SafeCell(label)
	if p.FormerMember {
		label += " (former member)"
	}
	return label
}

func renderRosterPeople(w io.Writer, dto rosterDTO) error {
	if dto.PeopleError != "" {
		_, err := fmt.Fprintf(w, "PEOPLE: not read, the people read failed: %s\n", output.SafeCell(dto.PeopleError))
		return err
	}
	if dto.People == nil {
		_, err := fmt.Fprintln(w, "PEOPLE: this server is older and does not serve people; the workers above are unchanged")
		return err
	}
	if len(dto.People) == 0 {
		// A null total is the server saying nothing (a reader who may not read the App's tasks); 0 is an answer.
		if dto.PeopleTotal == nil {
			_, err := fmt.Fprintln(w, "PEOPLE: not shown, you may not read this App's tasks")
			return err
		}
		_, err := fmt.Fprintln(w, "PEOPLE: no one holds an open task")
		return err
	}
	// The ages are counted to the people read's own asOf (cor:agt:050:14); when that is not the footer's, say which.
	header := "PEOPLE (open tasks, oldest first)"
	if dto.PeopleAsOf != nil && *dto.PeopleAsOf != "" && !sameInstant(*dto.PeopleAsOf, dto.AsOf) {
		header = "PEOPLE (open tasks, oldest first; ages as of " + output.SafeCell(*dto.PeopleAsOf) + ")"
	}
	if _, err := fmt.Fprintln(w, header); err != nil {
		return err
	}
	for _, p := range dto.People {
		if _, err := fmt.Fprintf(w, "  %s: %d open\n", personLabel(p), p.OpenTaskCount); err != nil {
			return err
		}
		for _, t := range p.Tasks {
			ref := t.ID
			if t.Handle != nil && *t.Handle != "" {
				ref = *t.Handle
			}
			blocked := ""
			if t.Blocked {
				blocked = "  blocked"
			}
			if _, err := fmt.Fprintf(w, "    %s  %s  %s%s  %s\n", output.SafeCell(ref), output.SafeCell(t.Status), ageSecondsLabel(t.AgeSeconds), blocked, output.SafeCell(t.Title)); err != nil {
				return err
			}
		}
		if p.TasksTruncated {
			if _, err := fmt.Fprintf(w, "    … showing %d of %d tasks (the server lists the oldest)\n", len(p.Tasks), p.OpenTaskCount); err != nil {
				return err
			}
		}
	}
	if dto.PeopleTruncated {
		note := fmt.Sprintf("showing %d people (the server cut the list)", len(dto.People))
		if dto.PeopleTotal != nil {
			note = fmt.Sprintf("showing %d of %d people (the server cut the list; oldest open task first)", len(dto.People), *dto.PeopleTotal)
		}
		if _, err := fmt.Fprintln(w, note); err != nil {
			return err
		}
	}
	return nil
}
