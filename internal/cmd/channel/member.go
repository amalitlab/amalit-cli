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

// Channel membership reads (cli#4615 slice A; spec cor:dmo:090:00). The CLI decides nothing about who may see
// what: the server's gates answer, and its refusals go through api.MapError.

// memberPageSize is the page asked for; paging stops on hasNextPage, never on a short page (the server leaves
// rows out after paging, so a page can be shorter than asked).
const memberPageSize = 50

// maxMemberPages bounds a server that keeps answering hasNextPage with a cursor that does not advance.
const maxMemberPages = 10000

// memberWho names the person or Worker a membership row is.
type memberWho struct {
	Kind        string  `json:"kind"` // "user", "worker", or "unknown" when the row names neither (cli#4755)
	Handle      *string `json:"handle"`
	ID          *string `json:"id"`
	Name        *string `json:"name"`
	DisplayName string  `json:"displayName"`
}

// channelRefDTO names the Channel a row belongs to.
type channelRefDTO struct {
	ID      string  `json:"id"`
	Address *string `json:"address"`
	Name    string  `json:"name"`
}

// memberDTO is the stable --json shape of one membership. notify and lastSeenSeq are null on anyone else's row
// (server#9213): null means "not yours to see", and the text table leaves the cell blank, never "none".
type memberDTO struct {
	ID          string    `json:"id"`
	Active      bool      `json:"active"`
	CanPost     bool      `json:"canPost"`
	CreatedAt   string    `json:"createdAt"`
	Member      memberWho `json:"member"`
	Notify      *string   `json:"notify"`
	LastSeenSeq *int      `json:"lastSeenSeq"`
}

// membershipDTO is a membership with the Channel it is in (mine, membership).
type membershipDTO struct {
	memberDTO
	Channel channelRefDTO `json:"channel"`
}

func memberFrom(m gen.ChannelMemberCore) memberDTO {
	d := memberDTO{ID: m.Id, Active: m.Active, CanPost: m.CanPost, CreatedAt: m.CreatedAt, LastSeenSeq: m.LastSeenSeq}
	if m.Notify != nil {
		s := string(*m.Notify)
		d.Notify = &s
	}
	switch {
	case m.User != nil:
		h := m.User.Handle
		d.Member = memberWho{Kind: "user", Handle: &h, DisplayName: m.User.DisplayName}
	case m.Worker != nil:
		id := m.Worker.Id
		d.Member = memberWho{Kind: "worker", ID: &id, Name: m.Worker.Name, DisplayName: m.Worker.DisplayName}
	default:
		// Neither a person nor a Worker: said, not left as an empty kind and a blank cell (cli#4755).
		d.Member = memberWho{Kind: "unknown"}
	}
	return d
}

func channelRef(id, name string, address *string) channelRefDTO {
	return channelRefDTO{ID: id, Name: name, Address: address}
}

func (m memberWho) cell() string {
	label := m.DisplayName
	if m.Kind == "user" && m.Handle != nil && *m.Handle != "" && *m.Handle != m.DisplayName {
		label = m.DisplayName + " (@" + *m.Handle + ")"
	}
	return output.SafeCell(label)
}

