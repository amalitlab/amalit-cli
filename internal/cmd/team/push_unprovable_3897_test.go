package team

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cli#3897: on a screen whose composer can never prove empty, team push sends
// no key, so a person's draft is not erased for a message it will not send.
// The footer rows are composed by hand, as the issue's are.
func TestPushLeavesADraftItCouldNotProveCleared3897(t *testing.T) {
	const draft = "MY UNSENT DRAFT"
	for name, footer := range map[string]string{
		"update banner beside accept edits": "  ⏵⏵ accept edits on (shift+tab to cycle)     ✔ Update installed · Restart to update",
		"context hint beside bypass":        "  ⏵⏵ bypass permissions on (shift+tab to cycle)     new task? /clear to save 120k tokens",
		"shortcuts hint":                    "  ? for shortcuts",
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig3822(t)
			r.c.draft, r.c.footer = draft, footer
			code, out := r.push("")
			if len(r.c.sends) != 0 || r.c.draft != draft {
				t.Errorf("%d sends, draft %q; want none and the draft untouched", len(r.c.sends), r.c.draft)
			}
			if code != 11 || !strings.Contains(out, `"outcome": "held-unknown"`) || !strings.Contains(out, `"reason": "empty-unprovable"`) {
				t.Errorf("exit %d, output %s; want 11, held-unknown, empty-unprovable", code, out)
			}
			if strings.Contains(out, draft) {
				t.Error("draft text in the output")
			}
			scanned := 0
			if err := filepath.WalkDir(r.worktree, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !d.Type().IsRegular() {
					return nil
				}
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				scanned++
				if strings.Contains(string(b), draft) {
					t.Errorf("draft text written to %s", filepath.Base(path))
				}
				return nil
			}); err != nil {
				t.Errorf("could not inspect the worktree for the draft: %v", err)
			}
			if scanned == 0 {
				t.Error("no files inspected under the worktree; the draft-not-persisted check proved nothing")
			}
		})
	}
	// Control: the captured footer, which does prove empty.
	t.Run("control", func(t *testing.T) {
		r := newRig3822(t)
		r.c.draft = draft
		code, out := r.push("")
		if code != 9 || len(r.c.sends) != 2 || !strings.Contains(r.c.submitted, draft) {
			t.Errorf("exit %d, %d sends, output %s; want 9 with the draft carried", code, len(r.c.sends), out)
		}
		if strings.Contains(out, draft) {
			t.Error("draft text in the output")
		}
	})
}
