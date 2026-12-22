package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4357 (server #7038/#7905): `team roster` shows TeamRoster.people — each person's open tasks with their age —
// in the text view and in --json, marks a former member, says out loud when people or a person's tasks were cut, and
// tolerates a server that has no such field (older) and an empty list.

func taskJSON4357(id, handle, title, status string, blocked bool, age int) string {
	return `{"id":"` + id + `","handle":` + handle + `,"title":"` + title + `","status":"` + status + `","blocked":` + map[bool]string{true: "true", false: "false"}[blocked] +
		`,"ageSeconds":` + itoa4357(age) + `,"since":"2026-12-20T10:00:00Z"}`
}

func itoa4357(n int) string { b, _ := json.Marshal(n); return string(b) }

func personJSON4357(userID, handle, name string, former bool, open int, truncated bool, tasks ...string) string {
	return `{"userId":"` + userID + `","handle":` + handle + `,"name":` + name + `,"formerMember":` + map[bool]string{true: "true", false: "false"}[former] +
		`,"openTaskCount":` + itoa4357(open) + `,"tasksTruncated":` + map[bool]string{true: "true", false: "false"}[truncated] + `,"tasks":[` + strings.Join(tasks, ",") + `]}`
}

func peopleResponses4357(peopleJSON string, total string, truncated bool) map[string]string {
	r := rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null"))
	r["TeamRosterPeople"] = `{"data":{"teamRoster":{"people":[` + peopleJSON + `],"peopleTotal":` + total + `,"peopleTruncated":` + map[bool]string{true: "true", false: "false"}[truncated] + `}}}`
	return r
}

func TestTeamRosterShowsPeopleWithTaskAges4357(t *testing.T) {
	people := personJSON4357("u1", `"holger"`, `"Holger S"`, false, 2, false,
		taskJSON4357("t1", `"AT3.405.16"`, "Fix the gate", "STARTED", false, 3*86400+4*3600),
		taskJSON4357("t2", `"AT3.405.17"`, "Review the plan", "PENDING", true, 90)) + "," +
		personJSON4357("u2", `"joan"`, "null", true, 1, false,
			taskJSON4357("t3", "null", "Hand over", "PENDING", false, 7200))
	_, out, err := runTeamTask(t, peopleResponses4357(people, "2", false), "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	line := func(marker string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, marker) {
				return l
			}
		}
		t.Fatalf("no line with %q:\n%s", marker, out)
		return ""
	}
	for marker, wants := range map[string][]string{
		"AT3.405.16": {"STARTED", "3d4h", "Fix the gate"},
		"AT3.405.17": {"PENDING", "1m", "blocked", "Review the plan"},
		"Hand over":  {"2h", "PENDING"},
		"@joan":      {"(former member)"},
		"Holger S":   {"2 open"},
	} {
		l := line(marker)
		for _, w := range wants {
			if !strings.Contains(l, w) {
				t.Errorf("the line of %q lacks %q: %q", marker, w, l)
			}
		}
	}
	if strings.Contains(line("AT3.405.17"), "<1m") || strings.Contains(line("AT3.405.16"), "blocked") || strings.Contains(line("Holger S"), "(former member)") {
		t.Errorf("a mark or an age is on the wrong line:\n%s", out)
	}
	if !strings.Contains(out, "PEOPLE") {
		t.Errorf("no PEOPLE section:\n%s", out)
	}
	if strings.Contains(out, "truncated") || strings.Contains(out, "showing") {
		t.Errorf("nothing was cut, so nothing says so:\n%s", out)
	}
	// The workers table is unchanged.
	if !strings.Contains(out, "WORKER") || !strings.Contains(out, "free for work by tier") {
		t.Errorf("worker rows must be as before:\n%s", out)
	}
}

func TestTeamRosterPeopleTruncationIsSaidNeverSilent4357(t *testing.T) {
	people := personJSON4357("u1", `"holger"`, `"Holger S"`, false, 37, true,
		taskJSON4357("t1", `"AT3.1"`, "Oldest", "STARTED", false, 100000))
	_, out, err := runTeamTask(t, peopleResponses4357(people, "73", true), "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"showing 1 of 73 people", "showing 1 of 37 tasks"} {
		if !strings.Contains(out, want) {
			t.Errorf("text missing %q:\n%s", want, out)
		}
	}
}