func blankIfNil(s *string) string {
	if s == nil {
		return ""
	}
	return output.SafeCell(strings.ToLower(*s))
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func addressCell(a *string) string {
	if a == nil || *a == "" {
		return "—"
	}
	return output.SafeCell(*a)
}

// skippedNote says, on stderr, that rows the server answered were left out because they could not be shown (cli#4755): never a
// silent drop. what names the rows, why the reason.
func skippedNote(w io.Writer, n int, what, why string) {
	if n > 0 {
		fmt.Fprintf(w, "note: %d %s left out: %s\n", n, what, why)
	}
}

// unknownKindNote says, on stderr, that rows were shown with kind "unknown" (neither a person nor a Worker), like the rows left
// out are counted (cli#4759). The rows stay in the output.
func unknownKindNote(w io.Writer, n int) {
	if n > 0 {
		fmt.Fprintf(w, "note: %d row(s) name neither a person nor a Worker and are shown with kind \"unknown\"\n", n)
	}
}

func countUnknown(kinds ...string) int {
	n := 0
	for _, k := range kinds {
		if k == "unknown" {
			n++
		}
	}
	return n
}

// unknownChannel is the one exit-4 refusal for a Channel ref the server cannot resolve, in `membership` and `member list`
// alike (cli#4755). The ref is not echoed.
func unknownChannel() error {
	return exitcode.Newf(exitcode.NotFound, "no Channel is readable here (the id or address given is not shown)")
}

// nextCursor refuses a page that claims more but gives no way forward, instead of looping or stopping short.
func nextCursor(has bool, end, prev *string) (*string, bool, error) {
	if !has {
		return nil, false, nil
	}
	if end == nil || *end == "" || (prev != nil && *prev == *end) {
		return nil, false, exitcode.Newf(exitcode.Error, "the server said more rows follow but gave no new cursor; stopping rather than showing a partial list as the whole")
	}
	return end, true, nil
}

func newCmdMine(f *cmdutil.Factory) *cobra.Command {
	var ownerApp string
	cmd := &cobra.Command{
		Use:   "mine",
		Short: "List the Channels you are a member of",
		Long: `List your own Channel memberships, oldest first, in Channels you can still read.

Narrow with --owner-app (an App id or URN). Paged to exhaustion. Membership
never grants reading or writing; the host memory's gates still decide both.

A Channel whose host memory is sealed is dropped by the server's filter, so it
is not listed. A row the server answers without its Channel is left out and
counted: a note on stderr, and "skipped" in --json. A row whose member is
neither a person nor a Worker is shown with kind "unknown" and counted too: a
note on stderr, and "unknownKind" in --json (present only when there is one).

NOTIFY is your own setting. The server shows it only on your own row.`,
		Example: `  amalit channel mine
  amalit channel mine --owner-app hrn:app:acme.com:support --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			var appRef *string
			if ownerApp != "" {
				appRef = &ownerApp
			}
			first := memberPageSize
			rows := []membershipDTO{}
			skipped := 0
			var after *string
			for page := 0; ; page++ {
				if page >= maxMemberPages {
					return exitcode.Newf(exitcode.Error, "too many pages of memberships; stopping")
				}
				resp, err := gen.MyChannels(cmd.Context(), client, after, appRef, &first)
				if err != nil {
					return api.MapError(err)
				}
				if resp == nil {
					return exitcode.Newf(exitcode.Error, "the server returned no answer for myChannels")
				}
				for _, it := range resp.MyChannels.Items {
					if it == nil || it.Channel == nil {
						skipped++ // counted and noted below, never dropped silently (cli#4755)
						continue
					}
					rows = append(rows, membershipDTO{memberDTO: memberFrom(it.ChannelMemberCore), Channel: channelRef(it.Channel.Id, it.Channel.Name, it.Channel.ChatRootUrn)})
				}
				next, more, err := nextCursor(resp.MyChannels.HasNextPage, resp.MyChannels.EndCursor, after)
				if err != nil {
					return err
				}
				if !more {
					break
				}
				after = next
			}
			skippedNote(f.IOStreams.ErrOut, skipped, "membership(s)", "the server answered no Channel for them")
			kinds := make([]string, 0, len(rows))
			for _, r := range rows {
				kinds = append(kinds, r.Member.Kind)
			}
			unknown := countUnknown(kinds...)
			unknownKindNote(f.IOStreams.ErrOut, unknown)
			out := struct {
				Memberships []membershipDTO `json:"memberships"`
				Skipped     int             `json:"skipped,omitempty"`     // additive (cli#4755): present only when rows were left out
				UnknownKind int             `json:"unknownKind,omitempty"` // additive (cli#4759): rows shown with kind "unknown"
			}{rows, skipped, unknown}
			return output.Write(f.IOStreams, f.JSON, out, func(w io.Writer) error {
				t := output.NewTable(w, "CHANNEL", "ADDRESS", "ACTIVE", "CAN POST", "NOTIFY")
				for _, r := range rows {
					t.Row(output.SafeCell(r.Channel.Name), addressCell(r.Channel.Address), yesNo(r.Active), yesNo(r.CanPost), blankIfNil(r.Notify))
				}
				return t.Flush()
			})
		},
	}
	cmd.Flags().StringVar(&ownerApp, "owner-app", "", "only Channels of this App (ID or URN)")
	return cmd
}

func newCmdMembership(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "membership <id|address>",
		Short: "Show your own membership in a Channel",
		Long: `Show your own row in one Channel: whether it is active, whether you can post,
and your notification setting.

Not being a member is an answer, not an error: it exits 0 and --json prints
{"member":false,"membership":null}, so a script can branch on it. That null
means you are not a member of a Channel you can read. A Channel that does not
exist, or that you cannot read, is not that answer: the server refuses it as
not found, and this command exits 4.
A third answer is a Channel you can read whose host memory is encrypted and
closed: the server refuses with SESSION_EXPIRED, which is neither the null nor
not found, and this command exits 3 with that error (open the memory's
encryption session and run it again).
A membership the server answers without its Channel is not "not a member"
either: --json adds "unreadable": true and the text says so, so a script checks
"unreadable" before it reads "member".`,
		Example: `  amalit channel membership hrn:node:acme.com:team-shared:chats:team
  amalit channel membership 01a0a702033c7099b23cbd358cd0c269 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.MyChannelMembership(cmd.Context(), client, args[0])
			if err != nil {
				mapped := api.MapError(err)
				if exitcode.FromError(mapped) == exitcode.NotFound {
					return api.WithServerCode(unknownChannel(), err)
				}
				return mapped
			}
			type answer struct {
				Member     bool           `json:"member"`
				Membership *membershipDTO `json:"membership"`
				Unreadable bool           `json:"unreadable,omitempty"` // additive (cli#4755): a membership came back without its Channel
			}
			a := answer{}
			if resp != nil && resp.MyChannelMembership != nil {
				if resp.MyChannelMembership.Channel != nil {
					m := resp.MyChannelMembership
					a.Member = true
					a.Membership = &membershipDTO{memberDTO: memberFrom(m.ChannelMemberCore), Channel: channelRef(m.Channel.Id, m.Channel.Name, m.Channel.ChatRootUrn)}
				} else {
					a.Unreadable = true
				}
			}
			return output.Write(f.IOStreams, f.JSON, a, func(w io.Writer) error {
				if a.Unreadable {
					_, err := fmt.Fprintln(w, "the server answered a membership without its Channel, so it is not shown: this is not the same as not being a member")
					return err
				}
				if a.Membership == nil {
					_, err := fmt.Fprintln(w, "not a member of this Channel")
					return err
				}
				m := a.Membership
				t := output.NewTable(w, "FIELD", "VALUE")
				t.Row("channel", output.SafeCell(m.Channel.Name))
				t.Row("address", addressCell(m.Channel.Address))
				t.Row("member id", output.SafeCell(m.ID))
				t.Row("active", yesNo(m.Active))
				t.Row("can post", yesNo(m.CanPost))
				t.Row("notify", blankIfNil(m.Notify))
				return t.Flush()
			})
		},
	}
	return cmd
}

