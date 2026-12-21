package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4244 (companion of hadron-server#6406, cor:acl:140:02): the described act.
// `--act-file <path|->` carries the raw words of an `act.described` grant to
// `team grant create` and `team grant request`; the single-grant view prints the
// words whole and says Hadron does not enforce the act. Every answer is a fake.

const notEnforced4244 = "Hadron does not enforce this act"

// described4244 is a grant as the server returns it; act is JSON-encoded here.
func described4244(act string) string {
	b, _ := json.Marshal(map[string]string{"act": act})
	return `{"id":"g1","appId":"capp1","action":"act.described","values":` + string(b) + `,"holderKind":"WORKER","holderId":"wkr1","issuerUserId":null,"requestedByUserId":"u-req","requestedByWorkerId":null,"requestedBySessionId":null,"requestedByAgentId":null,"startsAt":null,"expiresAt":"2026-12-31T00:00:00Z","maxUses":null,"useCount":0,"reason":"why","createdAt":"created","activatedAt":null,"revokedAt":null,"revokedByUserId":null,"holderDepartedAt":null,"allows":false,"state":"PENDING"}`
}

func describedWorker4244(act string) string {
	b, _ := json.Marshal(map[string]string{"act": act})
	return `{"id":"g1","action":"act.described","values":` + string(b) + `,"holderKind":"WORKER","holderId":"wkr1","startsAt":null,"expiresAt":"2026-12-31T00:00:00Z","maxUses":null,"useCount":0,"reason":"why","createdAt":"created","activatedAt":null,"revokedAt":null,"allows":false,"state":"PENDING","requestedByAgentId":null}`
}

// runStdin4244 is runManage1846 with standard input.
func runStdin4244(t *testing.T, responses map[string]string, stdin string, argv ...string) (*[]attnCall, string, string, error) {
	t.Helper()
	srv, calls := attnServer(t, responses)
	f, out := testFactory(t)
	f.IOStreams.In = strings.NewReader(stdin)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, argv...))
	err := root.Execute()
	return calls, out.String(), f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

func actFile4244(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "act.txt")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func createDescribed4244(extra ...string) []string {
	return append([]string{"team", "grant", "create", "--app", "acme.com:eng", "--action", "act.described", "--reason", "need it", "--holder", "worker", "--holder-id", "wkr1", "--expires-at", "2026-12-31T00:00:00Z"}, extra...)
}

func requestDescribed4244(extra ...string) []string {
	return append([]string{"team", "grant", "request", "--action", "act.described", "--reason", "need it", "--holder-id", "wkr1", "--expires-at", "2026-12-31T00:00:00Z"}, extra...)
}

// sentValues4244 returns the `values` the one TeamCreateGrant call carried.
func sentValues4244(t *testing.T, calls *[]attnCall) string {
	t.Helper()
	c := sent1846(t, calls)
	var vars struct {
		Input struct {
			Values json.RawMessage `json:"values"`
		} `json:"input"`
	}
	if err := json.Unmarshal(c.RawVars, &vars); err != nil {
		t.Fatal(err)
	}
	return string(vars.Input.Values)
}

// The words are sent byte for byte: no trimming, a final line feed kept, a
// non-ASCII character and a quote preserved (Done when 1).
func TestDescribedActFileIsSentUnchanged4244(t *testing.T) {
	words := "restart \"the\" worker é\n\nthen stop\n"
	want := `{"act":"restart \"the\" worker é\n\nthen stop\n"}`
	resp := map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + described4244(words) + `}}`}
	t.Run("create from a file", func(t *testing.T) {
		calls, _, _, err := runManage1846(t, resp, createDescribed4244("--act-file", actFile4244(t, words))...)
		if err != nil {
			t.Fatal(err)
		}
		if got := sentValues4244(t, calls); got != want {
			t.Fatalf("values %s, want %s", got, want)
		}
	})
	t.Run("create from standard input", func(t *testing.T) {
		calls, _, _, err := runStdin4244(t, resp, words, createDescribed4244("--act-file", "-")...)
		if err != nil {
			t.Fatal(err)
		}
		if got := sentValues4244(t, calls); got != want {
			t.Fatalf("values %s, want %s", got, want)
		}
	})
	t.Run("request from a file", func(t *testing.T) {
		calls, _, _, err := runManage1846(t, map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + describedWorker4244(words) + `}}`}, requestDescribed4244("--act-file", actFile4244(t, words))...)
		if err != nil {
			t.Fatal(err)
		}
		if got := sentValues4244(t, calls); got != want {
			t.Fatalf("values %s, want %s", got, want)
		}
	})
	t.Run("request from standard input", func(t *testing.T) {
		calls, _, _, err := runStdin4244(t, map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + describedWorker4244(words) + `}}`}, words, requestDescribed4244("--act-file", "-")...)
		if err != nil {
			t.Fatal(err)
		}
		if got := sentValues4244(t, calls); got != want {
			t.Fatalf("values %s, want %s", got, want)
		}
	})
}

