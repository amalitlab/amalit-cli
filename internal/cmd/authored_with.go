package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

const authoredHelp = `

--authored-with <task URN or id> and --authored-revision <n> state the task
revision used to author these writes. Pass both or neither; one alone is
refused before any request. When no claim is sent, a worker session is warned,
or refused where the server is set to. The CLI never guesses one. A multi-write command carries the same claim on each node write that accepts
it. This is attested authorship, not verified compliance: the check does not
prove that the task was read or followed.

` + cmdutil.ClaimHelp

// claimCommands are the commands whose node writes carry the claim (cli#3749).
// False: the command reads the flags itself, because session shed parses its own
// command line and reset-context must reset --no-terminal-check on every way out.
// node authoring-check takes the same flags in its own code.
var claimCommands = map[string]bool{
	"node create": true, "node update": true, "node update-batch": true, "node set-properties": true, "node merge": true, "node import": true,
	"replace text": true,
	"spec new":     true, "spec edit": true, "spec replace": true, "spec supersede": true, "spec rescind": true, "spec extract": true,
	"coding preflight create": true, "coding review create": true, "agent tasks create": true, "team session shed": false, "team session reset-context": false,
}

type authoredCommandError struct {
	error
	fromTaskUse bool // the claim was `amalit task use`'s, not typed on this command
}

func (e *authoredCommandError) Unwrap() error { return e.error }

// Install on the assembled tree so validation precedes every command's reads,
// including all scaffold/retirement writes that share the command context.
func installAuthoredWith(root *cobra.Command, f *cmdutil.Factory) {
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		path := strings.TrimPrefix(cmd.CommandPath(), root.Name()+" ")
		if wrap, listed := claimCommands[path]; listed && cmd.RunE != nil {
			cmdutil.AddClaimFlags(cmd.Flags())
			cmd.Long += authoredHelp
			if wrap {
				run := cmd.RunE
				cmd.RunE = func(cmd *cobra.Command, args []string) error {
					claim, fromTaskUse, err := f.Claim(cmd.Context(), cmd.Flags())
					if err != nil {
						return err
					}
					previous := cmd.Context()
					cmd.SetContext(cmdutil.WithAuthoredWith(previous, claim))
					defer cmd.SetContext(previous)
					if err := run(cmd, args); err != nil {
						return &authoredCommandError{err, fromTaskUse}
					}
					return nil
				}
			}
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(root)
}

// authoredRefusalText is the text of a refusal about the claim. When the caller
// did not type the claim, it says where it came from.
func authoredRefusalText(err error) (string, bool) {
	text, ok := claimRefusalText(err)
	var flags *authoredCommandError
	if ok && errors.As(err, &flags) && flags.fromTaskUse {
		text += "\nThe task sent was the one set with `amalit task use`. Set it again after reading the task, or remove it with `amalit task use --clear`."
	}
	return text, ok
}

func claimRefusalText(err error) (string, bool) {
	d := api.AuthoringAttestationDetails(err)
	if d == nil {
		return taskUsedRefusalText(err)
	}
	if d["taskAccess"] != "READABLE" {
		// MapError already concealed nested server text before callers added
		// partial-write status. Keep that status; raw/unmapped presentations
		// must still be replaced, including mixed GraphQL error lists.
		text := humanErrorText(err)
		for _, raw := range api.ServerMessages(err) {
			if raw != "" && strings.Contains(text, raw) {
				return "the authoring task is unreadable or unusable; an owner must fix access or the rule", true
			}
		}
		return text, true
	}
	task, _ := d["task"].(string)
	if task == "" {
		task, _ = d["taskId"].(string)
	}
	msg := humanErrorText(err) + fmt.Sprintf("\nRequired task: %s, revision %v", output.SafeLine(task, 512), d["taskRevision"])
	if load, ok := d["load"].(map[string]any); ok {
		if cli, ok := load["cli"].(string); ok && cli != "" {
			msg += "\nLoad: " + output.SafeLine(cli, 2048)
		}
	}
	var flags *authoredCommandError
	if errors.As(err, &flags) && task != "" && output.SafeLine(task, 512) == task && d["taskRevision"] != nil {
		msg += fmt.Sprintf("\nRetry with: --authored-with %s --authored-revision %v", cmdutil.ShellQuote(task), d["taskRevision"])
	}
	return msg, true
}

// taskUsedRefusalText adds the code of a hadron-server#6623 refusal to the
// server's fixed text and, only on a command that has the flags, what to pass.
// The claim itself is never repeated (cli#3749).
func taskUsedRefusalText(err error) (string, bool) {
	code := api.ClaimRefusalCode(err)
	next := map[string]string{
		"TASK_USED_REQUIRED":          "Pass --authored-with <task> --authored-revision <n>, or --authored-with none --authored-reason <text>. `amalit agent tasks list <agent>` lists your Agent's tasks.",
		"TASK_USED_NOT_IN_LIST":       "--authored-with must name a task on your Agent's list (`amalit agent tasks list <agent>`) or, outside a worker session, a runnable task you can read.",
		"TASK_USED_NONE_NEEDS_REASON": "Add --authored-reason <text>.",
	}[code]
	if next == "" {
		return "", false
	}
	msg := humanErrorText(err) + " (" + code + ")"
	var flags *authoredCommandError
	if errors.As(err, &flags) {
		msg += "\n" + next
	}
	return msg, true
}
