package channel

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

// Adding, removing and changing another member's row (cli#4615 slice C; spec cor:dmo:090:00). The CLI decides
// nothing about who may: the server answers, and every refusal goes through api.MapError. A member id that
// belongs to another Channel, or to nobody, is the server's refusal, never a CLI guess. A person or Worker ref is
// passed through unexamined (an email is the server's URN_NOT_QUALIFIED).

// parseNotify turns --notify into the wire enum, loudly: an unknown word is a usage error, never a guess.
func parseNotify(s string) (*gen.ChannelNotify, error) {
	var n gen.ChannelNotify
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "all":
		n = gen.ChannelNotifyAll
	case "mentions":
		n = gen.ChannelNotifyMentions
	case "none":
		n = gen.ChannelNotifyNone
	default:
		return nil, exitcode.Newf(exitcode.Usage, "--notify %q is not one of all, mentions, none", s)
	}
	return &n, nil
}

// triState returns a pointer to the flag's value when it was given, and nil when it was not: nil is omitted on
// the wire (preserve, or the server's default), which is not the same as false.
func triState(cmd *cobra.Command, name string, v bool) *bool {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	return &v
}

func notifyFlag(cmd *cobra.Command, v string) (*gen.ChannelNotify, error) {
	if !cmd.Flags().Changed("notify") {
		return nil, nil
	}
	return parseNotify(v)
}

// writeVars are the variables a write would send, by the names the server uses, for --dry-run. Only the fields
// that would go on the wire are in it.
func writeVars(kv ...any) map[string]any {
	m := map[string]any{}
	for i := 0; i+1 < len(kv); i += 2 {
		switch v := kv[i+1].(type) {
		case *bool:
			if v != nil {
				m[kv[i].(string)] = *v
			}
		case *gen.ChannelNotify:
			if v != nil {
				m[kv[i].(string)] = string(*v)
			}
		case string:
			if v != "" {
				m[kv[i].(string)] = v
			}
		}
	}
	return m
}

func printMemberRow(f *cmdutil.Factory, row membershipDTO, verb string) error {
	return output.Write(f.IOStreams, f.JSON, row, func(w io.Writer) error {
		note := ""
		if !row.Active {
			note += ", paused"
		}
		if !row.CanPost {
			note += ", cannot post"
		}
		_, err := fmt.Fprintf(w, "✓ %s %s in channel %s (member id %s%s)\n", verb, row.Member.cell(), output.SafeCell(row.Channel.Name), output.SafeCell(row.ID), note)
		return err
	})
}

