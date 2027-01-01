package channel

import (
	"context"
	"fmt"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// readChannelMembers reads every member of a Channel, paged to exhaustion on hasNextPage (never on a short page), and
// answers the Channel with them. A null member list with no error is not "no members" (it is an error), a Channel the server
// does not resolve is the one exit-4 refusal (unknownChannel), and a failed read is the server's own error. skipped counts the
// null elements it left out. `member list` and the --channel check of `member rm` and `member update` both read through it.
func readChannelMembers(ctx context.Context, client graphql.Client, ref string) (ch channelRefDTO, members []memberDTO, skipped int, err error) {
	first := memberPageSize
	members = []memberDTO{}
	var after *string
	for page := 0; ; page++ {
		if page >= maxMemberPages {
			return ch, nil, 0, exitcode.Newf(exitcode.Error, "too many pages of members; stopping")
		}
		resp, rerr := gen.ChannelMembers(ctx, client, ref, after, &first)
		if rerr != nil {
			return ch, nil, 0, api.MapError(rerr)
		}
		if resp == nil || resp.Channel == nil {
			return ch, nil, 0, unknownChannel()
		}
		if resp.Channel.Members == nil {
			// A null with no error is not "no members": say so rather than print an empty list.
			return ch, nil, 0, exitcode.Newf(exitcode.Error, "the server returned no member list for this Channel (no error was given); not showing an empty list")
		}
		ch = channelRef(resp.Channel.Id, resp.Channel.Name, resp.Channel.ChatRootUrn)
		for _, it := range resp.Channel.Members.Items {
			if it == nil {
				skipped++ // counted and noted by the caller, never dropped silently (cli#4755)
				continue
			}
			members = append(members, memberFrom(it.ChannelMemberCore))
		}
		next, more, nerr := nextCursor(resp.Channel.Members.HasNextPage, resp.Channel.Members.EndCursor, after)
		if nerr != nil {
			return ch, nil, 0, nerr
		}
		if !more {
			return ch, members, skipped, nil
		}
		after = next
	}
}

// checkMemberInChannel is the optional --channel check of `member rm` and `member update` (cli#4770): a safeguard against a
// wrongly pasted member id, since the write itself sends only the id. It is ADVISORY: the server stays the authority on whether
// the write is allowed, and an id the list does not show (a removed member, a Worker whose Agent is not installed and licensed)
// is refused here though the server might have taken it, which is why it is a flag and never the default. It reads the members
// of the Channel, paged to exhaustion; an id that is not among them is exit 4 and nothing is written; a failed read is
// reported as it is (an encrypted host that is closed, no access) and nothing is written.
func checkMemberInChannel(ctx context.Context, client graphql.Client, channel, memberID string) error {
	_, members, skipped, err := readChannelMembers(ctx, client, channel)
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.ID == memberID {
			return nil
		}
	}
	note := ""
	if skipped > 0 {
		// The server answered null for these rows, so the id may be one of them (cli#4774); the refusal stays exit 4.
		note = fmt.Sprintf(" (the server answered %d row(s) as null and they were skipped, so the id may be among them)", skipped)
	}
	return exitcode.Newf(exitcode.NotFound, "member %s is not listed in that Channel%s, so nothing was changed. Check the id against `amalit channel member list`; the list leaves out removed members and a Worker whose Agent is not installed and licensed in its App", output.SafeLine(memberID, 128), note)
}
