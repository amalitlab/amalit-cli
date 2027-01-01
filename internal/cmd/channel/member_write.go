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
// nothing about who may: the server answers, and every refusal goes through api.MapError. rm and update send the
// member id alone, with no Channel, so the id selects its row in whichever Channel it belongs to: the server
// refuses an unknown id or a row the caller may not change, and cannot tell a pasted id from the one meant. A
// person or Worker ref is passed through unexamined (an email is the server's URN_NOT_QUALIFIED).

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

// channelFlagUsage is the help of --channel on `member rm` and `member update` (cli#4770).
const channelFlagUsage = "advisory check: refuse (exit 4, nothing written) unless the member id is listed in this Channel (id or address); the server stays the authority"

// writtenDTO is the row a write answers with. The server refuses a write in a Channel the caller cannot read (the same
// not-found as a missing one, amalit-server#9905), so a row answered without its Channel is not a case a real server
// produces; it is an error (channelMissing), not a row with a missing Channel (cli#4770).
type writtenDTO struct {
	memberDTO
	Channel channelRefDTO `json:"channel"`
}

func writtenRow(m gen.ChannelMemberCore, ch channelRefDTO) writtenDTO {
	return writtenDTO{memberDTO: memberFrom(m), Channel: ch}
}

// printMemberRow prints every field --json carries (gate condition 8); notify and lastSeenSeq are blank when null.
func printMemberRow(f *cmdutil.Factory, row writtenDTO, verb string) error {
	return output.Write(f.IOStreams, f.JSON, row, func(w io.Writer) error {
		if _, err := fmt.Fprintf(w, "✓ %s member %s\n", verb, output.SafeCell(row.ID)); err != nil {
			return err
		}
		t := output.NewTable(w, "FIELD", "VALUE")
		t.Row("channel", output.SafeCell(row.Channel.Name))
		t.Row("channel id", output.SafeCell(row.Channel.ID))
		t.Row("address", addressCell(row.Channel.Address))
		t.Row("member id", output.SafeCell(row.ID))
		t.Row("member", row.Member.cell())
		t.Row("kind", row.Member.Kind)
		if row.Member.ID != nil {
			t.Row("worker id", output.SafeCell(*row.Member.ID))
		}
		t.Row("active", yesNo(row.Active))
		t.Row("can post", yesNo(row.CanPost))
		t.Row("notify", blankIfNil(row.Notify))
		seen := ""
		if row.LastSeenSeq != nil {
			seen = fmt.Sprint(*row.LastSeenSeq)
		}
		t.Row("last seen", seen)
		t.Row("created", output.SafeCell(row.CreatedAt))
		return t.Flush()
	})
}

// channelMissing is the error for a write answered without its Channel: the write may have been applied, so it names the
// member id and says where to look the row up (cli#4770).
func channelMissing(op, memberID string) error {
	return exitcode.Newf(exitcode.Error, "the server answered %s for member %s without its Channel, so the row is not shown; the write may have been applied: look it up with `amalit channel member list`", op, output.SafeLine(memberID, 128))
}

// needRef refuses a blank positional (an unset shell variable) as usage, before anything is sent.
func needRef(what, v string) error {
	if strings.TrimSpace(v) == "" {
		return exitcode.Newf(exitcode.Usage, "%s is empty (is a variable unset?)", what)
	}
	return nil
}

func putBool(m map[string]any, k string, v *bool) {
	if v != nil {
		m[k] = *v
	}
}

func putNotify(m map[string]any, k string, v *gen.ChannelNotify) {
	if v != nil {
		m[k] = string(*v)
	}
}

// needYesOffTerminal is the usage refusal of a write that asks for confirmation: off a terminal, without --yes, and not a
// dry run, it is exit 2 with nothing sent (cli#4774). It runs BEFORE the --channel read, so the help's "nothing sent" is true;
// on a terminal the prompt itself still comes after the check, so a doomed write does not ask first.
func needYesOffTerminal(f *cmdutil.Factory, yes, dryRun bool) error {
	if yes || dryRun || f.IOStreams.IsInputTerminal() {
		return nil
	}
	return exitcode.Newf(exitcode.Usage, "refusing to proceed without --yes in non-interactive mode")
}

