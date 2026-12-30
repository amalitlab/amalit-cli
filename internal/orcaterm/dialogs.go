package orcaterm

// Claude Code's blocking dialogs, named from their own screen text (cli#4604 slice A). Each shape is the one captured in
// testdata (dialogs-4604, and manual-mode-3863/permission.json), matched as the WHOLE bottom of the screen: every row
// from the dialog's first matched row (the permission dialog's question: the tool's rows above it vary and are not
// matched) to the last drawn row must be the captured row, in order, so a transcript or banner that
// quotes a dialog above anything else is not one. A dialog that is not on this list, or is drawn differently, reads as
// it did before: unrecognized, or menu_or_question for a menu the composer reading recognizes. Detection only: nothing
// here is ever typed into, and no screen text leaves the package.

import (
	"regexp"
	"strconv"
	"strings"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

var dialogRule = regexp.MustCompile(`^─+$`)

// The trust dialog (2.1.358): a rule, the question, the folder, one line of warning, the two options and the key hint.
// The folder is one plain row when its path fits the width, and one or more `│` rows when it wraps (both captured).
const (
	trustHeader  = "Trust this folder?"
	trustWarning = "Files here can run code without asking. Learn more"
	trustHint    = "enter to confirm · esc to cancel"
)

var trustOptions = []string{"No, exit", "Yes, I trust this folder"}

// The login dialog (2.1.358, the same in a first-run home and on a field screen): the explanation, the prompt and the
// three login methods.
const (
	loginIntro  = "Claude Code can be used with your Claude subscription or billed based on API usage through your Console account."
	loginPrompt = "Select login method:"
)

var loginOptions = []string{
	"1. Claude account with subscription · Individual, Team, or Enterprise",
	"2. Anthropic Console account · API usage billing",
	"3. 3rd-party platform · Bedrock, Microsoft Foundry, Google Vertex AI",
}

// The permission dialog: the tool's own rows (which vary by tool) above the question, then the numbered options from
// "Yes" to "No" and the key hint. Only the question, the options and the hint are matched. Captured shapes only:
//   - 2.1.346 (cli#3863, a Bash prompt): the hint directly under the last option.
//   - 2.1.358 (cli#4686, a Bash prompt and a file-create prompt, testdata/dialogs-4686): exactly one blank row between the
//     last option and the hint, and the create prompt's own question, "Do you want to create <file>?".
//
// A question or a shape that was not captured (another tool's wording, the edit of an existing file) is not added: it
// reads menu_or_question, which fails safe.
const (
	permissionQuestion = "Do you want to proceed?"
	permissionHint     = "tab to amend · ctrl+x r to report unwanted prompt · esc to cancel"
)

// permissionCreateQuestion is the file-create prompt's question: the file name is the one part that varies.
var permissionCreateQuestion = regexp.MustCompile(`^Do you want to create [^ ].*\?$`)

func permissionQuestionRow(row string) bool {
	return row == permissionQuestion || permissionCreateQuestion.MatchString(row)
}

var permissionMiddle = regexp.MustCompile(`^Yes, and .+$`)

// namedDialog is the reason of the blocking dialog the screen ends with, if it is one of the captured ones.
func namedDialog(tail []string) (ts.Reason, bool) {
	rows := drawnRows(tail)
	switch {
	case trustDialog(rows):
		return ts.TrustFolder, true
	case loginDialog(rows):
		return ts.LoginRequired, true
	case permissionDialog(rows):
		return ts.PermissionPrompt, true
	}
	return "", false
}

// drawnRows is the tail squashed, with the blank rows under the last drawn row dropped. Blank rows above it stay, so
// a blank row inside a dialog breaks the match (fail closed).
func drawnRows(tail []string) []string {
	end := len(tail)
	for end > 0 && squash(tail[end-1]) == "" {
		end--
	}
	rows := make([]string, end)
	for i := range rows {
		rows[i] = squash(tail[i])
	}
	return rows
}

// options reports whether rows are exactly want, in order, with the cursor `❯ ` on exactly one of them.
func options(rows, want []string) bool {
	if len(rows) != len(want) {
		return false
	}
	cursors := 0
	for i, r := range rows {
		if s, ok := strings.CutPrefix(r, "❯ "); ok {
			r = s
			cursors++
		}
		if r != want[i] {
			return false
		}
	}
	return cursors == 1
}

func trustDialog(rows []string) bool {
	n := len(rows)
	if n < 7 || rows[n-1] != trustHint || !options(rows[n-3:n-1], trustOptions) || rows[n-4] != trustWarning {
		return false
	}
	// The folder: one or more wrapped `│` rows, or else exactly one plain row. The plain row is ANY non-blank row, by
	// design: the folder is the one row that varies, so it cannot be matched exactly. Every row around it is matched
	// exactly: the rule and the question above, the warning, the two options and the hint below. Then the question
	// directly under a rule.
	i := n - 5
	for i >= 0 && strings.HasPrefix(rows[i], "│ ") {
		i--
	}
	if i == n-5 {
		if rows[i] == "" {
			return false
		}
		i--
	}
	return i >= 1 && rows[i] == trustHeader && dialogRule.MatchString(rows[i-1])
}

func loginDialog(rows []string) bool {
	n := len(rows)
	return n >= 5 && options(rows[n-3:], loginOptions) && rows[n-4] == loginPrompt && rows[n-5] == loginIntro
}

func permissionDialog(rows []string) bool {
	n := len(rows)
	if n < 4 || rows[n-1] != permissionHint {
		return false
	}
	// The options run up from the hint to the question: "1. Yes", any "k. Yes, and …", and "N. No". 2.1.358 draws one
	// blank row between the last option and the hint; earlier versions drew none. Two blank rows are neither.
	end := n - 1
	if end > 0 && rows[end-1] == "" {
		end--
	}
	q := end - 1
	for q >= 0 && !permissionQuestionRow(rows[q]) {
		q--
	}
	if q < 0 {
		return false
	}
	opts := rows[q+1 : end]
	if len(opts) < 2 {
		return false
	}
	want := make([]string, len(opts))
	for i, o := range opts {
		label := strings.TrimPrefix(o, "❯ ")
		num, text, ok := strings.Cut(label, ". ")
		if !ok || num != strconv.Itoa(i+1) {
			return false
		}
		switch {
		case i == 0 && text == "Yes", i == len(opts)-1 && text == "No", i > 0 && i < len(opts)-1 && permissionMiddle.MatchString(text):
		default:
			return false
		}
		want[i] = label
	}
	return options(opts, want)
}
