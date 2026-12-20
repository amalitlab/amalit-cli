package cmd

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#3894 (hadron-server#6500, #6113): `team worker load <worker>` prints the
// teamWorkerLoad preview. Delta 1 (the server's code on a refusal) and delta 4 (the word "room",
// the session-ending line, whose Agent's numbers these are) are the acceptance here.

const workerLoad3894 = `{"data":{"teamWorkerLoad":{"appId":"capp1","workerId":"wrk1","asOf":"2026-12-19T18:00:00Z","load":1.25,"openTaskCount":2,
 "openTaskLimit":1,"waitingTaskWeight":0.25,"holdsSessionEndingTask":%s,"hasRoom":%s,"tasks":[
 {"taskId":"t1","handle":"AT0.1","status":"STARTED","weight":1,"reason":"started: no open child"},
 {"taskId":"t2","handle":null,"status":"STARTED","weight":0.25,"reason":"waiting: 2 open children"}]}}}`

func workerLoadResp3894(ending, room string) map[string]string {
	return map[string]string{"TeamWorkerLoad": strings.Replace(strings.Replace(workerLoad3894, "%s", ending, 1), "%s", room, 1)}
}

func TestTeamWorkerLoadPrintsTheLoadAndCallsHasRoomRoom3894(t *testing.T) {
	calls, out, err := runTeamTask(t, workerLoadResp3894("false", "false"), "team", "worker", "load", "Iris")
	if err != nil {
		t.Fatal(err)
	}
	c := findCall(t, calls, "TeamWorkerLoad")
	if c.Vars["workerRef"] != "Iris" || c.Vars["appRef"] == "" {
		t.Fatalf("the worker as typed and the App go to the server: %s", c.RawVars)
	}
	for _, want := range []string{"load 1.25 of 1", "worker wrk1", "open tasks 2", "waiting-task weight 0.25", "room: no", "does not promise a match",
		"AT0.1", "started: no open child", "waiting: 2 open children", "0.25"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"free for work", "hasRoom", "ends its session"} {
		if strings.Contains(out, banned) {
			t.Errorf("output must not say %q:\n%s", banned, out)
		}
	}
	// A task without a handle is named by its id, never left blank.
	if !strings.Contains(out, "t2") {
		t.Errorf("a task with no handle prints its id:\n%s", out)
	}
}

func TestTeamWorkerLoadSaysWhenASessionEndingTaskIsHeld3894(t *testing.T) {
	_, out, err := runTeamTask(t, workerLoadResp3894("true", "false"), "team", "worker", "load", "Iris")
	if err != nil || !strings.Contains(out, "holds a task that ends its session") {
		t.Fatalf("holdsSessionEndingTask true must be printed: %v\n%s", err, out)
	}
	_, out, err = runTeamTask(t, workerLoadResp3894("false", "true"), "team", "worker", "load", "Iris")
	if err != nil || strings.Contains(out, "ends its session") || !strings.Contains(out, "room: yes") {
		t.Fatalf("false prints no such line, and room says yes: %v\n%s", err, out)
	}
}

func TestTeamWorkerLoadJSONIsTheServersFields3894(t *testing.T) {
	_, out, err := runTeamTask(t, workerLoadResp3894("true", "false"), "team", "worker", "load", "Iris", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"load": 1.25`, `"openTaskCount": 2`, `"openTaskLimit": 1`, `"waitingTaskWeight": 0.25`,
		`"holdsSessionEndingTask": true`, `"hasRoom": false`, `"handle": null`, `"reason": "waiting: 2 open children"`} {
		if !strings.Contains(out, want) {
			t.Errorf("--json lacks %s:\n%s", want, out)
		}
	}
}

// Delta 1. The three refusal codes keep their codes and exits; an unreadable App and a missing one
// are the same code, message and exit.
func TestTeamWorkerLoadRefusalsKeepTheServersCode3894(t *testing.T) {
	for name, tc := range map[string]struct {
		msg, code string
		exit      int
	}{
		"bad input": {"workerRef is empty", "BAD_USER_INPUT", exitcode.Usage},
		"app unreadable or missing (the server answers both alike)": {"App not found.", "APP_NOT_FOUND", exitcode.NotFound},
		"worker not found": {"Worker not found.", "WORKER_NOT_FOUND", exitcode.NotFound},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := runTeamTask(t, map[string]string{"TeamWorkerLoad": `{"errors":[{"message":"` + tc.msg + `","extensions":{"code":"` + tc.code + `"}}]}`},
				"team", "worker", "load", "Iris")
			if err == nil || exitCodeFor(err) != tc.exit {
				t.Fatalf("want exit %d, got %v (%d)", tc.exit, err, exitCodeFor(err))
			}
			var coded interface{ ServerCode() string }
			if !errors.As(err, &coded) || coded.ServerCode() != tc.code {
				t.Fatalf("serverCode must be %s: %v", tc.code, err)
			}
			if !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("the server's message must reach the user: %v", err)
			}
		})
	}
}

// Delta 3. An older server rejects the query as an unknown field: a clear refusal naming the date.
func TestTeamWorkerLoadOnAnOlderServerIsAClearRefusal3894(t *testing.T) {
	_, _, err := runTeamTask(t, map[string]string{"TeamWorkerLoad": `{"errors":[{"message":"Cannot query field \"teamWorkerLoad\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`},
		"team", "worker", "load", "Iris")
	if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), api.WaitingTaskWeightServerFloor) {
		t.Fatalf("want a usage refusal naming the date: %v", err)
	}
}

func TestTeamWorkerLoadHelpSaysRoomPromisesNoMatchAndNamesTheDate3894(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "worker", "load", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := out.String()
	flatHelp := flat(help)
	for _, want := range []string{"Needs server " + api.WaitingTaskWeightServerFloor + " or later", "does NOT promise a match", `not "free for work"`,
		"Agent the worker's open session is bound under", "APP_NOT_FOUND (exit 4)", "WORKER_NOT_FOUND (exit 4)", "ROOM is"} {
		if !strings.Contains(flatHelp, want) {
			t.Errorf("help lacks %q:\n%s", want, help)
		}
	}
	long, _, _ := strings.Cut(help, "\nUsage:")
	for n, l := range strings.Split(long, "\n") {
		if utf8.RuneCountInString(l) > 78 {
			t.Errorf("help line %d is over 78 columns: %q", n+1, l)
		}
	}
}

// A null teamWorkerLoad is an error, never a panic; whole numbers print without decimals.
func TestTeamWorkerLoadNullAndNumberSpelling3894(t *testing.T) {
	_, _, err := runTeamTask(t, map[string]string{"TeamWorkerLoad": `{"data":{"teamWorkerLoad":null}}`}, "team", "worker", "load", "Iris")
	if err == nil || exitCodeFor(err) != exitcode.Error {
		t.Fatalf("a null result is a plain error: %v", err)
	}
	_, out, err := runTeamTask(t, workerLoadResp3894("false", "true"), "team", "worker", "load", "Iris")
	if err != nil || !strings.Contains(out, "AT0.1  STARTED  1  ") || strings.Contains(out, "1.00") {
		t.Fatalf("1 prints as 1: %v\n%s", err, out)
	}
}