// channelCheck runs the optional --channel check (cli#4770) when the flag was given, before the dry run and before any
// confirmation, so a doomed write does not ask first. Changed, not != "": --channel="$UNSET" is passed-and-empty, and must
// not read as absent.
func channelCheck(cmd *cobra.Command, f *cmdutil.Factory, channelFlag, memberID string) error {
	if !cmd.Flags().Changed("channel") {
		return nil
	}
	if err := needRef("the --channel value", channelFlag); err != nil {
		return err
	}
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	return checkMemberInChannel(cmd.Context(), client, channelFlag, memberID)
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

--dry-run prints the operation and variables it would send and sends no write; refs are
shown as typed and are not checked, so a dry run cannot tell you a ref would not resolve.`,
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
			if err := needRef("the channel", args[0]); err != nil {
				return err
			}
			cp := triState(cmd, "can-post", canPost)
			// The dry run prints exactly what the real call below sends: one set of variables, built once.
			vars := map[string]any{"channelRef": args[0]}
			if uSet {
				vars["userRef"] = user
			} else {
				vars["workerRef"] = worker
			}
			putBool(vars, "canPost", cp)
			putNotify(vars, "notify", n)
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
			if resp == nil || resp.AddChannelMember == nil {
				return exitcode.Newf(exitcode.Error, "the server returned no membership for addChannelMember; not reporting an add")
			}
			m := resp.AddChannelMember
			if m.Channel == nil {
				return channelMissing("addChannelMember", m.Id)
			}
			return printMemberRow(f, writtenRow(m.ChannelMemberCore, channelRef(m.Channel.Id, m.Channel.Name, m.Channel.ChatRootUrn)), "added")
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
	var channelFlag string
	var yes, dryRun bool
	cmd := &cobra.Command{
		Use:   "rm <member-id>",
		Short: "Remove a member row from a Channel",
		Long: `Remove a member row by its member id (printed by "member add", "join" and "member list"). Your
own row, or anyone's if you can write the host memory. The row keeps its read mark, and
adding or joining again restores it.

Removing is reversible, so it asks for confirmation on a terminal and needs --yes anywhere
else (exit 2, nothing sent). The member id alone selects the row, in whichever Channel it
belongs to: the request names no Channel, so a wrongly pasted id is a valid target if you
may change that row. Take the id from "member list" or "member add" of the Channel you mean,
or pass --channel <id|address>: the members of that Channel are read first (every page), and an
id that is not listed there is exit 4 with nothing written. It is advisory: the server stays the
authority, and the list leaves out removed members and a Worker whose Agent is not installed and
licensed, so an id it does not show may still be valid for the server. A failed read (an
encrypted host that is closed, no access) is reported as it is and nothing is written.
Without the flag nothing is read.
The server refuses an id that does not exist or a row you may not change. A server answer of
false is exit 4, never a success.

A busy server answers CHANNEL_MEMBER_BUSY (exit 7): nothing was written, and running the
command again is safe.

--dry-run prints the operation and variables it would send, sends no write, and needs no
--yes; the id is shown as typed and is not checked, except that --channel still runs its read
(a read is not a write).`,
		Example: `  amalit channel member rm 01a0a702033c7099b23cbd358cd0c269 --yes
  amalit channel member rm 01a0a702033c7099b23cbd358cd0c269 --dry-run
  amalit channel member rm 01a0a702033c7099b23cbd358cd0c269 --channel hrn:node:acme.com:team-shared:chats:team --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := needRef("the member id", args[0]); err != nil {
				return err
			}
			if err := needYesOffTerminal(f, yes, dryRun); err != nil {
				return err
			}
			if err := channelCheck(cmd, f, channelFlag, args[0]); err != nil {
				return err
			}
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
				return exitcode.Newf(exitcode.NotFound, "the server reported that nothing was removed (the id given is not shown)")
			}
			dto := memberStatusDTO{Ref: args[0], Status: "removed"}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ removed member %s\n", output.SafeCell(args[0]))
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	cmd.Flags().StringVar(&channelFlag, "channel", "", channelFlagUsage)
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the operation and variables it would send, and send no write (with --channel, its one read still runs)")
	return cmd
}

