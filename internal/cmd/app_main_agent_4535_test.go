package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4535: `app agent set-main` wraps setAppMainAgent(agentRef, appRef): the App's main Agent. The server judges the
// caller (as installAgentIntoApp), so the CLI sends the refs and gates nothing.

const mainAgentApp4535 = `{"id":"app1","urn":"hrn:app:acme.com:eng-team","name":"Eng Team","mainAgent":{"id":"agt1","urn":"hrn:agent:acme.com:iris","name":"Iris"}}`

func runSetMain4535(t *testing.T, responses map[string]string, args ...string) (string, map[string]json.RawMessage, error) {
	t.Helper()
	gql, captured := captureGraphQL(t, responses)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"app", "agent", "set-main"}, args...), "--server", gql.URL))
	err := root.Execute()
	return out.String(), captured, err
}

func TestAppAgentSetMainSendsTheRefsUnswapped4535(t *testing.T) {
	_, captured, err := runSetMain4535(t, map[string]string{
		"SetAppMainAgent": `{"data":{"setAppMainAgent":` + mainAgentApp4535 + `}}`,
	}, "hrn:app:acme.com:eng-team", "hrn:agent:acme.com:iris")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var vars map[string]any
	if err := json.Unmarshal(captured["SetAppMainAgent"], &vars); err != nil {
		t.Fatalf("vars: %v", err)
	}
	// The App ref takes the canonical form every app command sends (cmdutil.CanonicalAppRef, as app agent add); the
	// Agent ref goes as given, and neither lands in the other's variable (the issue text lists the arguments reversed).
	if vars["appRef"] != "ama:app:acme.com:eng-team" || vars["agentRef"] != "hrn:agent:acme.com:iris" {
		t.Errorf("refs wrong or swapped: %v", vars)
	}
}

func TestAppAgentSetMainJSONShape4535(t *testing.T) {
	out, _, err := runSetMain4535(t, map[string]string{
		"SetAppMainAgent": `{"data":{"setAppMainAgent":` + mainAgentApp4535 + `}}`,
	}, "hrn:app:acme.com:eng-team", "hrn:agent:acme.com:iris", "--json")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := map[string]any{"appId": "app1", "appUrn": "hrn:app:acme.com:eng-team", "appName": "Eng Team",
		"mainAgentId": "agt1", "mainAgentUrn": "hrn:agent:acme.com:iris", "mainAgentName": "Iris"}
	if len(got) != len(want) {
		t.Errorf("keys = %v, want exactly %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

// A caller who may not read the Agent gets the App back with mainAgent withheld: the keys are null, never absent.
func TestAppAgentSetMainWithheldAgentIsNull4535(t *testing.T) {
	out, _, err := runSetMain4535(t, map[string]string{
		"SetAppMainAgent": `{"data":{"setAppMainAgent":{"id":"app1","urn":"hrn:app:acme.com:eng-team","name":"Eng Team","mainAgent":null}}}`,
	}, "hrn:app:acme.com:eng-team", "hrn:agent:acme.com:iris", "--json")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v", err)
	}
	for _, k := range []string{"mainAgentId", "mainAgentUrn", "mainAgentName"} {
		if v, ok := got[k]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want an explicit null", k, v, ok)
		}
	}
}

func TestAppAgentSetMainTextNamesBoth4535(t *testing.T) {
	out, _, err := runSetMain4535(t, map[string]string{
		"SetAppMainAgent": `{"data":{"setAppMainAgent":` + mainAgentApp4535 + `}}`,
	}, "hrn:app:acme.com:eng-team", "hrn:agent:acme.com:iris")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	for _, s := range []string{"main Agent of hrn:app:acme.com:eng-team is now hrn:agent:acme.com:iris (Iris)"} {
		if !strings.Contains(out, s) {
			t.Errorf("text output lacks %q:\n%s", s, out)
		}
	}
}

// The server's refusals keep their exit codes: not installed is a usage error (2), a caller who may not install is 8,
// an uninstalled App a conflict (5).
func TestAppAgentSetMainRefusalsKeepTheirExitCodes4535(t *testing.T) {
	for _, c := range []struct {
		code string
		want int
	}{{"AGENT_NOT_INSTALLED", exitcode.Usage}, {"FORBIDDEN", exitcode.Forbidden}, {"NOT_FOUND", exitcode.NotFound}, {"APP_UNINSTALLED", exitcode.Conflict}} {
		_, _, err := runSetMain4535(t, map[string]string{
			"SetAppMainAgent": `{"data":null,"errors":[{"message":"refused","extensions":{"code":"` + c.code + `"}}]}`,
		}, "hrn:app:acme.com:eng-team", "hrn:agent:acme.com:iris")
		if err == nil {
			t.Fatalf("%s: no error", c.code)
		}
		if got := exitCodeFor(err); got != c.want {
			t.Errorf("%s: exit %d (%v), want %d", c.code, got, err, c.want)
		}
	}
}

func TestAppAgentSetMainEmptyRefsAreUsage4535(t *testing.T) {
	for _, args := range [][]string{{"hrn:app:acme.com:eng-team", "  "}, {"  ", "hrn:agent:acme.com:iris"}, {"hrn:app:acme.com:eng-team"}} {
		_, captured, err := runSetMain4535(t, map[string]string{}, args...)
		if code := exitCodeFor(err); code != exitcode.Usage {
			t.Errorf("%q: exit %d (%v), want %d", args, code, err, exitcode.Usage)
		}
		if _, sent := captured["SetAppMainAgent"]; sent {
			t.Errorf("%q: a request was sent", args)
		}
	}
}

func TestAppAgentSetMainHelpStatesTheContract4535(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"app", "agent", "set-main", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	h := strings.Join(strings.Fields(out.String()), " ")
	for _, s := range []string{"installed in the App", "no successor", "exit 8", "exit 2", "as a conflict (exit 5)", "cannot be found or read is not found (exit 4)", "at most one", "not taken from --app", "is now <agent urn> (<name>)", "always present"} {
		if !strings.Contains(h, s) {
			t.Errorf("help lacks %q:\n%s", s, out.String())
		}
	}
}

// The idempotence the help promises is the server's; the CLI must not block a second call: the same refs twice both succeed
// and send the same variables. A withheld Agent prints the ref given, not a blank.
func TestAppAgentSetMainTwiceAndWithheldText4535(t *testing.T) {
	resp := map[string]string{"SetAppMainAgent": `{"data":{"setAppMainAgent":{"id":"app1","urn":"hrn:app:acme.com:eng-team","name":"Eng Team","mainAgent":null}}}`}
	var sent []string
	for i := 0; i < 2; i++ {
		out, captured, err := runSetMain4535(t, resp, "hrn:app:acme.com:eng-team", "hrn:agent:acme.com:iris")
		if err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
		sent = append(sent, string(captured["SetAppMainAgent"]))
		if !strings.Contains(out, "hrn:agent:acme.com:iris") || !strings.Contains(out, "withholds") {
			t.Errorf("withheld text = %q, want the ref given and the withholding named", out)
		}
	}
	if sent[0] != sent[1] {
		t.Errorf("the same refs sent different variables: %s / %s", sent[0], sent[1])
	}
}
