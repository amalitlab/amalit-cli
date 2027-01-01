package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4763 (git removal leftovers of #1800 S3).

// Item 1: `session start --help` leads with the plain directory for a role that writes no code, and keeps the worktree for code
// work. A golden of the paragraph, whitespace folded, so a rewrap does not fail it but a change of what it says does.
func TestSessionStartHelpLeadsWithThePlainDirectory4763(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(out.String()), " ")
	const want = "1. Sign in (`amalit auth login`, or AMALIT_TOKEN) and work in a directory of your own — one directory per worker. " +
		"A worker that writes no code needs no git: a plain directory works, and the binding is cached in its .hadron-team/ " +
		"(yours alone: a cache another user owns or can write is not read), where another worker's start is refused. " +
		"A worker that writes code works in a git worktree of its own instead (below); there the binding is kept in the worktree's git dir."
	if !strings.Contains(help, want) {
		t.Errorf("the start help's first step changed:\nwant: %s\n\ngot help: %s", want, help)
	}
	if strings.Contains(help, "work in a git worktree of your own — one worktree per worker") {
		t.Error("the help must not lead with the git worktree for every worker")
	}
}

// Item 3 (already worked on main; pinned): a chat post from a plain directory with no cached binding is refused before anything
// is sent, and the message names the cause and the fix.
func TestPlainDirPostWithNoBindingNamesTheCauseAndTheFix4763(t *testing.T) {
	plainDir1391(t)
	gql, captured := captureGraphQL(t, map[string]string{
		"CreateTeamChatMessage": `{"data":{"createTeamChatMessage":` + teamChatHumanMsgJSON + `}}`,
		"TeamAppIdentity":       teamAppIdentityJSON,
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "chat", "post", "hi", "--app", "acme.com:eng-team", "--server", gql.URL})
	err := root.Execute()
	if exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("want exit 4, got %d: %v", exitCodeFor(err), err)
	}
	for _, want := range []string{"no worker session is bound here", "amalit team session start"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal must say %q: %v", want, err)
		}
	}
	if _, posted := captured["CreateTeamChatMessage"]; posted {
		t.Fatal("nothing may be sent")
	}
}
