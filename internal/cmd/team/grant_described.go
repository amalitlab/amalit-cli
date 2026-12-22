package team

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/pflag"
)

// cli#4244 (hadron-server#6406, cor:acl:140:02): the described act. A person
// signs a permission written in plain words; Hadron records it and does not
// enforce it. The CLI's part is small and exact: carry the words to the server
// unchanged, print them whole as data, and say the act is not enforced.

// describedAction is the one action whose parameter is free words.
const describedAction = "act.described"

// maxActFileBytes is a memory bound on what --act-file reads, not a length
// rule: the words are 1 to 2,000 characters and the server judges that (a
// character is at most four bytes, so 8,000 bytes is the longest legal input).
// A file past this bound is refused rather than slurped.
const maxActFileBytes = 1 << 20

const actFileHelp = `--act-file <path|-> takes the raw words of an act.described grant from a file,
or from standard input when the argument is -, so nobody escapes JSON by hand.
The CLI builds {"act": <the words>} from the bytes it read and changes nothing:
no trimming, and a final line feed is part of the words. Input that is not valid
UTF-8 is refused (exit 2) because JSON encoding would silently replace those
bytes. The length (1 to 2,000 characters) and the forbidden characters are the
server's to judge. Give exactly one of --values and --act-file; --act-file is
refused for any action other than act.described. With a terminal on standard
input, "-" is refused (exit 2): pipe the words in, or give a path.`

const describedNotEnforcedHelp = `An act.described grant records words a person signed; Hadron does not enforce
the act. The agent that holds the grant judges whether what it is about to do
fits the words, and records each use. Text output prints the words whole (control
characters shown as spaces) and says so; a table may still cut them, --json
carries them exactly.`

// describedNote is the line printed under a grant, or a table of grants, that
// holds an act.described one. Text mode only: --json is the server's values.
const describedNote = "note: act.described: Hadron does not enforce this act; the words are what a person signed, and the agent that holds the grant judges whether an act fits them\n"

// describedViewHelp is the one line the commands that print a grant carry in --help.
const describedViewHelp = "act.described words are printed whole and followed by a note that Hadron does not enforce the act; --json carries the words exactly."

// describedTableHelp is the same line for the commands that print a table, which may cut the words.
// 'get' is the worker-bound view of the worker's own grants, so the worker table names it.
const describedTableHelp = "A table may cut act.described words and is followed by one note that Hadron does not enforce the act; 'get' prints them whole, --json carries them exactly."

// describedAppTableHelp is the App-manager table's: an App's grants are not readable by 'get', and
// 'create', 'revoke' and 'withdraw' print a grant whole (amalit-cli#4341).
const describedAppTableHelp = "A table may cut act.described words and is followed by one note that Hadron does not enforce the act; 'create', 'revoke' and 'withdraw' print a grant whole, --json carries the words exactly."

// writeDescribedNoteIfAny prints the not-enforced note once, after a table of grants, when any
// of them is an act.described grant.
func writeDescribedNoteIfAny[T any](w io.Writer, items []T, action func(T) string) error {
	for _, g := range items {
		if action(g) == describedAction {
			_, e := io.WriteString(w, describedNote)
			return e
		}
	}
	return nil
}

// grantValuesArg resolves the two spellings of a grant's values: --values
// (JSON or @file, as before) or --act-file (the raw words of act.described).
// Exactly one is given; every refusal is local, exit 2, and sends nothing.
func grantValuesArg(fl *pflag.FlagSet, stdin io.Reader, stdinIsTerminal bool, action, values, actFile string) (json.RawMessage, error) {
	haveValues, haveAct := fl.Changed("values"), fl.Changed("act-file")
	switch {
	case haveValues && haveAct:
		return nil, exitcode.Newf(exitcode.Usage, "give --values or --act-file, not both: --act-file carries the raw words of an act.described grant, --values the JSON parameters of any action")
	case !haveValues && !haveAct:
		return nil, exitcode.Newf(exitcode.Usage, "--values is required (for act.described, --act-file <path|-> takes the raw words instead)")
	case haveValues:
		return parseGrantValues(values)
	}
	if strings.TrimSpace(action) != describedAction {
		return nil, exitcode.Newf(exitcode.Usage, "--act-file is for --action act.described only; give --values for any other action")
	}
	if strings.TrimSpace(actFile) == "" {
		return nil, exitcode.Newf(exitcode.Usage, "--act-file needs a path, or - for standard input")
	}
	r := stdin
	name := "standard input"
	if actFile == "-" {
		// As `node create --content -` does: a terminal's line discipline can cut or reorder long input
		// before the CLI sees it, and the words would be signed as whatever survived.
		if err := cmdutil.RefuseDocumentStdinFromTerminal(stdinIsTerminal, "--act-file -", "--act-file"); err != nil {
			return nil, err
		}
	} else {
		f, err := os.Open(actFile)
		if err != nil {
			return nil, exitcode.Newf(exitcode.Usage, "--act-file: cannot read %s: %v", output.SafeCell(actFile), err)
		}
		defer func() { _ = f.Close() }()
		if fi, e := f.Stat(); e == nil && fi.IsDir() {
			return nil, exitcode.Newf(exitcode.Usage, "--act-file: %s is a directory, not a file of words", output.SafeCell(actFile))
		}
		r, name = f, actFile
	}
	b, err := io.ReadAll(io.LimitReader(r, maxActFileBytes+1))
	if err != nil {
		// The input was given and opened: a failure while reading it is the host's, not a usage error. A path
		// that cannot be opened, or is a directory, stays exit 2 (the path is the user's to fix).
		return nil, exitcode.Newf(exitcode.Error, "--act-file: cannot read %s: %v", output.SafeCell(name), err)
	}
	if len(b) > maxActFileBytes {
		return nil, exitcode.Newf(exitcode.Usage, "--act-file: %s is larger than %d bytes; the words are at most 2,000 characters", output.SafeCell(name), maxActFileBytes)
	}
	if !utf8.Valid(b) {
		return nil, exitcode.Newf(exitcode.Usage, "--act-file: %s is not valid UTF-8; JSON would silently replace the bad bytes, so nothing was sent", output.SafeCell(name))
	}
	out, err := json.Marshal(map[string]string{"act": string(b)})
	if err != nil {
		return nil, exitcode.Newf(exitcode.Error, "cannot encode the words: %v", err)
	}
	return out, nil
}

// The position of the values cell in each grant view's field list, given to writeGrantFields rather than
// found by its label; a test pins names[at] to "values".
const (
	workerGrantValuesAt  = 2
	managerGrantValuesAt = 3
)

// writeGrantFields prints one grant as "field: value" lines. For act.described
// the values line is printed whole (a person reads exactly what was signed)
// with every control character shown as a space; every other action keeps the
// table-cell cut. A described grant is followed by the not-enforced note.
func writeGrantFields(w io.Writer, names, cells []string, valuesAt int, action string) error {
	described := action == describedAction
	for i, v := range cells {
		shown := output.SafeCell(v)
		if described && i == valuesAt {
			shown = output.SanitizeLine(v)
		}
		if _, e := fmt.Fprintf(w, "%s: %s\n", names[i], shown); e != nil {
			return e
		}
	}
	if described {
		_, e := io.WriteString(w, describedNote)
		return e
	}
	return nil
}

func parseGrantValues(values string) (json.RawMessage, error) {
	return cmdutil.ParseJSONValue(values, cmdutil.JSONValueSpelling{Name: "--values", FileExample: "--values @values.json", Clear: "a different --action"})
}
