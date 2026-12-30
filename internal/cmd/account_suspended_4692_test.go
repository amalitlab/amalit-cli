package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4692 acceptance 1 and 3: a server that answers ACCOUNT_SUSPENDED (403, every call) gives one read, one
// write and one team command the same text, exit 8 and the code in --json; UNAUTHENTICATED and FORBIDDEN keep
// theirs; amalit auth logout, which is local, still works.

func suspendedServer4692(t *testing.T, code string) *opServer {
	t.Helper()
	return newOpServer(t, func(string) (int, string) {
		return 403, `{"errors":[{"message":"denied","extensions":{"code":"` + code + `"}}],"data":null}`
	})
}

func TestEveryCommandSaysTheAccountIsSuspended4692(t *testing.T) {
	s := suspendedServer4692(t, "ACCOUNT_SUSPENDED")
	for name, args := range map[string][]string{
		"read":  {"memory", "ls", "--json"},
		"write": {"edge", "rm", "e1", "--yes", "--json"},
		"team":  {"team", "worker", "ls", "--app", "app1", "--json"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := runCmd(t, s.url, args...)
			if err == nil {
				t.Fatal("want a refusal")
			}
			if got := exitcode.FromError(err); got != exitcode.Forbidden {
				t.Errorf("exit %d, want %d (%v)", got, exitcode.Forbidden, err)
			}
			msg := strings.ToLower(err.Error())
			if !strings.Contains(msg, "suspended") || !strings.Contains(msg, "nothing was deleted") {
				t.Errorf("text %q", err)
			}
			for _, bad := range []string{"sign in", "log in", "login"} {
				if strings.Contains(msg, bad) {
					t.Errorf("text %q suggests signing in", err)
				}
			}
			var coded interface{ ServerCode() string }
			if !errors.As(err, &coded) || coded.ServerCode() != "ACCOUNT_SUSPENDED" {
				t.Errorf("--json lacks serverCode ACCOUNT_SUSPENDED: %v", err)
			}
		})
	}
}

func TestUnauthenticatedAndForbiddenAreUnchanged4692(t *testing.T) {
	for code, want := range map[string]int{"UNAUTHENTICATED": exitcode.AuthRequired, "FORBIDDEN": exitcode.Forbidden} {
		s := suspendedServer4692(t, code)
		_, _, err := runCmd(t, s.url, "memory", "ls", "--json")
		if err == nil || exitcode.FromError(err) != want || strings.Contains(strings.ToLower(err.Error()), "suspended") {
			t.Errorf("%s: exit %d, %v; want %d and no mention of a suspension", code, exitcode.FromError(err), err, want)
		}
	}
}

func TestLogoutStillWorksWhileSuspended4692(t *testing.T) {
	s := suspendedServer4692(t, "ACCOUNT_SUSPENDED")
	_, out, err := runCmd(t, s.url, "auth", "logout")
	if err != nil {
		t.Fatalf("logout is local and must work: %v (%s)", err, out)
	}
	if n := len(s.ops); n != 0 {
		t.Errorf("logout called the server %d times: %v", n, s.ops)
	}
}
