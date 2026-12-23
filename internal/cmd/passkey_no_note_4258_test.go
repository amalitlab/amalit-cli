package cmd

import (
	"strings"
	"testing"
)

// cli#4258 (security D1 of #4240): the five passkey-confirmed doors are no team writes, so from a cwd that is no git
// worktree at all they print nothing about worktrees: no "sent as you" note, no "no worktree session bound" line. The
// same cwd does say it for a team write (the control), so the silence is the doors', not a note that vanished.
func TestPasskeyDoorsPrintNoSentAsYouNoteOutsideAWorktree4258(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			noWorktreeCwd(t)
			srv, calls := attnServer(t, map[string]string{d.op: staged3936(d.field)})
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(append([]string{}, d.args...), "--server", srv.URL))
			_ = root.Execute()
			errOut := f.IOStreams.ErrOut.(*strings.Builder).String()
			if got := sessionOf4212(t, calls, d.op); got != "" {
				t.Errorf("%s was attributed outside a worktree: session %q", d.op, got)
			}
			for _, banned := range []string{"sent as you", "no worktree session bound", "worktree"} {
				if strings.Contains(errOut, banned) {
					t.Errorf("%s printed %q outside a worktree:\n%s", d.name, banned, errOut)
				}
			}
		})
	}
}

// The control: the same cwd, a team write that is no door, says it once.
func TestNoWorktreeNoteStillPrintedForANonDoorWrite4258(t *testing.T) {
	noWorktreeCwd(t)
	srv, _ := attnServer(t, map[string]string{"CreateNode": `{"data":{"createNode":` + nodeJSON + `}}`})
	f, _ := testFactory(t)
	var diagnostic strings.Builder
	f.IOStreams.ErrOut = &diagnostic
	_ = NewRootCmd(f)
	f.ServerFlag = srv.URL
	twoAuthoredCreates(t, f)
	wantOneNoWorktreeNote(t, diagnostic.String())
}
