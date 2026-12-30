package orcaterm

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#4604 slice A: Claude Code's blocking dialogs read locked with their own reason, from captured screens
// (testdata/dialogs-4604/README.md). Anything else stays as it read before: a dialog not on the list is unrecognized, and
// a permission dialog whose drawn shape differs from the captured one stays menu_or_question.

var dialogNow4604 = time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)

func dialogCapture4604(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct {
			Terminal struct {
				Source string
				Tail   []string
			}
		}
		Terminal struct {
			Source string
			Tail   []string
		}
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	tail := r.Result.Terminal.Tail
	if tail == nil {
		tail = r.Terminal.Tail
	}
	if len(tail) == 0 {
		t.Fatalf("%s: no tail", path)
	}
	return tail
}

var dialogFixtures4604 = []struct {
	file   string
	reason ts.Reason
}{
	{"testdata/dialogs-4604/login-method.json", ts.LoginRequired},
	{"testdata/dialogs-4604/trust-folder.json", ts.TrustFolder},
	{"testdata/dialogs-4604/trust-folder-short.json", ts.TrustFolder},
	{"testdata/manual-mode-3863/permission.json", ts.PermissionPrompt},
	{"testdata/dialogs-4686/permission-bash-2.1.358.json", ts.PermissionPrompt},
	{"testdata/dialogs-4686/permission-edit-2.1.358.json", ts.PermissionPrompt},
}

func claudeIdentity4604() *string { s := "claude"; return &s }

// Each captured dialog reads locked with its reason and a menu prompt, whether or not Orca names the agent (a login or
// trust dialog draws none of Claude Code's chrome), and carries no screen text.
func TestEachCapturedDialogReadsItsReason4604(t *testing.T) {
	for _, c := range dialogFixtures4604 {
		for _, term := range []Terminal{{Connected: true, Writable: true}, {Connected: true, Writable: true, AgentIdentity: claudeIdentity4604()}} {
			obs := Classify(term, &Screen{Source: SourceScreen, Tail: dialogCapture4604(t, c.file)}, dialogNow4604)
			if obs.Status != ts.Locked || obs.Prompt != ts.PromptMenu || obs.Reason != c.reason || obs.Family != "claude" {
				t.Errorf("%s (identity %q): %+v, want locked/menu/%s/claude", c.file, term.Identity(), obs, c.reason)
			}
			if obs.Detail != "" {
				t.Errorf("%s: a named dialog carries no screen text: %q", c.file, obs.Detail)
			}
			if !obs.Reason.Dialog() {
				t.Errorf("%s: %s must count as a blocking dialog", c.file, obs.Reason)
			}
		}
	}
}