func newCmdMemberUpdate(f *cmdutil.Factory) *cobra.Command {
	var notify, channelFlag string
	var active, canPost, dryRun bool
	cmd := &cobra.Command{
		Use:   "update <member-id> [--active[=false]] [--can-post[=false]] [--notify all|mentions|none] [--channel <id|address>]",
		Short: "Change a member's row: pause, posting, notifications",
		Long: `Change a member row by its member id and print the row as it stands. At least one of
--active, --can-post and --notify (exit 2 otherwise, nothing sent); a flag left out is
preserved, so --active=false and --can-post=false are sent as false, not dropped.

--active=false pauses the member. Who may end a pause is the server's rule, and the CLI
makes no claim about it: the server decides, and a CHANNEL_MEMBER_PAUSED refusal (exit 5)
leaves the row as it was.

Who may change a row is the server's rule too: the member on their own row, or anyone who
can write the host memory; a person who cannot write it cannot give themselves --can-post.
notify and lastSeenSeq are blank on anyone else's row.

A busy server answers CHANNEL_MEMBER_BUSY (exit 7): nothing was written, and running the
command again is safe.

--channel <id|address> is an advisory check for a wrongly pasted member id: the members of that
Channel are read first (every page), and an id that is not listed there is exit 4 with nothing
written; a failed read is reported as it is and nothing is written. The server stays the
authority, and the list leaves out removed members and a Worker whose Agent is not installed and
licensed. Without the flag nothing is read.

--dry-run prints the operation and variables it would send and sends no write; refs are
shown as typed and are not checked (so a dry run cannot tell you a ref would not resolve),
except that --channel still runs its read.`,
		Example: `  amalit channel member update 01a0a702033c7099b23cbd358cd0c269 --active=false
  amalit channel member update 01a0a702033c7099b23cbd358cd0c269 --can-post --notify mentions
  amalit channel member update 01a0a702033c7099b23cbd358cd0c269 --notify none --dry-run
  amalit channel member update 01a0a702033c7099b23cbd358cd0c269 --active=false --channel hrn:node:acme.com:team-shared:chats:team`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := notifyFlag(cmd, notify)
			if err != nil {
				return err
			}
			if err := needRef("the member id", args[0]); err != nil {
				return err
			}
			a, cp := triState(cmd, "active", active), triState(cmd, "can-post", canPost)
			if a == nil && cp == nil && n == nil {
				return exitcode.Newf(exitcode.Usage, "give at least one of --active, --can-post and --notify")
			}
			vars := map[string]any{"memberId": args[0]}
			putBool(vars, "active", a)
			putBool(vars, "canPost", cp)
			putNotify(vars, "notify", n)
			if err := channelCheck(cmd, f, channelFlag, args[0]); err != nil {
				return err
			}
			if dryRun {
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
			if resp == nil || resp.UpdateChannelMember == nil {
				return exitcode.Newf(exitcode.Error, "the server returned no membership for updateChannelMember; not reporting an update")
			}
			m := resp.UpdateChannelMember
			if m.Channel == nil {
				return channelMissing("updateChannelMember", m.Id)
			}
			return printMemberRow(f, writtenRow(m.ChannelMemberCore, channelRef(m.Channel.Id, m.Channel.Name, m.Channel.ChatRootUrn)), "updated")
		},
	}
	cmd.Flags().BoolVar(&active, "active", false, "set the member active (--active=false pauses them; the server decides who may end a pause)")
	cmd.Flags().BoolVar(&canPost, "can-post", false, "set whether they may post (--can-post=false to say no)")
	cmd.Flags().StringVar(&notify, "notify", "", "what notifies them: all, mentions or none")
	cmd.Flags().StringVar(&channelFlag, "channel", "", channelFlagUsage)
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the operation and variables it would send, and send no write (with --channel, its one read still runs)")
	return cmd
}
