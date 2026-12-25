package cmd

import (
	"regexp"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4463 (hadron-server#8434, cor:acl:140:01/:05): every command that creates a
// grant or a secret read client names the pending-grant cap and how to free a slot
// when the server refuses with GRANT_LIMIT_REACHED. The exit (5) and the --json
// serverCode were already in place from cli#4479; the remedy is per call site.
//
// The server's text is deliberately unspecific (it says neither whose queue is
// full nor how many), so the CLI must not guess it: no count, no owner.

const grantLimitRefusal4463 = `{"errors":[{"message":"Too many grants are waiting to be signed (50 of 50). Withdraw one you no longer need.","extensions":{"code":"GRANT_LIMIT_REACHED"}}],"data":null}`

var digits4463 = regexp.MustCompile(`[0-9]`)

// grantLimitSites4463 runs each of the four call sites against the same refusal.
func grantLimitSites4463() map[string]func(t *testing.T) error {
	return map[string]func(t *testing.T) error{
		"team grant request": func(t *testing.T) error {
			_, _, err := runTeamTask(t, map[string]string{"TeamCreateGrant": grantLimitRefusal4463},
				"team", "grant", "request", "--action", "node.read", "--values", `{"node":["n1"]}`, "--reason", "need it")
			return err
		},
		"team grant create": func(t *testing.T) error {
			_, _, _, err := runManage1846(t, map[string]string{"TeamCreateGrant": grantLimitRefusal4463}, createArgs1846()...)
			return err
		},
		"team grant add (folded name)": func(t *testing.T) error {
			r := responses3695()
			r["TeamCreateGrant"] = grantLimitRefusal4463
			_, _, err := runTeamTask(t, r, "team", "grant", "add", "holder-ref", "WORKERS_STAFF", "--holder", "worker", "--reason", "staff the team")
			return err
		},
		"secret client issue": func(t *testing.T) error {
			srv, _ := attnServer(t, map[string]string{"IssueSecretReadClient": grantLimitRefusal4463})
			_, _, err := runSecretClient2631(t, srv.URL, "issue", "hrn:secret:acme.com:ops:deploy-token", "--reason", "deploy window")
			return err
		},
	}
}

func TestGrantLimitReachedNamesTheRemedyAtEveryCallSite4463(t *testing.T) {
	for name, run := range grantLimitSites4463() {
		t.Run(name, func(t *testing.T) {
			err := run(t)
			if err == nil {
				t.Fatal("the refusal was swallowed")
			}
			if got := exitCodeFor(err); got != exitcode.Conflict {
				t.Errorf("exit %d, want %d: %v", got, exitcode.Conflict, err)
			}
			msg := err.Error()
			for _, want := range []string{"pending", "amalit team grant withdraw"} {
				if !strings.Contains(msg, want) {
					t.Errorf("message %q does not contain %q", msg, want)
				}
			}
			if got := serverCode1669(err); got != "GRANT_LIMIT_REACHED" {
				t.Errorf("serverCode %q, want GRANT_LIMIT_REACHED", got)
			}
		})
	}
}

// The server's text may or may not carry a number; the CLI never repeats one, and
// never says whose queue is full (the requester's or the App's).
func TestGrantLimitReachedStatesNoCountAndNoOwner4463(t *testing.T) {
	for name, run := range grantLimitSites4463() {
		t.Run(name, func(t *testing.T) {
			err := run(t)
			if err == nil {
				t.Fatal("the refusal was swallowed")
			}
			msg := strings.ToLower(err.Error())
			if digits4463.MatchString(msg) {
				t.Errorf("message states a count: %q", err.Error())
			}
			for _, owner := range []string{"you have", "your queue", "the app has", "app's queue", "per requester", "per app"} {
				if strings.Contains(msg, owner) {
					t.Errorf("message guesses whose queue is full (%q): %q", owner, err.Error())
				}
			}
		})
	}
}