// A dialog that is not on the list stays unrecognized: the first-run theme picker, captured the same way.
func TestAnUnknownDialogStaysUnrecognized4604(t *testing.T) {
	tail := dialogCapture4604(t, "testdata/dialogs-4604/theme-picker.json")
	obs := Classify(Terminal{Connected: true, Writable: true}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
	if obs.Status != ts.Locked || obs.Reason != ts.Unrecognized {
		t.Fatalf("theme picker: %+v, want locked/unrecognized", obs)
	}
}

// Orca saying the terminal runs Codex disagrees with a Claude Code dialog: held, never named.
func TestADialogUnderAnotherAgentsIdentityIsHeld4604(t *testing.T) {
	codex := "codex"
	for _, c := range dialogFixtures4604 {
		obs := Classify(Terminal{Connected: true, Writable: true, AgentIdentity: &codex}, &Screen{Source: SourceScreen, Tail: dialogCapture4604(t, c.file)}, dialogNow4604)
		if obs.Reason == c.reason {
			t.Errorf("%s under codex identity: %+v", c.file, obs)
		}
	}
}

// The dialog has to be what the screen ends with. Its rows with anything drawn under them (an empty box and a footer:
// a banner over an empty prompt, or a transcript that quotes the dialog) are not the dialog: the prefix mutant.
func TestDialogRowsAboveAnythingElseAreNotTheDialog4604(t *testing.T) {
	under := [][]string{
		{rule, "❯ ", rule, claudeHint},
		{"● ok", "✻ Cogitated for 1s · done 1:43 PM", rule, "❯ ", rule, claudeHint},
		{"some later output"},
	}
	for _, c := range dialogFixtures4604 {
		base := dialogCapture4604(t, c.file)
		for _, u := range under {
			tail := slices.Concat(base, u)
			obs := Classify(Terminal{Connected: true, Writable: true, AgentIdentity: claudeIdentity4604()}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
			if obs.Reason == c.reason {
				t.Errorf("%s with %q under it read %s", c.file, u, obs.Reason)
			}
		}
	}
}

// Every row of the dialog is part of the match: a row changed or added anywhere in it is no longer that dialog. The rows
// that vary by nature are not changed here: the trust dialog's folder path (the row under its question, and any `│ …`
// row) and the permission dialog's middle options (`Yes, and …`, which name a path or a mode).
func TestADialogWithAnyRowChangedIsNotNamed4604(t *testing.T) {
	for _, c := range dialogFixtures4604 {
		base := dialogCapture4604(t, c.file)
		first := dialogStart4604(t, base, c.reason)
		for i := first; i < len(base); i++ {
			s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(base[i]), "❯"))
			if s == "" {
				continue
			}
			tails := map[string][]string{}
			folder := c.reason == ts.TrustFolder && i == first+1
			if !folder && !strings.HasPrefix(s, "│") && !strings.Contains(s, ". Yes, and ") {
				changed := slices.Clone(base)
				changed[i] = base[i] + " x"
				tails["changed"] = changed
			}
			if i > first {
				tails["added"] = slices.Insert(slices.Clone(base), i, " an extra row")
			}
			for name, tail := range tails {
				obs := Classify(Terminal{Connected: true, Writable: true, AgentIdentity: claudeIdentity4604()}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
				if obs.Reason == c.reason {
					t.Errorf("%s: row %d %s (%q) still read %s", c.file, i, name, base[i], obs.Reason)
				}
			}
		}
	}
}

// dialogStart4604 is the index of the dialog's first drawn row in a capture: its header for the trust and login
// dialogs, the question for the permission dialog. Rows above it are the screen's, not the dialog's.
func dialogStart4604(t *testing.T, tail []string, r ts.Reason) int {
	t.Helper()
	head := map[ts.Reason]string{
		ts.TrustFolder:      "Trust this folder?",
		ts.LoginRequired:    "Claude Code can be used with your Claude subscription",
		ts.PermissionPrompt: "Do you want to ",
	}[r]
	i := slices.IndexFunc(tail, func(l string) bool { return strings.Contains(l, head) })
	if i < 0 {
		t.Fatalf("no %q in the capture", head)
	}
	return i
}

// The cursor may sit on any option: a person who moved it has not answered the dialog.
func TestTheCursorMayBeOnAnyOption4604(t *testing.T) {
	for _, c := range dialogFixtures4604 {
		base := dialogCapture4604(t, c.file)
		var opts []int
		for i, l := range base {
			if strings.HasPrefix(l, " ❯ ") || (strings.HasPrefix(l, "   ") && i > dialogStart4604(t, base, c.reason) && optionRow4604(l)) {
				opts = append(opts, i)
			}
		}
		if len(opts) < 2 {
			t.Fatalf("%s: options %v", c.file, opts)
		}
		for _, at := range opts {
			tail := slices.Clone(base)
			for _, o := range opts {
				tail[o] = "   " + strings.TrimPrefix(strings.TrimPrefix(base[o], " ❯ "), "   ")
			}
			tail[at] = " ❯ " + strings.TrimPrefix(tail[at], "   ")
			obs := Classify(Terminal{Connected: true, Writable: true}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
			if obs.Reason != c.reason {
				t.Errorf("%s: cursor on row %d read %s", c.file, at, obs.Reason)
			}
		}
	}
}

func optionRow4604(l string) bool {
	s := strings.TrimSpace(l)
	return s == "No, exit" || s == "Yes, I trust this folder" || (len(s) > 2 && s[0] >= '1' && s[0] <= '9' && s[1] == '.')
}

// A permission dialog drawn differently from the capture (another hint row) is still the menu it read before this
// change: locked, menu_or_question, never idle.
func TestAnotherPermissionHintStaysMenuOrQuestion4604(t *testing.T) {
	tail := dialogCapture4604(t, "testdata/manual-mode-3863/permission.json")
	tail[len(tail)-1] = " esc to cancel"
	obs := Classify(Terminal{Connected: true, Writable: true}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
	if obs.Status != ts.Locked || obs.Reason != ts.MenuOrQuestion {
		t.Fatalf("%+v, want locked/menu_or_question", obs)
	}
}

// What the dialog reads outranks nothing above it: a terminal Orca cannot type into, or one with no screen, reads as
// before.
func TestADialogDoesNotOutrankTheTerminalChecks4604(t *testing.T) {
	tail := dialogCapture4604(t, "testdata/dialogs-4604/login-method.json")
	if obs := Classify(Terminal{Connected: false}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604); obs.Reason != ts.NoAgent {
		t.Errorf("disconnected: %+v", obs)
	}
	if obs := Classify(Terminal{Connected: true, Writable: false}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604); obs.Reason != ts.Unrecognized {
		t.Errorf("not writable: %+v", obs)
	}
}

// A dialog has exactly one cursor: with none, or with two, the rows are not the drawn dialog, so it is not named.
func TestADialogWithNoCursorOrTwoIsNotNamed4604(t *testing.T) {
	for _, c := range dialogFixtures4604 {
		base := dialogCapture4604(t, c.file)
		at := slices.IndexFunc(base, func(l string) bool { return strings.HasPrefix(l, " ❯ ") })
		none := slices.Clone(base)
		none[at] = "   " + strings.TrimPrefix(base[at], " ❯ ")
		two := slices.Clone(base)
		two[at+1] = " ❯ " + strings.TrimPrefix(base[at+1], "   ")
		for name, tail := range map[string][]string{"no cursor": none, "two cursors": two} {
			obs := Classify(Terminal{Connected: true, Writable: true, AgentIdentity: claudeIdentity4604()}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
			if obs.Reason == c.reason {
				t.Errorf("%s with %s read %s", c.file, name, obs.Reason)
			}
		}
	}
}

// The trust dialog's folder is one plain row (a path that fits) or one or more `│` rows (a path that wraps), and nothing
// else: no folder row, a blank one, two plain rows, or a plain row mixed with wrapped ones is not the dialog.
func TestTheTrustFolderIsOnePlainRowOrWrappedRows4604(t *testing.T) {
	short := dialogCapture4604(t, "testdata/dialogs-4604/trust-folder-short.json")
	long := dialogCapture4604(t, "testdata/dialogs-4604/trust-folder.json")
	f := dialogStart4604(t, short, ts.TrustFolder) + 1
	w := dialogStart4604(t, long, ts.TrustFolder) + 1
	notTrust := map[string][]string{
		"no folder row":       slices.Delete(slices.Clone(short), f, f+1),
		"a blank folder row":  slices.Replace(slices.Clone(short), f, f+1, ""),
		"two plain rows":      slices.Insert(slices.Clone(short), f, " /home/orca/other"),
		"plain above wrapped": slices.Insert(slices.Clone(long), w, " /home/orca/other"),
		"plain under wrapped": slices.Insert(slices.Clone(long), w+2, " /home/orca/other"),
	}
	for name, tail := range notTrust {
		obs := Classify(Terminal{Connected: true, Writable: true, AgentIdentity: claudeIdentity4604()}, &Screen{Source: SourceScreen, Tail: tail}, dialogNow4604)
		if obs.Reason == ts.TrustFolder {
			t.Errorf("%s read %s", name, obs.Reason)
		}
	}
	// One wrapped row is the dialog too: a path just over the width.
	one := slices.Delete(slices.Clone(long), w+1, w+2)
	if obs := Classify(Terminal{Connected: true, Writable: true}, &Screen{Source: SourceScreen, Tail: one}, dialogNow4604); obs.Reason != ts.TrustFolder {
		t.Errorf("one wrapped row read %s", obs.Reason)
	}
}

// `team session reset-context` reads the prompt box the narrow way (ReadForReset), which this slice leaves unchanged: on
// every captured dialog it is never ready, and says menu_or_question or unrecognized as before, never a dialog's name.
func TestTheNarrowResetReadingNeverReadsADialogReady4604(t *testing.T) {
	for _, c := range dialogFixtures4604 {
		for _, id := range []*string{nil, claudeIdentity4604()} {
			_, r := ReadForReset(Terminal{Connected: true, Writable: true, AgentIdentity: id}, &Screen{Source: SourceScreen, Tail: dialogCapture4604(t, c.file)}, dialogNow4604)
			if r != ResetMenu && r != ResetUnrecognized {
				t.Errorf("%s (identity set %v): %s, want menu_or_question or unrecognized", c.file, id != nil, r)
			}
		}
	}
}