func newCmdMember(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "member <command>",
		Short: "Work with a Channel's members",
		Long: `Work with the members of a Channel.

"member list" shows who belongs to a Channel. A person shows as a handle and a
display name; a Worker as its name. Membership never grants reading or writing.`,
	}
	cmd.AddCommand(newCmdMemberList(f))
	cmd.AddCommand(newCmdMemberAdd(f))
	cmd.AddCommand(newCmdMemberRm(f))
	cmd.AddCommand(newCmdMemberUpdate(f))
	return cmd
}

func newCmdMemberList(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list <id|address>",
		Aliases: []string{"ls"},
		Short:   "List the members of a Channel",
		Long: `List who belongs to a Channel, oldest first, paged to exhaustion.

The server's gate is the host memory's read gate, the one that lets you read
the Channel. Removed members are left out, and so is a Worker whose Agent is
not installed and licensed in its App; a page can be shorter than asked, and
this command keeps going until the server says there is no next page.

NOTIFY and LAST SEEN are each member's own; the server shows them only on your
own row, so they are blank on everyone else's (blank means not yours to see,
not "none").

A row naming neither a person nor a Worker is shown with kind "unknown" and
counted: a note on stderr, and "unknownKind" in --json (present only when there
is one).

While the Channel's host memory is encrypted and closed, the server refuses
(SESSION_EXPIRED) and this command exits non-zero with that error. It never
prints an empty list as if the Channel had no members.`,
		Example: `  amalit channel member list hrn:node:acme.com:team-shared:chats:team
  amalit channel member list 01a0a702033c7099b23cbd358cd0c269 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			first := memberPageSize
			members := []memberDTO{}
			skipped := 0
			var ch channelRefDTO
			var after *string
			for page := 0; ; page++ {
				if page >= maxMemberPages {
					return exitcode.Newf(exitcode.Error, "too many pages of members; stopping")
				}
				resp, err := gen.ChannelMembers(cmd.Context(), client, args[0], after, &first)
				if err != nil {
					return api.MapError(err)
				}
				if resp == nil || resp.Channel == nil {
					return unknownChannel()
				}
				if resp.Channel.Members == nil {
					// A null with no error is not "no members": say so rather than print an empty list.
					return exitcode.Newf(exitcode.Error, "the server returned no member list for this Channel (no error was given); not showing an empty list")
				}
				ch = channelRef(resp.Channel.Id, resp.Channel.Name, resp.Channel.ChatRootUrn)
				for _, it := range resp.Channel.Members.Items {
					if it == nil {
						skipped++ // counted and noted below, never dropped silently (cli#4755)
						continue
					}
					members = append(members, memberFrom(it.ChannelMemberCore))
				}
				next, more, err := nextCursor(resp.Channel.Members.HasNextPage, resp.Channel.Members.EndCursor, after)
				if err != nil {
					return err
				}
				if !more {
					break
				}
				after = next
			}
			skippedNote(f.IOStreams.ErrOut, skipped, "empty member row(s)", "the server answered null for them")
			kinds := make([]string, 0, len(members))
			for _, m := range members {
				kinds = append(kinds, m.Member.Kind)
			}
			unknown := countUnknown(kinds...)
			unknownKindNote(f.IOStreams.ErrOut, unknown)
			out := struct {
				Channel     channelRefDTO `json:"channel"`
				Members     []memberDTO   `json:"members"`
				Skipped     int           `json:"skipped,omitempty"`     // additive (cli#4755): present only when rows were left out
				UnknownKind int           `json:"unknownKind,omitempty"` // additive (cli#4759): rows shown with kind "unknown"
			}{ch, members, skipped, unknown}
			return output.Write(f.IOStreams, f.JSON, out, func(w io.Writer) error {
				t := output.NewTable(w, "MEMBER", "KIND", "MEMBERSHIP ID", "ACTIVE", "CAN POST", "NOTIFY", "LAST SEEN")
				for _, m := range members {
					seen := ""
					if m.LastSeenSeq != nil {
						seen = fmt.Sprint(*m.LastSeenSeq)
					}
					t.Row(m.Member.cell(), m.Member.Kind, output.SafeCell(m.ID), yesNo(m.Active), yesNo(m.CanPost), blankIfNil(m.Notify), seen)
				}
				return t.Flush()
			})
		},
	}
	return cmd
}
