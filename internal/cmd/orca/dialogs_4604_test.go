package orca

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4604: the dialogs the classifier now names (login_required, trust_folder, permission_prompt) are still blocking
// dialogs to every caller that types: the reset refuses them as menu_or_question (terminal-context-reset@1 is
// unchanged), the typing engine stops on them as a blocked dialog, and nothing is typed. The status contract names
// them and carries no screen text.

var dialogScreens4604 = map[string]struct{ file, reason, words string }{
	"login":       {"../../orcaterm/testdata/dialogs-4604/login-method.json", "login_required", "login method"},
	"trust":       {"../../orcaterm/testdata/dialogs-4604/trust-folder.json", "trust_folder", "Trust this folder"},
	"trust-short": {"../../orcaterm/testdata/dialogs-4604/trust-folder-short.json", "trust_folder", "Trust this folder"},
	"permission":  {"../../orcaterm/testdata/manual-mode-3863/permission.json", "permission_prompt", "Do you want to proceed"},
}

func dialogScreen4604(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result   struct{ Terminal struct{ Tail []string } }
		Terminal struct{ Tail []string }
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.Result.Terminal.Tail != nil {
		return r.Result.Terminal.Tail
	}
	return r.Terminal.Tail
}

func TestStatusNamesEachDialogWithNoScreenText4604(t *testing.T) {
	for name, c := range dialogScreens4604 {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.joshua(dialogScreen4604(t, c.file))
			code, out := r.run(t, true, "Joshua")
			m := decode(t, out)
			if code != 0 || m["status"] != "locked" || m["prompt"] != "menu" || m["reason"] != c.reason {
				t.Fatalf("exit %d: %v", code, m)
			}
			if strings.Contains(out, c.words) || strings.Contains(out, "detail") {
				t.Fatalf("screen text reached the JSON: %s", out)
			}
			if code, text := r.run(t, false, "Joshua"); code != 0 || strings.TrimSpace(text) != "Joshua locked ("+c.reason+")" || strings.Contains(text, c.words) {
				t.Fatalf("text mode %d %q", code, text)
			}
		})
	}
}

func TestResetRefusesEachDialogAsAMenu4604(t *testing.T) {
	for name, c := range dialogScreens4604 {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.joshua(dialogScreen4604(t, c.file))
			code, out := r.reset(t, true, "Joshua", "--yes")
			m := decode(t, out)
			if code != exitcode.Conflict || m["result"] != "refused" || m["reason"] != "menu_or_question" {
				t.Fatalf("exit %d: %v", code, m)
			}
			if s := r.sends(); len(s) != 0 {
				t.Fatalf("a refusal typed: %q", s)
			}
		})
	}
}

func TestTheTypingEngineStopsOnEachDialog4604(t *testing.T) {
	for name, c := range dialogScreens4604 {
		for _, afterClear := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/afterClear=%v", name, afterClear), func(t *testing.T) {
				s := &scriptOrca{screens: [][]string{dialogScreen4604(t, c.file)}, listFn: oneTerm("/w/claude")}
				clock, _ := stepClock(2 * time.Minute)
				got := TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(afterClear), clock)
				if got.Outcome != TypeBlockedDialog || len(s.sends()) != 0 {
					t.Fatalf("afterClear=%v: want %s with nothing typed, got %+v %q", afterClear, TypeBlockedDialog, got, s.sends())
				}
			})
		}
	}
}