func TestTeamRosterJSONCarriesPeople4357(t *testing.T) {
	people := personJSON4357("u1", `"holger"`, `"Holger S"`, true, 1, false,
		taskJSON4357("t1", `"AT3.405.16"`, "Fix the gate", "STARTED", true, 600))
	_, out, err := runTeamTask(t, peopleResponses4357(people, "9", true), "team", "roster", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Workers []json.RawMessage `json:"workers"`
		People  []struct {
			UserID         string  `json:"userId"`
			Handle         *string `json:"handle"`
			Name           *string `json:"name"`
			FormerMember   bool    `json:"formerMember"`
			OpenTaskCount  int     `json:"openTaskCount"`
			TasksTruncated bool    `json:"tasksTruncated"`
			Tasks          []struct {
				ID         string  `json:"id"`
				Handle     *string `json:"handle"`
				Title      string  `json:"title"`
				Status     string  `json:"status"`
				Blocked    bool    `json:"blocked"`
				AgeSeconds int     `json:"ageSeconds"`
				Since      string  `json:"since"`
			} `json:"tasks"`
		} `json:"people"`
		PeopleTotal     *int `json:"peopleTotal"`
		PeopleTruncated bool `json:"peopleTruncated"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	if len(got.Workers) != 1 || len(got.People) != 1 {
		t.Fatalf("workers and people both present: %s", out)
	}
	p := got.People[0]
	if p.UserID != "u1" || p.Handle == nil || *p.Handle != "holger" || p.Name == nil || *p.Name != "Holger S" || !p.FormerMember || p.OpenTaskCount != 1 || p.TasksTruncated {
		t.Errorf("person: %+v", p)
	}
	if len(p.Tasks) != 1 || p.Tasks[0].ID != "t1" || p.Tasks[0].Status != "STARTED" || !p.Tasks[0].Blocked || p.Tasks[0].AgeSeconds != 600 || p.Tasks[0].Since == "" || *p.Tasks[0].Handle != "AT3.405.16" {
		t.Errorf("task: %+v", p.Tasks)
	}
	if got.PeopleTotal == nil || *got.PeopleTotal != 9 || !got.PeopleTruncated {
		t.Errorf("total/truncated: %v %v", got.PeopleTotal, got.PeopleTruncated)
	}
}

func TestTeamRosterEmptyPeopleListIsAnAnswer4357(t *testing.T) {
	resp := peopleResponses4357("", "0", false)
	_, out, err := runTeamTask(t, resp, "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "PEOPLE") || !strings.Contains(out, "no one holds an open task") {
		t.Errorf("an empty list says so:\n%s", out)
	}
	_, js, err := runTeamTask(t, resp, "team", "roster", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(js, `"people": []`) {
		t.Errorf("an empty list is [], not null:\n%s", js)
	}
}

// A reader who may not read the App's tasks gets people [] and peopleTotal null: the CLI must not turn that into a count.
func TestTeamRosterNullPeopleTotalStaysNull4357(t *testing.T) {
	_, js, err := runTeamTask(t, peopleResponses4357("", "null", false), "team", "roster", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(js, `"peopleTotal": null`) {
		t.Errorf("peopleTotal must stay null:\n%s", js)
	}
	// The text says each of the two empty answers by its own words (BLIND P3): 0 is "no one", null is "not shown".
	_, hidden, err := runTeamTask(t, peopleResponses4357("", "null", false), "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hidden, "no one holds") || !strings.Contains(hidden, "you may not read this App's tasks") {
		t.Errorf("a null total (a reader who may not read the tasks) must not read as nobody:\n%s", hidden)
	}
	_, none, err := runTeamTask(t, peopleResponses4357("", "0", false), "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(none, "no one holds an open task") || strings.Contains(none, "may not read") {
		t.Errorf("a total of 0 is nobody, not a reader without the right:\n%s", none)
	}
}

// An older server rejects the unknown field with a validation error: the workers still show; people are marked as not served, not as empty.
func TestTeamRosterOnAnOlderServerStillShowsWorkers4357(t *testing.T) {
	r := rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null"))
	r["TeamRosterPeople"] = `{"errors":[{"message":"Cannot query field \"people\" on type \"TeamRoster\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"peopleTotal\" on type \"TeamRoster\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"peopleTruncated\" on type \"TeamRoster\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, out, err := runTeamTask(t, r, "team", "roster")
	if err != nil {
		t.Fatalf("an older server must not fail the roster: %v", err)
	}
	if !strings.Contains(out, "Ann") || !strings.Contains(out, "this server is older and does not serve people") {
		t.Errorf("workers shown, people marked not served:\n%s", out)
	}
	if strings.Contains(out, "no one holds an open task") {
		t.Errorf("not served must not read as empty:\n%s", out)
	}
	_, js, err := runTeamTask(t, r, "team", "roster", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(js, `"people": null`) || !strings.Contains(js, `"workers"`) {
		t.Errorf("--json: workers present, people null:\n%s", js)
	}
}

// Only the unknown-field rejection is tolerated: a refusal, a resolver error or a transport failure on the people read fails the command.
func TestTeamRosterPeopleFailureOtherThanSkewIsLoud4357(t *testing.T) {
	for name, resp := range map[string]string{
		"forbidden":   gqlErrorJSON("FORBIDDEN"),
		"mixed":       `{"errors":[{"message":"Cannot query field \"people\" on type \"TeamRoster\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`,
		"other field": `{"errors":[{"message":"Cannot query field \"somethingElse\" on type \"TeamRoster\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
	} {
		r := rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null"))
		r["TeamRosterPeople"] = resp
		_, out, err := runTeamTask(t, r, "team", "roster")
		if err == nil || exitOf(err) == exitcode.OK {
			t.Errorf("%s: must fail, got out:\n%s", name, out)
		}
	}
}

// Names and titles are server text: control characters never reach the terminal.
func TestTeamRosterPeopleTextIsNeutralised4357(t *testing.T) {
	people := personJSON4357("u1", `"holger"`, `"Ho\u001b[31mlger"`, false, 1, false,
		taskJSON4357("t1", `"AT3.1"`, `Fix\u001b[2J it`, "STARTED", false, 10))
	_, out, err := runTeamTask(t, peopleResponses4357(people, "1", false), "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("escape reached the terminal: %q", out)
	}
}