func newCmdMemberAdd(f *cmdutil.Factory) *cobra.Command {
	var user, worker, notify string
	var canPost, dryRun bool
	cmd := &cobra.Command{
		Use:   "add <channel> (--user <ref> | --worker <ref>)",
		Short: "Add a person or a Worker to a Channel",
		Long: `Add a person or a Worker to a Channel and print the membership row, including its member id
(which "member rm" and "member update" take).

Exactly one of --user and --worker (exit 2 otherwise, nothing sent). --user takes a
user id, a handle or hrn:user:<handle>; an email is refused by the server. The refs
are passed through as typed.

Who may add is the server's rule, and the CLI checks none of it: you need to be able
to write the Channel's host memory; a person must be able to read it and is added
unable to post if they can only read it; in a private memory only Workers, or the
owner, may be added. Adding a member whose row was removed restores it.

--can-post and --notify are sent only when given: omitted means the server's default.
--can-post=false says so explicitly. --notify is all, mentions or none.

A busy or racing server answers CHANNEL_MEMBER_BUSY or CHANNEL_MEMBER_RESTORE_RACE
(exit 7): nothing was written, and running the command again is safe.

--dry-run prints the operation and variables it would send and sends nothing.`,
		Example: `  amalit channel member add hrn:node:acme.com:team-shared:chats:team --user holger
  amalit channel member add 01a0a702033c7099b23cbd358cd0c269 --worker dara --notify mentions
  amalit channel member add hrn:node:acme.com:team-shared:chats:team --user holger --can-post=false --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Every usage refusal comes before the client: none may depend on being signed in, or send anything.
			// Changed, not == "": --user="$UNSET" is passed-and-empty, and must not read as absent.
			uSet, wSet := cmd.Flags().Changed("user"), cmd.Flags().Changed("worker")
			if uSet == wSet {
				return exitcode.Newf(exitcode.Usage, "give exactly one of --user and --worker")
			}
			if (uSet && strings.TrimSpace(user) == "") || (wSet && strings.TrimSpace(worker) == "") {
				return exitcode.Newf(exitcode.Usage, "--user and --worker need a value; an empty one is refused (is a variable unset?)")
			}
			n, err := notifyFlag(cmd, notify)
			if err != nil {
				return err
			}
			cp := triState(cmd, "can-post", canPost)
			vars := writeVars("channelRef", args[0], "userRef", user, "workerRef", worker, "canPost", cp, "notify", n)
			if dryRun {
				return printDryRun(f, "addChannelMember", vars)
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.AddChannelMember(cmd.Context(), client, args[0], nilIfEmpty(user), nilIfEmpty(worker), cp, n)
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || resp.AddChannelMember == nil || resp.AddChannelMember.Channel == nil {
				return exitcode.Newf(exitcode.Error, "the server returned no membership for addChannelMember; not reporting an add")
			}
			m := resp.AddChannelMember
			row := membershipDTO{memberDTO: memberFrom(m.ChannelMemberCore), Channel: channelRef(m.Channel.Id, m.Channel.Name, m.Channel.ChatRootUrn)}
			return printMemberRow(f, row, "added")
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "the person to add: user id, handle or hrn:user:<handle>")
	cmd.Flags().StringVar(&worker, "worker", "", "the Worker to add: Worker id or ref")
	cmd.Flags().BoolVar(&canPost, "can-post", false, "whether they may post (--can-post=false to say no; omitted = the server's default)")
	cmd.Flags().StringVar(&notify, "notify", "", "what notifies them: all, mentions or none (omitted = the server's default)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the operation and variables it would send, and send nothing")
	return cmd
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func newCmdMemberRm(f *cmdutil.Factory) *cobra.Command {
	var yes, dryRun bool
	cmd := &cobra.Command{
		Use:   "rm <member-id>",
		Short: "Remove a member row from a Channel",
		Long: `Remove a member row by its member id (printed by "member add", "join" and "member list"). Your
own row, or anyone's if you can write the host memory. The row keeps its read mark, and
adding or joining again restores it.

Removing is reversible, so it asks for confirmation on a terminal and needs --yes anywhere
else (exit 2, nothing sent). A member id from another Channel, or one that does not exist,
is the server's refusal, not a CLI guess. A server answer of false is exit 4, never a
success.

A busy server answers CHANNEL_MEMBER_BUSY (exit 7): nothing was written, and running the
command again is safe.

--dry-run prints the operation and variables it would send, sends nothing, and needs no --yes.`,
		Example: `  amalit channel member rm 01a0a702033c7099b23cbd358cd0c269 --yes
  amalit channel member rm 01a0a702033c7099b23cbd358cd0c269 --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRun {
				return printDryRun(f, "removeChannelMember", map[string]any{"memberId": args[0]})
			}
			if err := cmdutil.Confirm(f.IOStreams, yes, fmt.Sprintf("Remove member %s from its Channel? Adding or joining again restores the row.", output.SafeCell(args[0]))); err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.RemoveChannelMember(cmd.Context(), client, args[0])
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || !resp.RemoveChannelMember {
				return exitcode.Newf(exitcode.NotFound, "nothing was removed: no such member row (the id given is not shown)")
			}
			dto := map[string]string{"ref": args[0], "status": "removed"}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ removed member %s\n", output.SafeCell(args[0]))
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the operation and variables it would send, and send nothing")
	return cmd
}

func newCmdMemberUpdate(f *cmdutil.Factory) *cobra.Command {
	var notify string
	var active, canPost, dryRun bool
	cmd := &cobra.Command{
		Use:   "update <member-id> [--active[=false]] [--can-post[=false]] [--notify all|mentions|none]",
		Short: "Change a member's row: pause, posting, notifications",
		Long: `Change a member row by its member id and print the row as it stands. At least one of
--active, --can-post and --notify (exit 2 otherwise, nothing sent); a flag left out is
preserved, so --active=false and --can-post=false are sent as false, not dropped.

--active=false pauses the member. Who may end a pause is the server's rule, and the CLI
makes no claim about it: the server decides, and a refusal (CHANNEL_MEMBER_PAUSED, exit 5)
leaves the row as it was. Leaving and joining again keeps a pause.

Who may change a row is the server's rule too: the member on their own row, or anyone who
can write the host memory; a person who cannot write it cannot give themselves --can-post.
notify and lastSeenSeq are blank on anyone else's row.

A busy server answers CHANNEL_MEMBER_BUSY (exit 7): nothing was written, and running the
command again is safe.

--dry-run prints the operation and variables it would send and sends nothing.`,
		Example: `  amalit channel member update 01a0a702033c7099b23cbd358cd0c269 --active=false
  amalit channel member update 01a0a702033c7099b23cbd358cd0c269 --can-post --notify mentions
  amalit channel member update 01a0a702033c7099b23cbd358cd0c269 --notify none --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := notifyFlag(cmd, notify)
			if err != nil {
				return err
			}
			a, cp := triState(cmd, "active", active), triState(cmd, "can-post", canPost)
			if a == nil && cp == nil && n == nil {
				return exitcode.Newf(exitcode.Usage, "give at least one of --active, --can-post and --notify")
			}
			if dryRun {
				vars := writeVars("active", a, "canPost", cp, "notify", n)
				vars["memberId"] = args[0]
				return printDryRun(f, "updateChannelMember", vars)
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.UpdateChannelMember(cmd.Context(), client, args[0], a, cp, n)
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || resp.UpdateChannelMember == nil || resp.UpdateChannelMember.Channel == nil {
				return exitcode.Newf(exitcode.Error, "the server returned no membership for updateChannelMember; not reporting an update")
			}
			m := resp.UpdateChannelMember
			row := membershipDTO{memberDTO: memberFrom(m.ChannelMemberCore), Channel: channelRef(m.Channel.Id, m.Channel.Name, m.Channel.ChatRootUrn)}
			return printMemberRow(f, row, "updated")
		},
	}
	cmd.Flags().BoolVar(&active, "active", false, "set the member active (--active=false pauses them; the server decides who may end a pause)")
	cmd.Flags().BoolVar(&canPost, "can-post", false, "set whether they may post (--can-post=false to say no)")
	cmd.Flags().StringVar(&notify, "notify", "", "what notifies them: all, mentions or none")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the operation and variables it would send, and send nothing")
	return cmd
}
