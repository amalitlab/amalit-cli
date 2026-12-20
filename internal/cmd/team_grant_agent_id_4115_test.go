package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4115: `team grant add|rm --holder agent` named the Agent through
// agent(ref:), which answers not-found for an Agent the caller cannot read, so a
// person who manages the App but cannot read a private Agent installed in it
// could neither give nor revoke its grants. A stored Agent id (32 lowercase hex)
// is now sent as it is: createGrant, appGrants and revokeGrant judge the caller
// on the App, never on the Agent read gate.

const agentID4115 = "019ff5f31e917d1b9308a80f97c9faeb"

// privateAgent4115 is the server as a manager who cannot read the Agent sees it.
func privateAgent4115() map[string]string {
	r := responses3695()
	r["TeamGrantHolderAgent"] = `{"errors":[{"message":"Not found.","path":["agent"],"extensions":{"code":"NOT_FOUND"}}]}`
	r["TeamCreateGrant"] = `{"data":{"createGrant":` + grant3695("g-new", "app.members", "AGENT", agentID4115, "PENDING") + `}}`
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "app.members", "AGENT", agentID4115, "ACTIVE") + `]}}}`
	return r
}

func TestGrantAddAgentByStoredIDMakesNoAgentLookup4115(t *testing.T) {
	calls, _, err := runTeamTask(t, privateAgent4115(), "team", "grant", "add", agentID4115, "APP_MEMBERS", "--holder", "agent", "--reason", "r", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(calls3695(calls, "TeamGrantHolderAgent")); n != 0 {
		t.Fatalf("agent(ref:) was called %d times for a stored id", n)
	}
	cg := calls3695(calls, "TeamCreateGrant")
	if len(cg) != 1 {
		t.Fatalf("createGrant calls = %d", len(cg))
	}
	in, _ := cg[0].Vars["input"].(map[string]any)
	if in["holderRef"] != agentID4115 || in["holderKind"] != "AGENT" {
		t.Fatalf("createGrant input = %#v", in)
	}
}

func TestGrantRmAgentByStoredIDMakesNoAgentLookup4115(t *testing.T) {
	calls, _, err := runTeamTask(t, privateAgent4115(), "team", "grant", "rm", agentID4115, "APP_MEMBERS", "--holder", "agent", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(calls3695(calls, "TeamGrantHolderAgent")); n != 0 {
		t.Fatalf("agent(ref:) was called %d times for a stored id", n)
	}
	if rv := calls3695(calls, "TeamRevokeGrant"); len(rv) != 1 || rv[0].Vars["ref"] != "g1" {
		t.Fatalf("revokeGrant = %#v", rv)
	}
}

// A ref that is not a stored id still resolves through agent(ref:), and its
// not-found answer carries one hint that reads the same whether or not the Agent
// exists, names no Agent, and says where the id comes from.
func TestGrantAgentRefNotFoundHint4115(t *testing.T) {
	for _, verb := range []string{"add", "rm"} {
		t.Run(verb, func(t *testing.T) {
			run := func(ref, code string) string {
				r := privateAgent4115()
				r["TeamGrantHolderAgent"] = `{"errors":[{"message":"x","path":["agent"],"extensions":{"code":"` + code + `"}}]}`
				args := []string{"team", "grant", verb, ref, "APP_MEMBERS", "--holder", "agent"}
				if verb == "add" {
					args = append(args, "--reason", "r")
				} else {
					args = append(args, "--yes")
				}
				calls, _, err := runTeamTask(t, r, args...)
				if exitCodeFor(err) != exitcode.NotFound {
					t.Fatalf("exit %d, want not found (err %v)", exitCodeFor(err), err)
				}
				if n := len(calls3695(calls, "TeamGrantHolderAgent")); n != 1 {
					t.Fatalf("agent lookups = %d", n)
				}
				if strings.Contains(err.Error(), ref) {
					t.Fatalf("the error echoes the ref: %q", err)
				}
				return err.Error()
			}
			gone := run("hrn:agent:acme.com:ghost", "AGENT_NOT_FOUND")
			hidden := run("hrn:agent:acme.com:private", "NOT_FOUND")
			if gone != hidden {
				t.Fatalf("the two answers differ:\n %q\n %q", gone, hidden)
			}
			if !strings.Contains(gone, "an Agent you cannot read can be named by its id") {
				t.Fatalf("hint missing: %q", gone)
			}
			for _, bad := range []string{"private", "ghost", "team app agents", "does not exist"} {
				if strings.Contains(gone, bad) {
					t.Fatalf("the hint says %q: %q", bad, gone)
				}
			}
			want := "whoever manages that Agent"
			if verb == "rm" {
				want = "the holder id in the App's grant list"
			}
			if verb == "rm" && !strings.Contains(gone, "amalit team grant app-list <app>") {
				t.Fatalf("the rm hint does not name the full command: %q", gone)
			}
			if !strings.Contains(gone, want) {
				t.Fatalf("the hint does not say where the id comes from (%q): %q", want, gone)
			}
		})
	}
}

// Only the exact stored shape is an id: uppercase, the wrong length and a URN
// that embeds one go through the lookup as any other ref. (Surrounding spaces
// are trimmed before the shape is judged, so a padded id is an id.)
func TestGrantAgentIDShapeIsExact4115(t *testing.T) {
	for _, ref := range []string{strings.ToUpper(agentID4115), agentID4115[:31], agentID4115 + "0", "hrn:agent:acme.com:" + agentID4115} {
		calls, _, _ := runTeamTask(t, privateAgent4115(), "team", "grant", "add", ref, "APP_MEMBERS", "--holder", "agent", "--reason", "r")
		if n := len(calls3695(calls, "TeamGrantHolderAgent")); n != 1 {
			t.Fatalf("%q: agent lookups = %d, want 1", ref, n)
		}
	}
}

// An id the server refuses keeps its mapped exit, and nothing of an Agent is
// said beyond the id.
func TestGrantAddAgentByStoredIDRefusedKeepsServerExit4115(t *testing.T) {
	r := privateAgent4115()
	r["TeamCreateGrant"] = `{"errors":[{"message":"No.","path":["createGrant"],"extensions":{"code":"GRANT_HOLDER_NOT_ALLOWED"}}]}`
	calls, _, err := runTeamTask(t, r, "team", "grant", "add", agentID4115, "APP_MEMBERS", "--holder", "agent", "--reason", "r")
	if got := exitCodeFor(err); got != exitcode.Forbidden {
		t.Fatalf("exit %d, want %d (err %v)", got, exitcode.Forbidden, err)
	}
	if n := len(calls3695(calls, "TeamGrantHolderAgent")); n != 0 {
		t.Fatalf("agent lookups = %d", n)
	}
	if n := len(calls3695(calls, "TeamCreateGrant")); n != 1 {
		t.Fatalf("createGrant calls = %d, want 1", n)
	}
}

// rm with an id that holds no grant in the App skips the lookup and then fails
// loudly: not found (exit 4), nothing revoked, as for any holder with nothing held.
func TestGrantRmAgentByStoredIDHoldingNothingIsNotFound4115(t *testing.T) {
	r := privateAgent4115()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "app.members", "AGENT", "0123456789abcdef0123456789abcdef", "ACTIVE") + `]}}}`
	calls, _, err := runTeamTask(t, r, "team", "grant", "rm", agentID4115, "APP_MEMBERS", "--holder", "agent", "--yes")
	if got := exitCodeFor(err); got != exitcode.NotFound {
		t.Fatalf("exit %d, want %d (err %v)", got, exitcode.NotFound, err)
	}
	if n := len(calls3695(calls, "TeamRevokeGrant")); n != 0 {
		t.Fatalf("revokeGrant calls = %d, want 0", n)
	}
}

// A padded stored id is an id: no lookup.
func TestGrantAddAgentByPaddedStoredIDMakesNoLookup4115(t *testing.T) {
	calls, _, err := runTeamTask(t, privateAgent4115(), "team", "grant", "add", "  "+agentID4115+" ", "APP_MEMBERS", "--holder", "agent", "--reason", "r")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(calls3695(calls, "TeamGrantHolderAgent")); n != 0 {
		t.Fatalf("agent lookups = %d", n)
	}
	cg := calls3695(calls, "TeamCreateGrant")
	if len(cg) != 1 {
		t.Fatalf("createGrant calls = %d", len(cg))
	}
	if in, _ := cg[0].Vars["input"].(map[string]any); in["holderRef"] != agentID4115 {
		t.Fatalf("holderRef = %q, want the id trimmed", in["holderRef"])
	}
}
