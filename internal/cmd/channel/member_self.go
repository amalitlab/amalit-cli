package channel

import (
	"fmt"
	"io"
	"sort"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// Joining and leaving a Channel yourself (cli#4615 slice B; spec cor:dmo:090:00). The CLI decides nothing about
// who may: the server answers (a Worker never joins by itself, a private memory admits only its owner, a person
// who cannot write the host memory is refused), and every refusal goes through api.MapError.

// memberStatusDTO is what `member rm` and `leave` print on success: the ref as typed and what became of it (cli#4770; it
// prints the same JSON the map of the same two keys did).
type memberStatusDTO struct {
	Ref    string `json:"ref"`
	Status string `json:"status"`
}

// dryRunDTO is what a --dry-run prints in place of sending a write: the operation and the variables it would
// have sent. Nothing is requested, so there is no answer to show.
type dryRunDTO struct {
	DryRun    bool           `json:"dryRun"`
	Operation string         `json:"operation"`
	Variables map[string]any `json:"variables"`
}

func printDryRun(f *cmdutil.Factory, op string, vars map[string]any) error {
	d := dryRunDTO{DryRun: true, Operation: op, Variables: vars}
	return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "dry run: would send %s", op)
		if err != nil {
			return err
		}
		keys := make([]string, 0, len(vars))
		for k := range vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if _, err := fmt.Fprintf(w, " %s=%s", k, output.SafeCell(fmt.Sprint(vars[k]))); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintln(w)
		return err
	})
}

func newCmdJoin(f *cmdutil.Factory) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "join <id|address>",
		Short: "Join a Channel yourself",
		Long: `Join a Channel as yourself and print the membership row, including its member id.

Who may join is the server's rule, and the CLI checks none of it: you need to
be able to write the Channel's host memory (reading it is not enough), in a
private memory only its owner may join, and a Worker never joins by itself.
Joining again is a no-op that returns your row. After leaving, or after a
removal by anyone, joining restores the row and keeps the read mark.

Membership never grants reading or writing; the host memory's gates still
decide both.

A busy or racing server answers CHANNEL_MEMBER_BUSY or CHANNEL_MEMBER_RESTORE_RACE
(exit 7): nothing was written, and running the command again is safe.

--dry-run prints the operation and variables it would send and sends nothing.`,
		Example: `  amalit channel join hrn:node:acme.com:team-shared:chats:team
  amalit channel join 01a0a702033c7099b23cbd358cd0c269 --json
  amalit channel join hrn:node:acme.com:team-shared:chats:team --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRun {
				return printDryRun(f, "joinChannel", map[string]any{"channelRef": args[0]})
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.JoinChannel(cmd.Context(), client, args[0])
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || resp.JoinChannel == nil || resp.JoinChannel.Channel == nil {
				return exitcode.Newf(exitcode.Error, "the server returned no membership for joinChannel; not reporting a join")
			}
			m := resp.JoinChannel
			row := membershipDTO{memberDTO: memberFrom(m.ChannelMemberCore), Channel: channelRef(m.Channel.Id, m.Channel.Name, m.Channel.ChatRootUrn)}
			return output.Write(f.IOStreams, f.JSON, row, func(w io.Writer) error {
				note := ""
				if !row.Active {
					note += ", paused"
				}
				if !row.CanPost {
					note += ", cannot post"
				}
				_, err := fmt.Fprintf(w, "✓ joined channel %s (member id %s%s)\n", output.SafeCell(row.Channel.Name), output.SafeCell(row.ID), note)
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the operation and variables it would send, and send nothing")
	return cmd
}

func newCmdLeave(f *cmdutil.Factory) *cobra.Command {
	var yes, dryRun bool
	cmd := &cobra.Command{
		Use:   "leave <id|address>",
		Short: "Leave a Channel you are a member of",
		Long: `Leave a Channel. Your row keeps its read mark, and "channel join" restores it.

Leaving is reversible by joining, so it asks for confirmation on a terminal and
needs --yes anywhere else (exit 2, nothing sent). The server says leaving and
joining again keeps a pause (updateChannelMember), so leaving does not end one.

NOT_CHANNEL_MEMBER, and a server answer of false, are exit 4: you were not a
member, so nothing was left. Neither is reported as success.

A busy server answers CHANNEL_MEMBER_BUSY (exit 7): nothing was written, and
running the command again is safe.

--dry-run prints the operation and variables it would send, sends nothing, and
needs no --yes.`,
		Example: `  amalit channel leave hrn:node:acme.com:team-shared:chats:team --yes
  amalit channel leave 01a0a702033c7099b23cbd358cd0c269 --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRun {
				return printDryRun(f, "leaveChannel", map[string]any{"channelRef": args[0]})
			}
			// Refuse (or ask) before building the client: the usage refusal must not depend on being signed in.
			if err := cmdutil.Confirm(f.IOStreams, yes, fmt.Sprintf("Leave channel %s? Joining again restores your membership.", output.SafeCell(args[0]))); err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.LeaveChannel(cmd.Context(), client, args[0])
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || !resp.LeaveChannel {
				return exitcode.Newf(exitcode.NotFound, "nothing was left: you are not a member of this Channel, or it is not readable (the id or address given is not shown)")
			}
			dto := memberStatusDTO{Ref: args[0], Status: "left"}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ left channel %s\n", output.SafeCell(args[0]))
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the operation and variables it would send, and send nothing")
	return cmd
}
