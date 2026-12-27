package cmdutil

import (
	"fmt"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// ReadMark is the read-mark verdict a chat read carries (cor:dmo:090:06,
// amalit-server#8458, cli#4490): whether the reader's own mark moved, why, and
// where it stands. It is the --json shape, passed through from the server
// unchanged: reason is the server's ChatReadMarkReason code, and a position the
// server could not give is null.
type ReadMark struct {
	Moved            bool   `json:"moved"`
	Reason           string `json:"reason"`
	ReadPosition     *int   `json:"readPosition"`
	DeliveredThrough *int   `json:"deliveredThrough"`
}

// readMarkWhy says each server reason in a clause that follows "not moved". A
// code this client does not know prints as "reason <CODE>", so a reason the
// server adds later still reads as a reason, not as nothing. DEFERRED and FAILED
// are not "not moved" and have their own lines in Line.
var readMarkWhy = map[string]string{
	"ALL_TICKER":      "an all-relevance ticker already covers this channel, so a mentions read does not move the mark",
	"ALREADY_CURRENT": "this read ended at or before the mark, so there was nothing past it to move",
	"BEFORE_WINDOW":   "--before reads backward, and a backward read never moves the mark",
	"CHANNEL_CHANGED": "the channel was recreated or removed while it was being read",
	"CURSORLESS":      "no --since was given, so this shows the newest page and is not a checkpoint",
	"ENCRYPTED":       "mentions reads in an encrypted channel do not move the mark",
	"FILTERED":        "this read shows only some of the channel's messages (a reply, a tag or another worker's mentions), so it does not say what you have read up to",
	"GAP":             "--since starts after your mark, so the messages in between were skipped; read from the mark to move it",
	"NOT_ATTENDING":   "this worker is not attending the channel, so it has no mark there",
	"NO_LIMIT":        "--limit 0 (or less) only counts and delivers no messages",
	"OFFSET":          "--offset skips messages, so this read does not say what you have read up to",
}

// Line is the one-line verdict a text read prints. NOT_APPLICABLE is said
// plainly and is neither a move nor an error: no live worker session of the
// reader's own drove the read, so there is no mark to report.
func (m *ReadMark) Line() string { return m.LineCounted("") }

// LineCounted is Line for a read whose caller decides afterwards whether to mark
// it (a bound team chat read asks the server for no acknowledgement, so the
// server says DEFERRED to every such read, cli#4490 LOCAL F1). uncounted is
// the reason the caller will NOT mark this read, "" when it will: only then
// does DEFERRED say the mark moves after delivery.
func (m *ReadMark) LineCounted(uncounted string) string {
	if m == nil {
		return ""
	}
	if m.Reason == "DEFERRED" && uncounted != "" {
		// No advice to mark it by hand: after a gap that would mark the skipped
		// messages read (cli#4490 BLIND N1). The reason carries its own remedy.
		return fmt.Sprintf("read mark: not moved: %s, so this read is not counted as read and nothing marks it (read position %s, delivered through %s)", uncounted, readMarkPos(m.ReadPosition), readMarkPos(m.DeliveredThrough))
	}
	if m.Reason == "NOT_APPLICABLE" {
		return "read mark: not applicable, because this read was not made from a live worker session of yours"
	}
	var b strings.Builder
	b.WriteString("read mark: ")
	switch {
	case m.Moved:
		b.WriteString("moved")
	case m.Reason == "DEFERRED":
		// The command marks read itself after delivery: not a "not moved".
		b.WriteString("moves after this read is delivered")
	case m.Reason == "FAILED":
		// Recording failed: the server says not moved, though that is not known.
		b.WriteString("not confirmed: recording it failed, so it may or may not have moved")
	default:
		b.WriteString("not moved")
		why, ok := readMarkWhy[m.Reason]
		if !ok {
			why = "reason " + m.Reason
			if m.Reason == "" {
				why = "no reason given"
			}
		}
		if why != "" {
			b.WriteString(": " + why)
		}
	}
	fmt.Fprintf(&b, " (read position %s, delivered through %s)", readMarkPos(m.ReadPosition), readMarkPos(m.DeliveredThrough))
	return b.String()
}

func readMarkPos(p *int) string {
	if p == nil {
		return "unknown"
	}
	return fmt.Sprintf("#%d", *p)
}

// readMarkFields is what each generated readMark selection exposes: the three
// documents that select it (team chat page, attributed page, channel page) get
// three distinct genqlient types with the same four getters.
type readMarkFields interface {
	GetMoved() bool
	GetReason() gen.ChatReadMarkReason
	GetReadPosition() *int
	GetDeliveredThrough() *int
}

// ReadMarkOf copies a generated selection into the DTO. The caller checks the
// pointer for nil first: an older server returns no readMark and the read
// prints no verdict (a typed nil here would not be caught).
func ReadMarkOf(m readMarkFields) *ReadMark {
	return &ReadMark{Moved: m.GetMoved(), Reason: string(m.GetReason()), ReadPosition: m.GetReadPosition(), DeliveredThrough: m.GetDeliveredThrough()}
}
