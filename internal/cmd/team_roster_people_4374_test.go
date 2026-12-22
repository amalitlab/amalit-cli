package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4374 (follow-ups of #4370): the people read selects the asOf its ages were counted to, a failed people read says
// it failed and keeps its exit code with the workers already read still shown, and the roster output with people
// populated is pinned as a golden. The not-served older-server line and an empty list stay as they were.

// peopleAt4374 is the people answer with its own asOf spliced in.
func peopleAt4374(asOf, peopleJSON, total string) string {
	return `{"data":{"teamRoster":{"asOf":"` + asOf + `","people":[` + peopleJSON + `],"peopleTotal":` + total + `,"peopleTruncated":false}}}`
}

func TestTeamRosterPeopleQuerySelectsAsOf4374(t *testing.T) {
	r := peopleResponses4357("", "0", false)
	calls, _, err := runTeamTask(t, r, "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range *calls {
		if c.Op == "TeamRosterPeople" && !strings.Contains(c.Query, "asOf") {
			t.Errorf("the people read must select asOf, the moment its ages are counted to:\n%s", c.Query)
		}
	}
}

// Ages are seconds to the people read's own asOf; when that is not the roster's footer the text says which moment they
// are as of, and --json carries it. When the two agree, nothing is added.
func TestTeamRosterPeopleAsOfIsSaidWhenItDiffers4374(t *testing.T) {
	people := personJSON4357("u1", `"holger"`, `"Holger S"`, false, 1, false, taskJSON4357("t1", `"AT3.1"`, "Fix", "STARTED", false, 600))
	r := peopleResponses4357("", "0", false)
	r["TeamRosterPeople"] = peopleAt4374("2026-10-24T01:00:07Z", people, "1")
	_, out, err := runTeamTask(t, r, "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ages as of 2026-10-24T01:00:07Z") {
		t.Errorf("a people read from another moment says so:\n%s", out)
	}
	_, js, err := runTeamTask(t, r, "team", "roster", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(js, `"peopleAsOf": "2026-10-24T01:00:07Z"`) {
		t.Errorf("--json carries peopleAsOf:\n%s", js)
	}
	same := peopleResponses4357("", "0", false)
	same["TeamRosterPeople"] = peopleAt4374("2026-10-24T01:00:00Z", people, "1")
	_, out, err = runTeamTask(t, same, "team", "roster")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "ages as of") {
		t.Errorf("the same moment adds nothing:\n%s", out)
	}
}

// A people read that fails for any reason other than 'this server is older' says that it failed, keeps the exit code of
// the failure, and still shows the worker rows already read. In --json nothing partial is printed: the failure is the
// answer, as for any failed command.
func TestTeamRosterFailedPeopleReadSaysSoAndShowsWorkers4374(t *testing.T) {
	r := rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null"))
	r["TeamRosterPeople"] = gqlErrorJSON("FORBIDDEN")
	_, out, err := runTeamTask(t, r, "team", "roster")
	if err == nil {
		t.Fatal("a failed people read is a failed command")
	}
	if exitOf(err) != exitcode.Forbidden {
		t.Errorf("the exit code of the failure is kept: got %d, want %d", exitOf(err), exitcode.Forbidden)
	}
	if !strings.Contains(err.Error(), "people read failed") {
		t.Errorf("the error names what failed: %v", err)
	}
	if !strings.Contains(out, "Ann") || !strings.Contains(out, "PEOPLE: not read") {
		t.Errorf("the workers already read are shown, and the people line says they were not read:\n%s", out)
	}
	if strings.Contains(out, "does not serve people") || strings.Contains(out, "no one holds") {
		t.Errorf("a failure is not 'not served' and not 'nobody':\n%s", out)
	}
	_, js, err := runTeamTask(t, r, "team", "roster", "--json")
	if err == nil || exitOf(err) != exitcode.Forbidden {
		t.Fatalf("--json: the same failure, the same code: %v", err)
	}
	if strings.TrimSpace(js) != "" {
		t.Errorf("--json prints nothing partial on a failure:\n%s", js)
	}
}

// The older-server line stays the older-server line, and a reader who may not read the App's tasks (an empty list, a
// null total) is not an error.
func TestTeamRosterNotServedAndNoRightStayDistinctFromAFailure4374(t *testing.T) {
	_, out, err := runTeamTask(t, rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null")), "team", "roster")
	if err != nil || !strings.Contains(out, "does not serve people") || strings.Contains(out, "not read") {
		t.Errorf("an older server: no error, the not-served line (%v):\n%s", err, out)
	}
	_, out, err = runTeamTask(t, peopleResponses4357("", "null", false), "team", "roster")
	if err != nil || !strings.Contains(out, "you may not read this App's tasks") {
		t.Errorf("no right to read: no error, said so (%v):\n%s", err, out)
	}
}

// The roster with people populated, text and --json, as a golden (UPDATE_ROSTER_PEOPLE_4374=1 rewrites it). The ages are
// the server's seconds and the as-of values are fixed, so nothing here depends on the clock.
func TestTeamRosterPeopleGolden4374(t *testing.T) {
	people := personJSON4357("u1", `"holger"`, `"Holger S"`, false, 3, true,
		taskJSON4357("t1", `"AT3.405.16"`, "Fix the gate", "STARTED", false, 3*86400+4*3600),
		taskJSON4357("t2", `"AT3.405.17"`, "Review the plan", "PENDING", true, 90)) + "," +
		personJSON4357("u2", `"joan"`, "null", true, 1, false, taskJSON4357("t3", "null", "Hand over", "PENDING", false, 7200))
	r := rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null"))
	r["TeamRosterPeople"] = `{"data":{"teamRoster":{"asOf":"2026-10-24T01:00:05Z","people":[` + people + `],"peopleTotal":9,"peopleTruncated":true}}}`
	for name, args := range map[string][]string{"roster-people.txt": {"team", "roster"}, "roster-people.json": {"team", "roster", "--json"}} {
		_, out, err := runTeamTask(t, r, args...)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join("testdata", "roster-people-4374", name)
		if os.Getenv("UPDATE_ROSTER_PEOPLE_4374") == "1" {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != out {
			t.Errorf("%s changed:\nwant:\n%s\ngot:\n%s", name, want, out)
		}
	}
}

// A people read answered with no roster at all is a failure too, and the text says so (it must not read as "this
// server is older"); the exit code is 1.
func TestTeamRosterPeopleReadWithNoRosterIsAFailure4374(t *testing.T) {
	r := rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null"))
	r["TeamRosterPeople"] = `{"data":{"teamRoster":null}}`
	_, out, err := runTeamTask(t, r, "team", "roster")
	if err == nil || exitOf(err) != exitcode.Error || !strings.Contains(err.Error(), "people read") {
		t.Fatalf("exit 1 naming the people read: %v", err)
	}
	if strings.Contains(out, "does not serve people") || !strings.Contains(out, "PEOPLE: not read") || !strings.Contains(out, "Ann") {
		t.Errorf("a missing roster is not 'older server': the workers, then 'not read':\n%s", out)
	}
}

// The failure keeps its class: the exit code and the server's code, for each class, and the line on stdout is bounded.
func TestTeamRosterFailedPeopleReadKeepsItsClass4374(t *testing.T) {
	for code, want := range map[string]int{"FORBIDDEN": exitcode.Forbidden, "UNAUTHENTICATED": exitcode.AuthRequired, "NOT_FOUND": exitcode.NotFound} {
		r := rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null"))
		r["TeamRosterPeople"] = gqlErrorJSON(code)
		_, _, err := runTeamTask(t, r, "team", "roster")
		if err == nil || exitOf(err) != want {
			t.Errorf("%s: exit %d, want %d (%v)", code, exitOf(err), want, err)
			continue
		}
		var coded interface{ ServerCode() string }
		if !errors.As(err, &coded) || coded.ServerCode() != code {
			t.Errorf("%s: the server's code is kept on the error: %v", code, err)
		}
	}
	long := strings.Repeat("x", 600)
	r := rosterResponses993(rosterRow993("Ann", "AVAILABLE", true, "null", "null"))
	r["TeamRosterPeople"] = `{"errors":[{"message":"` + long + `","extensions":{"code":"FORBIDDEN"}}]}`
	_, out, _ := runTeamTask(t, r, "team", "roster")
	if strings.Contains(out, strings.Repeat("x", 300)) {
		t.Errorf("the failure text on stdout is bounded:\n%s", out)
	}
}

// Two spellings of one instant are one moment: no "ages as of" clause. A different instant, or an empty one, differs
// only when it really does (an empty people asOf adds no blank clause).
func TestTeamRosterPeopleAsOfComparesInstants4374(t *testing.T) {
	people := personJSON4357("u1", `"holger"`, `"Holger S"`, false, 1, false, taskJSON4357("t1", `"AT3.1"`, "Fix", "STARTED", false, 600))
	for name, asOf := range map[string]string{"offset spelling": "2026-10-24T01:00:00+00:00", "fractional zero": "2026-10-24T01:00:00.000Z"} {
		r := peopleResponses4357("", "0", false)
		r["TeamRosterPeople"] = peopleAt4374(asOf, people, "1")
		_, out, err := runTeamTask(t, r, "team", "roster")
		if err != nil || strings.Contains(out, "ages as of") {
			t.Errorf("%s is the footer's instant, nothing added (%v):\n%s", name, err, out)
		}
	}
	r := peopleResponses4357("", "0", false)
	r["TeamRosterPeople"] = peopleAt4374("", people, "1")
	_, out, err := runTeamTask(t, r, "team", "roster")
	if err != nil || strings.Contains(out, "ages as of") {
		t.Errorf("an empty asOf adds no clause (%v):\n%s", err, out)
	}
}
