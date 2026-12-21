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
refused for any action other than act.described.`

const describedNotEnforcedHelp = `An act.described grant records words a person signed; Hadron does not enforce
the act. The agent that holds the grant judges whether what it is about to do
fits the words, and records each use. Text output prints the words whole (control
characters shown as spaces) and says so; a table may still cut them, --json
carries them exactly.`

// describedNote is the line printed under a grant, or a table of grants, that
// holds an act.described one. Text mode only: --json is the server's values.
const describedNote = "note: act.described: Hadron does not enforce this act; the words are what a person signed, and the agent that holds the grant judges whether an act fits them\n"

// grantValuesArg resolves the two spellings of a grant's values: --values
// (JSON or @file, as before) or --act-file (the raw words of act.described).
// Exactly one is given; every refusal is local, exit 2, and sends nothing.
func grantValuesArg(fl *pflag.FlagSet, stdin io.Reader, action, values, actFile string) (json.RawMessage, error) {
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
	if actFile != "-" {
		f, err := os.Open(actFile)
		if err != nil {
			return nil, exitcode.Newf(exitcode.Usage, "--act-file: cannot read %s: %v", output.SafeCell(actFile), err)
		}
		defer func() { _ = f.Close() }()
		r, name = f, actFile
	}
	b, err := io.ReadAll(io.LimitReader(r, maxActFileBytes+1))
	if err != nil {
		return nil, exitcode.Newf(exitcode.Usage, "--act-file: cannot read %s: %v", output.SafeCell(name), err)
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

// writeGrantFields prints one grant as "field: value" lines. For act.described
// the values line is printed whole (a person reads exactly what was signed)
// with every control character shown as a space; every other action keeps the
// table-cell cut. A described grant is followed by the not-enforced note.
func writeGrantFields(w io.Writer, names, cells []string, action string) error {
	described := action == describedAction
	for i, v := range cells {
		shown := output.SafeCell(v)
		if described && names[i] == "values" {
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