// Local refusals send nothing and exit 2 (Ask 1).
func TestDescribedActFileRefusals4244(t *testing.T) {
	ok := actFile4244(t, "words")
	for _, tc := range []struct {
		name  string
		argv  []string
		stdin string
		want  string
	}{
		{"both --values and --act-file", createDescribed4244("--act-file", ok, "--values", `{"act":"x"}`), "", "--values"},
		{"another action", append([]string{"team", "grant", "create", "--app", "acme.com:eng", "--action", "node.read", "--reason", "r", "--holder-id", "wkr1", "--act-file", ok}), "", "act.described"},
		{"request another action", []string{"team", "grant", "request", "--action", "node.read", "--reason", "r", "--holder-id", "wkr1", "--act-file", ok}, "", "act.described"},
		{"invalid UTF-8 file", createDescribed4244("--act-file", actFile4244(t, "ab\xffcd")), "", "UTF-8"},
		{"invalid UTF-8 on stdin", createDescribed4244("--act-file", "-"), "ab\xc3(", "UTF-8"},
		{"a missing file", createDescribed4244("--act-file", filepath.Join(t.TempDir(), "nope")), "", "--act-file"},
		{"neither flag", createDescribed4244(), "", "--act-file"},
		{"empty flag", createDescribed4244("--act-file", ""), "", "--act-file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, out, _, err := runStdin4244(t, map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + described4244("x") + `}}`}, tc.stdin, tc.argv...)
			var ee *exitcode.CodedError
			if err == nil || !errors.As(err, &ee) || ee.Code != exitcode.Usage {
				t.Fatalf("err %v, want exit 2", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("message %q lacks %q", err, tc.want)
			}
			if len(*calls) != 0 || out != "" {
				t.Fatalf("sent %v printed %q", *calls, out)
			}
		})
	}
}

// --values keeps working for act.described and takes no standard input (Ask 1).
func TestDescribedValuesStillWorks4244(t *testing.T) {
	resp := map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + described4244("x") + `}}`}
	calls, _, _, err := runManage1846(t, resp, createDescribed4244("--values", `{"act":"x"}`)...)
	if err != nil {
		t.Fatal(err)
	}
	if got := sentValues4244(t, calls); got != `{"act":"x"}` {
		t.Fatalf("values %s", got)
	}
	_, _, _, err = runStdin4244(t, resp, `{"act":"x"}`, createDescribed4244("--values", "-")...)
	if err == nil {
		t.Fatal("--values - must not read standard input")
	}
}

