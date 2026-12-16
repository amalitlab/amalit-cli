package cmd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#3962 over hadron-server#6309: `team usage owner set|clear` call
// setAccountOwner. Through the real command with a stub server.

func ownerLogin3962(expiry, worker, user string) string {
	q := func(s string) string {
		if s == "" {
			return "null"
		}
		return `"` + s + `"`
	}
	return `{"data":{"setAccountOwner":{"label":"team-main","host":"orca1","family":"claude","loginExpiresAt":` + q(expiry) +
		`,"ownerWorkerId":` + q(worker) + `,"ownerUserId":` + q(user) + `,"warned24At":null,"warned6At":null}}}`
}

func runOwner3962(t *testing.T, answer string, argv ...string) (*[]attnCall, string, string, error) {
	t.Helper()
	writeTeamBinding(t)
	// The receipt names the App; a null answer leaves the ref as given.
	srv, calls := attnServer(t, map[string]string{"SetAccountOwner": answer, "TeamAppIdentity": `{"data":{"app":null}}`})
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "--app", "acme.com:eng", "team", "usage", "owner"}, argv...))
	err := root.Execute()
	return calls, out.String(), f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

var account3962 = []string{"team-main", "--host", "orca1", "--family", "claude"}

func args3962(verb string, extra ...string) []string {
	return append(append([]string{verb}, account3962...), extra...)
}

func TestUsageOwner3962SendsExactInput(t *testing.T) {
	base := func(extra map[string]any) map[string]any {
		m := map[string]any{"appRef": "hrn:app:acme.com:eng", "label": "team-main", "host": "orca1", "family": "claude"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for name, tc := range map[string]struct {
		argv []string
		want map[string]any
	}{
		"set worker": {args3962("set", "--worker", "Jessie"), base(map[string]any{"ownerWorkerRef": "Jessie"})},
		"set user":   {args3962("set", "--user", "hrn:user:holger"), base(map[string]any{"ownerUserRef": "hrn:user:holger"})},
		"clear":      {args3962("clear"), base(nil)},
	} {
		t.Run(name, func(t *testing.T) {
			calls, _, _, err := runOwner3962(t, ownerLogin3962("", "", ""), tc.argv...)
			if err != nil {
				t.Fatal(err)
			}
			// The write is first; the text receipt then reads the App's name.
			if len(*calls) == 0 || (*calls)[0].Op != "SetAccountOwner" {
				t.Fatalf("calls %+v", *calls)
			}
			if got := (*calls)[0].Vars["input"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("input = %#v\nwant %#v", got, tc.want)
			}
		})
	}
}

func TestUsageOwner3962RefusesBeforeAnyRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		argv []string
		says string
	}{
		"both owners":        {args3962("set", "--worker", "Jessie", "--user", "u1"), "not both"},
		"no owner":           {args3962("set"), "owner clear"},
		"blank worker":       {args3962("set", "--worker", " "), "--worker is blank"},
		"blank user":         {args3962("set", "--user", ""), "--user is blank"},
		"blank plus owner":   {args3962("set", "--worker", "Jessie", "--user", ""), "not both"},
		"no host":            {[]string{"set", "team-main", "--family", "claude", "--worker", "Jessie"}, "--host is required"},
		"no family":          {[]string{"clear", "team-main", "--host", "orca1"}, "--family is required"},
		"blank label":        {[]string{"clear", " ", "--host", "orca1", "--family", "claude"}, "<label> is blank"},
		"instruction set":    {args3962("set", "--worker", "Jessie", "--instruction", "1"), "unknown flag"},
		"instruction clear":  {args3962("clear", "--instruction", "1"), "unknown flag"},
		"clear takes no ref": {args3962("clear", "--worker", "Jessie"), "unknown flag"},
	} {
		t.Run(name, func(t *testing.T) {
			calls, _, _, err := runOwner3962(t, ownerLogin3962("", "", ""), tc.argv...)
			if err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("err = %v, want %q", err, tc.says)
			}
			if got := exitCodeFor(err); got != exitcode.Usage {
				t.Fatalf("exit %d, want %d", got, exitcode.Usage)
			}
			if len(*calls) != 0 {
				t.Fatalf("a request was made: %+v", *calls)
			}
		})
	}
}

