package orcaterm

import (
	"slices"
	"strings"
	"testing"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#4686: the permission dialog is named for the shapes captured on Claude Code 2.1.358 (a Bash prompt and a file-create
// prompt, testdata/manual-mode-3863/permission-*-2.1.358.json), and for no shape that was not captured.

var permissionFixtures4686 = []string{
	"testdata/manual-mode-3863/permission.json",              // 2.1.346, Bash
	"testdata/manual-mode-3863/permission-bash-2.1.358.json", // 2.1.358, Bash
	"testdata/manual-mode-3863/permission-edit-2.1.358.json", // 2.1.358, file create
}

func classify4686(tail []string) Observation {
	return Classify(Terminal{Connected: true, Writable: true, AgentIdentity: claudeIdentity4604()}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
}

func TestEveryCapturedPermissionPromptReadsPermissionPrompt4686(t *testing.T) {
	for _, f := range permissionFixtures4686 {
		obs := classify4686(dialogCapture4604(t, f))
		if obs.Status != ts.Locked || obs.Prompt != ts.PromptMenu || obs.Reason != ts.PermissionPrompt {
			t.Errorf("%s: %+v, want locked/menu/permission_prompt", f, obs)
		}
		if obs.Detail != "" {
			t.Errorf("%s: a named dialog carries no screen text: %q", f, obs.Detail)
		}
	}
}

// A question that was not captured stays the menu it read before: another tool's wording is not guessed.
func TestAnUncapturedPermissionQuestionStaysMenuOrQuestion4686(t *testing.T) {
	for _, q := range []string{
		" Do you want to make this edit to x4686-edit.txt?",
		" Do you want to delete x4686-edit.txt?",
		" Do you want to create ?",
		" Do you want to create x4686-edit.txt",
		" Do you want to proceed",
	} {
		tail := slices.Clone(dialogCapture4604(t, "testdata/manual-mode-3863/permission-edit-2.1.358.json"))
		for i, r := range tail {
			if strings.HasPrefix(r, " Do you want to") {
				tail[i] = q
			}
		}
		if obs := classify4686(tail); obs.Status != ts.Locked || obs.Reason != ts.MenuOrQuestion {
			t.Errorf("%q: %+v, want locked/menu_or_question", q, obs)
		}
	}
}

// The file-create question never makes another dialog read as a permission prompt: options that are not the permission
// options, or a hint that is not the permission hint, stay what they were.
func TestACreateQuestionOverOtherOptionsIsNotAPermissionPrompt4686(t *testing.T) {
	base := dialogCapture4604(t, "testdata/manual-mode-3863/permission-edit-2.1.358.json")
	for name, edit := range map[string]func([]string) []string{
		"trust options": func(r []string) []string {
			r = slices.Clone(r)
			n := len(r)
			r[n-4], r[n-3], r[n-2] = " ❯ No, exit", "   Yes, I trust this folder", " enter to confirm · esc to cancel"
			return r[:n-1]
		},
		"another yes": func(r []string) []string {
			r = slices.Clone(r)
			r[len(r)-3] = "   2. Maybe"
			return r
		},
		"no No": func(r []string) []string {
			r = slices.Clone(r)
			r[len(r)-2] = "   3. Cancel"
			return r
		},
		"another hint": func(r []string) []string {
			r = slices.Clone(r)
			r[len(r)-1] = " esc to cancel"
			return r
		},
	} {
		if obs := classify4686(edit(base)); obs.Reason == ts.PermissionPrompt || obs.Reason == ts.TrustFolder {
			t.Errorf("%s: read %s", name, obs.Reason)
		}
	}
}

// The trust dialog and the login dialog never read as a permission prompt.
func TestNoCapturedNonPermissionDialogReadsPermissionPrompt4686(t *testing.T) {
	for _, c := range dialogFixtures4604 {
		if c.reason == ts.PermissionPrompt {
			continue
		}
		if obs := classify4686(dialogCapture4604(t, c.file)); obs.Reason == ts.PermissionPrompt {
			t.Errorf("%s read permission_prompt", c.file)
		}
	}
}
