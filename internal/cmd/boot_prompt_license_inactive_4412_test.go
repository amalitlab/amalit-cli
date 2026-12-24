package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4412 (hadron-server#3626): the server refuses cast, bind and chat with
// BOOT_PROMPT_INSTALL_LICENSE_INACTIVE when a retained org install's licence is no longer active. The refusal is
// authenticated-but-not-permitted (exit 8, ruled at the gate), shows the server's own words and nothing else (the
// server conceals the Agent's current name and any org text, so the CLI must not add them), and in --json carries the
// code as error.serverCode like every other coded refusal. Each of the surfaces is run against a stub server.

const (
	licenseCode4412 = "BOOT_PROMPT_INSTALL_LICENSE_INACTIVE"
	licenseText4412 = "This install's licence is not active."
	licenseBody4412 = `{"errors":[{"message":"` + licenseText4412 + `","extensions":{"code":"` + licenseCode4412 + `"}}],"data":null}`
)

// surface4412 runs one surface against a stub that refuses its write with the code; it returns what the user sees.
type surface4412 struct {
	name string
	run  func(t *testing.T, js bool) (stdout, stderr string, code int, err error)
}

func surfaces4412() []surface4412 {
	cast := func(dry bool) func(t *testing.T, js bool) (string, string, int, error) {
		return func(t *testing.T, js bool) (string, string, int, error) {
			resp := responses1594()
			resp["CastWorker"], resp["CastWorkerPreview"] = licenseBody4412, licenseBody4412
			args := []string{"team", "worker", "cast", "--app", app1594, "--name", "Uma", "--agent", agent1594, "--no-team"}
			if dry {
				args = append(args, "--dry-run")
			}
			if js {
				args = append(args, "--json")
			}
			_, r := run1594(run1592{response: resp}).exec(t, args...)
			return r.out, r.errOut, exitCodeFor(r.err), r.err
		}
	}
	return []surface4412{
		{"cast", cast(false)},
		{"cast --dry-run", cast(true)},
		{"bind", func(t *testing.T, js bool) (string, string, int, error) {
			teamGitDir(t)
			free := `{"data":{"workers":{"total":2,"items":[` + withLiveness(irisWorkerJSON, "false") + `,` + retiredWorkerJSON + `]}}}`
			gql, _ := captureGraphQL(t, map[string]string{
				"GetUser": `{"data":{"user":null}}`, "Workers": free, "WorkersRoster": free,
				"TeamSessionsPage": `{"data":{"sessionsPage":{"total":1,"hasMore":false,"items":[` + endedSessionJSON + `]}}}`,
				"TeamMemoryApp":    `{"data":{"memory":{"id":"m1","appId":"capp100000000000000000000"}}}`,
				"StartTeamSession": licenseBody4412,
			})
			return runRendered4412(t, gql.URL, js, "team", "session", "start", "--as", "Iris", "-m", "acme.com::eng-team")
		}},
		{"chat", func(t *testing.T, js bool) (string, string, int, error) {
			gql, _ := captureGraphQL(t, map[string]string{"RunChatTurn": licenseBody4412})
			return runRendered4412(t, gql.URL, js, "chat", "turn", "chat1", "--message", "hi", "--client-key", "key-1")
		}},
	}
}

// runRendered4412 runs a command and renders its error as main does, returning both streams.
func runRendered4412(t *testing.T, server string, js bool, args ...string) (string, string, int, error) {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	argv := append(append([]string{}, args...), "--server", server)
	if js {
		argv = append(argv, "--json")
	}
	root.SetArgs(argv)
	err := root.Execute()
	code := renderError(f, err)
	stderr, _ := capturedText(f.IOStreams.ErrOut)
	return out.String(), stderr, code, err
}

// Text mode: exit 8, one line with the server's words, no payload on stdout, no JSON dump.
func TestLicenseInactiveIsAForbiddenRefusalInTheServersWordsOnEverySurface4412(t *testing.T) {
	for _, s := range surfaces4412() {
		t.Run(s.name, func(t *testing.T) {
			stdout, stderr, _, err := s.run(t, false)
			if err == nil || exitCodeFor(err) != exitcode.Forbidden {
				t.Fatalf("want exit %d, got %v", exitcode.Forbidden, err)
			}
			if err.Error() != licenseText4412 {
				t.Errorf("the refusal must be exactly the server's words, got %q", err.Error())
			}
			if stdout != "" {
				t.Errorf("a refused call printed on stdout: %q", stdout)
			}
			if !strings.Contains(stderr, "amalit: "+licenseText4412+"\n") {
				t.Errorf("stderr lacks the refusal line:\n%s", stderr)
			}
			for _, banned := range []string{"{", "extensions", licenseCode4412, "graphql", "GraphQL"} {
				if strings.Contains(err.Error(), banned) || strings.Contains(stderr, banned) {
					t.Errorf("the output carries %q (a raw payload or internal code):\n%s", banned, stderr)
				}
			}
		})
	}
}

// --json: one error document with code 8, the server's words and the server's code as serverCode.
func TestLicenseInactiveJSONEnvelopeCarriesTheServerCodeOnEverySurface4412(t *testing.T) {
	for _, s := range surfaces4412() {
		t.Run(s.name, func(t *testing.T) {
			stdout, _, code, err := s.run(t, true)
			if err == nil || code != exitcode.Forbidden {
				t.Fatalf("want exit %d, got %d (%v)", exitcode.Forbidden, code, err)
			}
			var env struct {
				Error struct {
					Code       int    `json:"code"`
					Message    string `json:"message"`
					ServerCode string `json:"serverCode"`
				} `json:"error"`
			}
			if jerr := json.Unmarshal([]byte(stdout), &env); jerr != nil {
				t.Fatalf("stdout is not one JSON document: %q (%v)", stdout, jerr)
			}
			if env.Error.Code != exitcode.Forbidden || env.Error.Message != licenseText4412 || env.Error.ServerCode != licenseCode4412 {
				t.Errorf("envelope = %+v, want code %d, message %q, serverCode %q", env.Error, exitcode.Forbidden, licenseText4412, licenseCode4412)
			}
		})
	}
}

// The server conceals the Agent's current name and any org text, so nothing the CLI prints for the refusal may add
// them: the refusal output (the refusal line, and the JSON message) names neither the Agent nor the org.
func TestLicenseInactiveAddsNoAgentNameOrOrgText4412(t *testing.T) {
	for _, s := range surfaces4412() {
		for _, js := range []bool{false, true} {
			t.Run(s.name, func(t *testing.T) {
				stdout, stderr, _, err := s.run(t, js)
				refusal := err.Error()
				for _, line := range strings.Split(stdout+stderr, "\n") {
					if strings.Contains(line, licenseText4412) {
						refusal += "\n" + line
					}
				}
				for _, concealed := range []string{"Support Bot", "support-bot", "qa-engineer", "QA", "acme.com", "Acme", "agent", "Agent", "organization", "Organization"} {
					if strings.Contains(refusal, concealed) {
						t.Errorf("the refusal adds %q:\n%s", concealed, refusal)
					}
				}
			})
		}
	}
}
