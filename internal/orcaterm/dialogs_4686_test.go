package orcaterm

import (
	"slices"
	"strings"
	"testing"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#4686: the permission dialog is named for the shapes captured on Claude Code 2.1.358 (testdata/dialogs-4686): a
// Bash prompt ("Do you want to proceed?") and a file-create prompt ("Do you want to create <file>?"). A shape that was
// not captured stays menu_or_question, which fails safe, and no other dialog reads as a permission prompt.

const (
	bashPrompt4686 = "testdata/dialogs-4686/permission-bash-2.1.358.json"
	editPrompt4686 = "testdata/dialogs-4686/permission-edit-2.1.358.json"
)

func read4686(t *testing.T, tail []string) (ts.Status, ts.Reason) {
	t.Helper()
	obs := Classify(Terminal{Connected: true, Writable: true, AgentIdentity: claudeIdentity4604()}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
	return obs.Status, obs.Reason
}

func TestThe2_1_358PermissionPromptsAreNamed4686(t *testing.T) {
	for _, f := range []string{bashPrompt4686, editPrompt4686} {
		status, reason := read4686(t, dialogCapture4604(t, f))
		if status != ts.Locked || reason != ts.PermissionPrompt {
			t.Errorf("%s read %s/%s, want locked/permission_prompt", f, status, reason)
		}
	}
}

// A question that was not captured stays the menu it read before: another tool's wording, the edit of an existing file,
// a create with no file, a question that continues past its mark, and the question of one prompt over another's options.
func TestAnUncapturedPermissionQuestionStaysMenuOrQuestion4686(t *testing.T) {
	base := dialogCapture4604(t, editPrompt4686)
	q := slices.IndexFunc(base, func(l string) bool { return strings.Contains(l, "Do you want to create") })
	for name, question := range map[string]string{
		"an edit of an existing file": " Do you want to make this edit to note.txt?",
		"another verb":                " Do you want to delete note.txt?",
		"create with no file":         " Do you want to create ?",
		"create, no mark":             " Do you want to create note.txt",
		"text after the mark":         " Do you want to create note.txt? (y/n)",
		"lower case":                  " do you want to create note.txt?",
	} {
		tail := slices.Clone(base)
		tail[q] = question
		status, reason := read4686(t, tail)
		if status != ts.Locked || reason != ts.MenuOrQuestion {
			t.Errorf("%s read %s/%s, want locked/menu_or_question", name, status, reason)
		}
	}
}

// The widened question still needs the captured options and the captured hint: a menu that merely asks it is not a
// permission prompt, and a trust or login dialog never reads as one.
func TestTheCreateQuestionNeedsThePermissionOptionsAndHint4686(t *testing.T) {
	base := dialogCapture4604(t, editPrompt4686)
	n := len(base)
	for name, mutate := range map[string]func([]string) []string{
		"another hint":         func(b []string) []string { b[n-1] = " enter to confirm · esc to cancel"; return b },
		"no hint":              func(b []string) []string { return b[:n-1] },
		"two blank rows":       func(b []string) []string { return slices.Insert(b, n-1, "") },
		"options not numbered": func(b []string) []string { b[n-5] = strings.Replace(b[n-5], "1. Yes", "Yes", 1); return b },
		"a first option that is not Yes": func(b []string) []string {
			b[n-5] = strings.Replace(b[n-5], "1. Yes", "1. Maybe", 1)
			return b
		},
		"a last option that is not No": func(b []string) []string {
			b[n-3] = strings.Replace(b[n-3], "3. No", "3. Never", 1)
			return b
		},
		"a single option": func(b []string) []string { return slices.Delete(b, n-4, n-3) },
	} {
		status, reason := read4686(t, mutate(slices.Clone(base)))
		if status == ts.Locked && reason == ts.PermissionPrompt {
			t.Errorf("%s read permission_prompt", name)
		}
	}
	// the trust, login and theme dialogs are what they were
	for _, c := range []struct {
		file string
		want ts.Reason
	}{
		{"testdata/dialogs-4604/trust-folder.json", ts.TrustFolder},
		{"testdata/dialogs-4604/trust-folder-short.json", ts.TrustFolder},
		{"testdata/dialogs-4604/login-method.json", ts.LoginRequired},
		{"testdata/dialogs-4604/theme-picker.json", ts.Unrecognized},
	} {
		if _, reason := read4686(t, dialogCapture4604(t, c.file)); reason != c.want {
			t.Errorf("%s read %s, want %s", c.file, reason, c.want)
		}
	}
}

// The create question under the trust dialog's rows, or the trust question under a permission dialog's rows, is neither.
func TestNoDialogReadsAsAnotherOne4686(t *testing.T) {
	trust := dialogCapture4604(t, "testdata/dialogs-4604/trust-folder-short.json")
	perm := dialogCapture4604(t, editPrompt4686)
	for name, tail := range map[string][]string{
		"permission question over the trust options": append(slices.Clone(trust[:len(trust)-6]), append([]string{" Do you want to create note.txt?"}, trust[len(trust)-3:]...)...),
		"permission rows under the trust hint":       append(slices.Clone(perm), trust[len(trust)-1]),
	} {
		if _, reason := read4686(t, tail); reason == ts.PermissionPrompt {
			t.Errorf("%s read permission_prompt", name)
		}
	}
}

// 2.1.358 draws one blank row before the hint, 2.1.346 none: both are the dialog, and nothing in between but the options.
func TestTheBlankRowBeforeTheHintIsExactlyOneOrNone4686(t *testing.T) {
	for _, f := range []string{bashPrompt4686, editPrompt4686} {
		base := dialogCapture4604(t, f)
		n := len(base)
		if base[n-2] != "" {
			t.Fatalf("%s: expected the captured blank row before the hint", f)
		}
		none := slices.Delete(slices.Clone(base), n-2, n-1)
		if _, reason := read4686(t, none); reason != ts.PermissionPrompt {
			t.Errorf("%s with no blank row (the 2.1.346 shape) read %s", f, reason)
		}
		two := slices.Insert(slices.Clone(base), n-2, "")
		if _, reason := read4686(t, two); reason == ts.PermissionPrompt {
			t.Errorf("%s with two blank rows read permission_prompt", f)
		}
	}
}
