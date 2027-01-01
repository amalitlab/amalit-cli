package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4762: the follow-ups of #4761 (channel membership reads): the help says what the reads answer, and the refusals are
// pinned by code, not by wording.

// serverCode4762 is the server's code the error carries for the --json envelope's serverCode.
func serverCode4762(err error) string {
	var c interface{ ServerCode() string }
	if errors.As(err, &c) {
		return c.ServerCode()
	}
	return ""
}

func channelHelp4762(t *testing.T, args ...string) string {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"channel"}, args...), "--help"))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// Red on main: the membership help named two answers, the null and not found; a closed encrypted host memory is a third.
func TestChannelMembershipHelpNamesTheClosedMemoryAnswer4762(t *testing.T) {
	h := channelHelp4762(t, "membership")
	for _, want := range []string{"SESSION_EXPIRED", "encrypted and\nclosed", "exits 3"} {
		if !strings.Contains(h, want) {
			t.Errorf("membership help must say %q:\n%s", want, h)
		}
	}
	if !strings.Contains(agentic.Doc(), "SESSION_EXPIRED, exit 3 (neither the null nor CHANNEL_NOT_FOUND") {
		t.Error("agentic-usage must carry the third membership answer")
	}
}

// Red on main: unknownKind was in agentic-usage but in neither command's long help.
func TestChannelHelpNamesUnknownKind4762(t *testing.T) {
	for _, args := range [][]string{{"mine"}, {"member", "list"}} {
		if h := channelHelp4762(t, args...); !strings.Contains(h, `"unknownKind"`) {
			t.Errorf("channel %v help must name unknownKind:\n%s", args, h)
		}
	}
}

// The third answer as the CLI returns it: SESSION_EXPIRED is exit 3, not the null (exit 0) and not the
// not-found of exit 4. Run over a stub: a closed encrypted memory is not set up on a deployed server for this.
func TestChannelMembershipClosedMemoryIsExit34762(t *testing.T) {
	r := run4755(t, func(string, int) string {
		return `{"errors":[{"message":"encryption session expired","path":["myChannelMembership"],"extensions":{"code":"SESSION_EXPIRED"}}]}`
	}, "membership", "room", "--json")
	if got := exitCodeFor(r.err); got != exitcode.AuthRequired {
		t.Fatalf("a closed encrypted host memory is exit %d, got %d: %v", exitcode.AuthRequired, got, r.err)
	}
	// The error carries no serverCode on this path (only the not-found branch wraps it), so none is claimed here.
}

// An unresolvable ref is one answer whatever the server's code: the current CHANNEL_NOT_FOUND and the older NOT_FOUND both
// exit 4 with the one wording and the server's code kept; a server message that contains the ref is not echoed.
func TestChannelMembershipNotFoundCodesAndNoEcho4762(t *testing.T) {
	const ref = "ama:node:e2e-alpha:app:chats:secret-room"
	for _, code := range []string{"CHANNEL_NOT_FOUND", "NOT_FOUND"} {
		r := run4755(t, func(string, int) string {
			return `{"errors":[{"message":"Channel ` + ref + ` not found","path":["myChannelMembership"],"extensions":{"code":"` + code + `"}}]}`
		}, "membership", ref, "--json")
		if got := exitCodeFor(r.err); got != exitcode.NotFound {
			t.Fatalf("%s: exit %d, want 4: %v", code, got, r.err)
		}
		if got := serverCode4762(r.err); got != code {
			t.Errorf("%s: serverCode = %q, want the server's code kept", code, got)
		}
		if strings.Contains(r.err.Error(), "secret-room") || strings.Contains(r.out+r.errOut, "secret-room") {
			t.Errorf("%s: the ref is echoed: %v %s %s", code, r.err, r.out, r.errOut)
		}
	}
}