func TestUsageOwner3962Refusals(t *testing.T) {
	for code, want := range map[string]int{
		"HOST_ASSIGNMENT_NOT_PERMITTED": exitcode.Forbidden,
		"APP_NOT_FOUND":                 exitcode.NotFound,
		"WORKER_NOT_FOUND":              exitcode.NotFound,
		"USER_NOT_FOUND":                exitcode.NotFound,
		"BAD_USER_INPUT":                exitcode.Usage,
		"ACCOUNT_LOGIN_LIMIT_REACHED":   exitcode.Conflict,
	} {
		// The server's message does not name its code; the CLI must (QA F1).
		for _, mode := range []string{"text", "json"} {
			t.Run(code+" "+mode, func(t *testing.T) {
				answer := `{"data":null,"errors":[{"message":"refused.","path":["setAccountOwner"],"extensions":{"code":"` + code + `"}}]}`
				writeTeamBinding(t)
				srv, _ := attnServer(t, map[string]string{"SetAccountOwner": answer})
				setTeamBindingServer(t, srv.URL)
				f, out := testFactory(t)
				argv := append([]string{"--server", srv.URL, "--app", "acme.com:eng", "team", "usage", "owner"}, args3962("clear")...)
				if mode == "json" {
					argv = append(argv, "--json")
				}
				root := NewRootCmd(f)
				root.SetArgs(argv)
				err := root.Execute()
				if err == nil {
					t.Fatal("no error")
				}
				if got := renderError(f, err); got != want {
					t.Fatalf("exit %d, want %d", got, want)
				}
				rendered := out.String() + f.IOStreams.ErrOut.(*strings.Builder).String()
				says := code + ": refused."
				if mode == "json" {
					says = `"serverCode": "` + code + `"`
				} else if out.String() != "" {
					t.Fatalf("stdout on a refusal: %q", out.String())
				}
				if !strings.Contains(rendered, says) {
					t.Fatalf("output lacks %q:\n%s", says, rendered)
				}
			})
		}
	}
}

const noExpiry3962 = "No expiry has been reported for this login"

func TestUsageOwner3962Output(t *testing.T) {
	t.Run("worker owner, no expiry", func(t *testing.T) {
		_, out, _, err := runOwner3962(t, ownerLogin3962("", "w-1", ""), args3962("set", "--worker", "Jessie")...)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"app: hrn:app:acme.com:eng (from --app)", "team-main", "orca1", "claude", "worker w-1", noExpiry3962, "check the label, host and family"} {
			if !strings.Contains(out, want) {
				t.Errorf("output lacks %q:\n%s", want, out)
			}
		}
	})
	t.Run("person owner, known expiry", func(t *testing.T) {
		_, out, errOut, err := runOwner3962(t, ownerLogin3962("2027-01-02T03:04:05Z", "", "u-1"), args3962("set", "--user", "u-1")...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "person u-1") || !strings.Contains(out, "2027-01-02T03:04:05Z") {
			t.Errorf("output:\n%s", out)
		}
		if strings.Contains(out+errOut, noExpiry3962) {
			t.Errorf("no-expiry line with a known expiry:\n%s%s", out, errOut)
		}
	})
	t.Run("cleared", func(t *testing.T) {
		_, out, _, err := runOwner3962(t, ownerLogin3962("2027-01-02T03:04:05Z", "", ""), args3962("clear")...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "owner: none") {
			t.Errorf("output:\n%s", out)
		}
	})
	t.Run("json", func(t *testing.T) {
		_, out, errOut, err := runOwner3962(t, ownerLogin3962("", "w-1", ""), args3962("set", "--worker", "Jessie", "--json")...)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v in %q", err, out)
		}
		want := map[string]any{"label": "team-main", "host": "orca1", "family": "claude", "loginExpiresAt": nil,
			"ownerWorkerId": "w-1", "ownerUserId": nil, "warned24At": nil, "warned6At": nil}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("json = %#v", got)
		}
		if !strings.Contains(errOut, noExpiry3962) {
			t.Errorf("stderr lacks the no-expiry line: %q", errOut)
		}
	})
}
