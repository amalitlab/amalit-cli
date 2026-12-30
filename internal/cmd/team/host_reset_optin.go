package team

// `team host reset-opt-in <host-id> on|off` (amalit-cli#4654, the companion of amalit-server#9463 / #9407): sets one
// host's opt-in to the platform-issued worker.reset-context operation through setHostResetContext, and prints the host
// and its new value. It sends exactly {appRef, hostId, enabled} (and the instruction when given), reads nothing first and
// switches nothing else on; a refusal prints the server's code and message as returned and is never retried. Switching it
// on for a real host is not this command's business: each host step needs its own register row (hadron-internal#228).

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// hostResetOptInDTO is the server's answer as returned: the host and its new value.
type hostResetOptInDTO struct {
	HostID  string `json:"hostId"`
	Enabled bool   `json:"enabled"`
}

func newCmdTeamHostResetOptIn(f *cmdutil.Factory) *cobra.Command {
	var instructionRaw string
	cmd := &cobra.Command{
		Use:   "reset-opt-in <host-id> on|off [--instruction <kind>:<ref>]",
		Short: "Set whether a host carries out context resets, as the App's manager",
		Long: `Set one host's opt-in to the platform-issued worker.reset-context operation: "on"
lets the host carry out context resets for the App's workers, "off" stops it. It
prints the host and its new value; --json prints that answer as returned,
{hostId, enabled}.

The command sends the one request and nothing else: it does not read the host
first, does not switch anything else on and is not retried. A refusal prints the
server's code and message as returned. Switching it on for a real host is a
recorded step of its own, not something to try out here.

Needs a server that has setHostResetContext. An older server refuses it with
one line, and nothing is changed.

` + hostSetupWriteHelp,
		Example: `  amalit team host reset-opt-in my-host on
  amalit team host reset-opt-in my-host off --json`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			hostID := strings.TrimSpace(args[0])
			if !hostSetupHostIDRe.MatchString(hostID) {
				return exitcode.Newf(exitcode.Usage, "<host-id> is a host id: letters, digits, \".\", \"_\", \":\" or \"-\", up to 128 characters; the value given is not shown")
			}
			var enabled bool
			switch strings.TrimSpace(args[1]) {
			case "on":
				enabled = true
			case "off":
			default:
				return exitcode.Newf(exitcode.Usage, "the second argument is on or off")
			}
			claim, instructed, err := staffingInstruction(cmd, f, instructionRaw)
			if err != nil {
				return err
			}
			scope, client, err := hostSetupScope(cmd, f)
			if err != nil {
				return err
			}
			input := gen.SetHostResetContextInput{AppRef: scope.Ref, HostId: hostID, Enabled: enabled}
			ctx := cmd.Context()
			var got *hostResetOptInDTO
			if claim == nil {
				resp, err := gen.TeamHostResetOptIn(ctx, client, &input)
				if err != nil {
					return hostResetOptInError(err)
				}
				if resp != nil && resp.SetHostResetContext != nil {
					got = &hostResetOptInDTO{HostID: resp.SetHostResetContext.HostId, Enabled: resp.SetHostResetContext.Enabled}
				}
			} else {
				ictx, _, err := instructed(ctx, "", scope.Ref)
				if err != nil {
					return err
				}
				resp, err := gen.TeamHostResetOptInInstructed(ictx, client, &input, claim)
				if err != nil {
					return hostResetOptInError(err)
				}
				if resp != nil && resp.SetHostResetContext != nil {
					got = &hostResetOptInDTO{HostID: resp.SetHostResetContext.HostId, Enabled: resp.SetHostResetContext.Enabled}
				}
			}
			// The answer is the outcome: without it the value is unknown, and the write is not repeated.
			if got == nil || got.HostID == "" {
				return exitcode.Newf(exitcode.Error, "server returned no answer; outcome unknown, check the host before retrying")
			}
			d := *got
			label := lazyAppLabel(ctx, f, scope)
			return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
				state := "off"
				if d.Enabled {
					state = "on"
				}
				_, err := fmt.Fprintf(w, "app: %s\n✓ host %s reset opt-in is now %s\n", label(), output.SafeCell(d.HostID), state)
				return err
			})
		},
	}
	cmd.Flags().StringVar(&instructionRaw, "instruction", "", instructionFlagUsage)
	return cmd
}

// hostResetOptInError maps a refusal keeping the server's code. A server older than amalit-server#9463 refuses the
// mutation at validation: that parsed rejection, never a message string, is the one-line refusal. graphql-js answers it
// with the field error AND one unknown-type error for each of the document's own variable types (amalit-cli#4664), so
// the input type and the instruction type are named here.
func hostResetOptInError(err error) error {
	if api.IsUnknownTypeFieldWithInputs(err, "Mutation", "setHostResetContext", "SetHostResetContextInput", "ActInstructionInput") {
		return exitcode.Newf(exitcode.Error, "this server does not have setHostResetContext (amalit-server#9463): nothing was changed")
	}
	return api.MapErrorKeepingCode(err)
}