// The single-grant view prints 2,000 characters whole, neutralises control
// characters, and says the act is not enforced (Ask 2, 3; Done when 2, 3).
func TestDescribedSingleGrantViewIsWhole4244(t *testing.T) {
	long := strings.Repeat("a", 1999) + "Z"
	hostile := "go\u009b31m\u202eevil\nforged: line"
	for _, tc := range []struct{ name, act string }{{"2000 characters", long}, {"control characters", hostile}} {
		t.Run(tc.name, func(t *testing.T) {
			resp := map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + described4244(tc.act) + `}}`}
			_, out, _, err := runManage1846(t, resp, createDescribed4244("--act-file", actFile4244(t, tc.act))...)
			if err != nil {
				t.Fatal(err)
			}
			if tc.act == long && !strings.Contains(out, long) {
				t.Fatalf("the 2,000 characters were cut: %d bytes printed", len(out))
			}
			for _, bad := range []string{"\u009b", "\u202e", "\x1b"} {
				if strings.Contains(out, bad) {
					t.Fatalf("raw control %q on the terminal: %q", bad, out)
				}
			}
			if strings.Contains(out, "\nforged: line") {
				t.Fatalf("the words forged a line: %q", out)
			}
			if !strings.Contains(out, notEnforced4244) {
				t.Fatalf("no not-enforced statement: %q", out)
			}
			_, js, _, err := runManage1846(t, resp, append(createDescribed4244("--act-file", actFile4244(t, tc.act)), "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			var dto struct{ Values struct{ Act string } }
			if e := json.Unmarshal([]byte(js), &dto); e != nil || dto.Values.Act != tc.act {
				t.Fatalf("--json words %q (err %v), want %q", dto.Values.Act, e, tc.act)
			}
			if strings.Contains(js, notEnforced4244) {
				t.Fatalf("--json carries a text note: %s", js)
			}
		})
	}
}

// The worker views say it too, and an ordinary action prints as before.
func TestDescribedViewsOnEveryGrantRead4244(t *testing.T) {
	words := "do the thing\n"
	t.Run("worker get", func(t *testing.T) {
		_, out, err := runTeamTask(t, map[string]string{"TeamGrant": `{"data":{"grant":` + describedWorker4244(words) + `}}`}, "team", "grant", "get", "g1")
		if err != nil || !strings.Contains(out, notEnforced4244) || !strings.Contains(out, "do the thing") {
			t.Fatalf("err %v out %q", err, out)
		}
	})
	t.Run("worker list", func(t *testing.T) {
		_, out, err := runTeamTask(t, map[string]string{"TeamGrants": `{"data":{"grants":{"items":[` + describedWorker4244(words) + `],"total":1}}}`}, "team", "grant", "list")
		if err != nil || !strings.Contains(out, notEnforced4244) || !strings.Contains(out, "do the thing") {
			t.Fatalf("err %v out %q", err, out)
		}
	})
	t.Run("app-list", func(t *testing.T) {
		_, out, _, err := runManage1846(t, map[string]string{"TeamAppGrants": `{"data":{"appGrants":{"items":[` + described4244(words) + `],"total":1}}}`}, "team", "grant", "app-list", "acme.com:eng")
		if err != nil || !strings.Contains(out, notEnforced4244) || !strings.Contains(out, "do the thing") {
			t.Fatalf("err %v out %q", err, out)
		}
	})
	t.Run("request", func(t *testing.T) {
		_, out, _, err := runManage1846(t, map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + describedWorker4244(words) + `}}`}, requestDescribed4244("--act-file", actFile4244(t, words))...)
		if err != nil || !strings.Contains(out, notEnforced4244) {
			t.Fatalf("err %v out %q", err, out)
		}
	})
	t.Run("an ordinary action has no statement and still cuts", func(t *testing.T) {
		g := strings.Replace(managerGrant1846, `"values":["one"]`, `"values":["`+strings.Repeat("v", 400)+`"]`, 1)
		_, out, _, err := runManage1846(t, map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + g + `}}`}, createArgs1846()...)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, notEnforced4244) || strings.Contains(out, strings.Repeat("v", 300)) {
			t.Fatalf("an ordinary grant changed: %q", out)
		}
	})
}

// A grant with no limit is refused by the server and the CLI shows that (Ask 4).
func TestDescribedServerRefusalIsShown4244(t *testing.T) {
	_, _, _, err := runManage1846(t, map[string]string{"TeamCreateGrant": gqlRefusal1846("GRANT_TERMS_INVALID")}, createDescribed4244("--act-file", actFile4244(t, "words"))...)
	var ee *exitcode.CodedError
	if err == nil || !errors.As(err, &ee) || ee.Code != exitcode.Usage {
		t.Fatalf("err %v, want exit 2", err)
	}
}
