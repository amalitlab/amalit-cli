package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#3912: `app update --team-dark-window-seconds` sets the App's dark-team
// window. The value goes in its own document, so every other `app update`
// stays valid on a server without the argument; the server alone rules on the
// range and on who may set it.

const darkWindowOK3912 = `{"data":{"updateApp":{"id":"capp1","urn":"hrn:app:acme.com:support","name":"Support","sessionTimeoutSeconds":3600}}}`

func runDarkWindow3912(t *testing.T, responses map[string]string, args ...string) (map[string]json.RawMessage, string, string, error) {
	t.Helper()
	gql, captured := captureGraphQL(t, responses)
	f, out := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"app", "update", appRef1058}, args...), "--server", gql.URL))
	err := root.Execute()
	return captured, out.String(), errOut.String(), err
}

func TestAppUpdateDarkWindowSendsOnlyTheWindow3912(t *testing.T) {
	// The range is the server's to rule on: an outside value is sent as given.
	for _, v := range []string{"900", "599", "86401", "0", "-1"} {
		captured, out, _, err := runDarkWindow3912(t, map[string]string{"SetAppTeamDarkWindow": darkWindowOK3912},
			"--team-dark-window-seconds="+v, "--yes", "--json")
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if len(captured) != 1 {
			t.Fatalf("%s: requests = %v, want only SetAppTeamDarkWindow", v, captured)
		}
		var vars map[string]json.RawMessage
		if e := json.Unmarshal(captured["SetAppTeamDarkWindow"], &vars); e != nil {
			t.Fatal(e)
		}
		if got := keys1058(vars); got != "ref,teamDarkWindowSeconds" || string(vars["teamDarkWindowSeconds"]) != v {
			t.Errorf("%s: variables = %s", v, captured["SetAppTeamDarkWindow"])
		}
		var dto struct {
			ID, Status string
			Changed    []string
		}
		if e := json.Unmarshal([]byte(out), &dto); e != nil {
			t.Fatalf("%v: %q", e, out)
		}
		if dto.ID != "capp1" || dto.Status != "updated" || strings.Join(dto.Changed, ",") != "teamDarkWindowSeconds" {
			t.Errorf("%s: json = %+v", v, dto)
		}
	}
}

func TestAppUpdateWithoutDarkWindowNeverNamesIt3912(t *testing.T) {
	captured, _, _, err := runDarkWindow3912(t, map[string]string{"UpdateApp": appUpdateOK1058}, "--name", "Desk", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := captured["SetAppTeamDarkWindow"]; ok || strings.Contains(string(captured["UpdateApp"]), "teamDark") {
		t.Errorf("requests = %v", captured)
	}
}

func TestAppUpdateDarkWindowRefusalPassesThrough3912(t *testing.T) {
	const msg = "teamDarkWindowSeconds must be between 600 and 86400"
	captured, out, _, err := runDarkWindow3912(t, map[string]string{
		"SetAppTeamDarkWindow": `{"errors":[{"message":"` + msg + `","extensions":{"code":"BAD_USER_INPUT"}}]}`,
		"UpdateApp":            appUpdateOK1058,
	}, "--team-dark-window-seconds", "5", "--name", "Desk", "--yes")
	if err == nil || !strings.Contains(err.Error(), msg) || exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("err = %v", err)
	}
	if _, sent := captured["UpdateApp"]; sent || strings.Contains(out, "Updated") {
		t.Errorf("a refused window must leave the rest unsent: %v %q", captured, out)
	}
}

// A later failure says what was already written.
func TestAppUpdateDarkWindowThenLaterFailureSaysSo3912(t *testing.T) {
	_, _, errOut, err := runDarkWindow3912(t, map[string]string{
		"SetAppTeamDarkWindow": darkWindowOK3912,
		"UpdateApp":            `{"errors":[{"message":"no","extensions":{"code":"BAD_USER_INPUT"}}]}`,
	}, "--team-dark-window-seconds", "900", "--name", "Desk", "--yes")
	if err == nil {
		t.Fatal("want the later refusal")
	}
	if !strings.Contains(errOut, "the dark-team window was already written") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestAppUpdateDarkWindowHelpNamesRangeAndDefault3912(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(out)
	root.SetArgs([]string{"app", "update", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := out.String()
	for _, want := range []string{"--team-dark-window-seconds", "600", "86400", "1800"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}

// `team dark` shows whatever window the server answers for the App.
func TestTeamDarkShowsThePerAppWindow3912(t *testing.T) {
	health := strings.Replace(darkHealth3093(false, "", "[]"), `"windowSeconds":1800`, `"windowSeconds":3600`, 1)
	gql, _ := captureGraphQL(t, darkResponses3093(health))
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "dark", "--app", darkApp3093, "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "window: 3600s") {
		t.Errorf("out = %q", out.String())
	}
}
