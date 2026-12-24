package agent

// `agent create|update --weight-expression <json> | --weight-expression-file <path> | --clear-weight-expression`
// (cli#4407 over hadron-server#8214). The expression is JSONLogic as text that decides how much each task of this
// Agent's workers counts toward its open-task limit. The CLI is a pass-through: the text goes to the server exactly as
// given (never parsed, trimmed or reformatted) and the server judges it (invalid is BAD_USER_INPUT). The only refusals
// here are what cannot be sent: a blank expression (which would clear it by accident), the sources used together, and
// a source given with --clear-weight-expression.

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// weightExpressionFlags are the strings the three flags fill.
type weightExpressionFlags struct {
	text, file string
	clear      bool
}

const weightExpressionHelp = `--weight-expression <json> sets the Agent's weight expression: a JSONLogic
expression, sent as text, that gives each open task of this Agent's workers its
weight toward the Agent's open-task limit, in place of the waiting-task-weight
rule. Without an expression that rule applies, and a task's own weight (set with
` + "`team task weight`" + `) is not used. The server parses and judges the expression (an
invalid one is refused as BAD_USER_INPUT, exit 2). The text goes exactly as you
give it, a trailing newline from a file or stdin included. Prefer
--weight-expression-file <path>, or "-" for stdin, over inline text: JSON is
awkward to quote in a shell. Give the expression through one of
--weight-expression and --weight-expression-file, not both. A blank expression is
refused here (exit 2) before any request: it would read as none. A new expression
takes no task from a worker. Needs server ` + api.TaskWeightServerFloor + ` or later; an older server
refuses the write by validation (exit 2) and nothing changes, while a write
without these flags still works.`

// register adds the flags; clear is for update only (create has no expression to clear).
func (w *weightExpressionFlags) register(cmd *cobra.Command, withClear bool) {
	cmd.Flags().StringVar(&w.text, "weight-expression", "", "the weight expression: JSONLogic as text, sent as given and judged by the server (\"-\" reads stdin; not with --weight-expression-file)")
	cmd.Flags().StringVar(&w.file, "weight-expression-file", "", "read the weight expression from this file (\"-\" reads stdin; not with --weight-expression)")
	if withClear {
		cmd.Flags().BoolVar(&w.clear, "clear-weight-expression", false, "remove the Agent's weight expression (omitted keeps the current one). Not with --weight-expression or --weight-expression-file")
	}
	cmd.Long += "\n\n" + weightExpressionHelp
}

// requested reports whether any of the three flags was passed, so "nothing to update" counts them.
func (w *weightExpressionFlags) requested(cmd *cobra.Command) bool {
	c := cmd.Flags().Changed
	// --clear-weight-expression=false asks for nothing: it must not count as a field to update.
	return c("weight-expression") || c("weight-expression-file") || (c("clear-weight-expression") && w.clear)
}

// arg is the wire value: nil (omitted) when no flag was passed, an explicit null for --clear-weight-expression, else
// the text as read. stdin is read only when a source asks for it.
func (w *weightExpressionFlags) arg(cmd *cobra.Command, f *cmdutil.Factory) (*gqltypes.WeightExpressionInput, error) {
	c := cmd.Flags().Changed
	textGiven, fileGiven, clearGiven := c("weight-expression"), c("weight-expression-file"), c("clear-weight-expression")
	switch {
	case !textGiven && !fileGiven && !clearGiven:
		return nil, nil
	case clearGiven && (textGiven || fileGiven):
		return nil, exitcode.Newf(exitcode.Usage, "--clear-weight-expression cannot be combined with --weight-expression or --weight-expression-file. Nothing was sent")
	case clearGiven:
		if !w.clear {
			// --clear-weight-expression=false: asking for nothing, which is not a clear.
			return nil, nil
		}
		return &gqltypes.WeightExpressionInput{Clear: true}, nil
	case textGiven && fileGiven:
		return nil, exitcode.Newf(exitcode.Usage, "--weight-expression and --weight-expression-file are mutually exclusive. Nothing was sent")
	}
	value, file := w.text, w.file
	if fileGiven && file == "-" {
		// The file flag's "-" is stdin, like the inline flag's.
		value, file = "-", ""
	}
	if fileGiven && file == "" && value != "-" {
		return nil, exitcode.Newf(exitcode.Usage, "--weight-expression-file needs a path (or \"-\" for stdin). Nothing was sent")
	}
	text, err := cmdutil.ResolveTextInput("weight-expression", value, file, f.IOStreams.In)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, exitcode.Newf(exitcode.Usage, "the weight expression is blank; give the expression, or use --clear-weight-expression on update to remove it. Nothing was sent")
	}
	return &gqltypes.WeightExpressionInput{Text: text}, nil
}

// weightExpressionWriteError maps a write that carried the expression: the server's code is kept, a worker-session
// refusal keeps its own mapping, and a server older than the expression is told so.
func weightExpressionWriteError(err error) error {
	if api.IsWeightExpressionUnsupported(err) {
		return exitcode.Newf(exitcode.Usage, "this server does not have the weight expression yet (it needs server %s or later); nothing was changed. A write without these flags still works", api.TaskWeightServerFloor)
	}
	return agentWriteError(err)
}

// weightExpressionRawWritten is the JSON the server returned for the expression: the text, or null.
func weightExpressionRawWritten(v *string) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

// writeWeightExpressionWriteLine confirms what the SERVER returned for a write that sent the expression: "-" for
// none. A write that did not send it prints nothing.
func writeWeightExpressionWriteLine(w io.Writer, raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	label := "-"
	var text *string
	if err := json.Unmarshal(raw, &text); err == nil && text != nil {
		label = output.SafeCell(*text)
	}
	_, err := fmt.Fprintf(w, "  weight expression: %s\n", label)
	return err
}
