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
// code this client does not know prints as its own lower-cased text, so a
// reason the server adds later still reads as a reason, not as nothing.
var readMarkWhy = map[string]string{
	"ALL_TICKER":      "an all-relevance ticker covers this channel, so a mentions read does not cover what is due",
	"ALREADY_CURRENT": "the read ended at or below the mark",
	"BEFORE_WINDOW":   "a --before window reads backward and never moves the mark",
	"CHANNEL_CHANGED": "the channel was recreated or removed during the read",
	"CURSORLESS":      "a newest-page read (no --since) is not a checkpoint",
	"DEFERRED":        "this read leaves the mark to be moved after delivery",
	"ENCRYPTED":       "a mentions read in an encrypted channel",
	"FAILED":          "recording the mark failed, so whether it moved is not known",
	"FILTERED":        "a reply, team-tag, untagged or other-worker mentions window is not a prefix of the channel",
	"GAP":             "--since is past the mark, and a skipped interval is not evidence it was read; read from the mark",
	"NOT_ATTENDING":   "this worker has no readable attendance of the channel",
	"NO_LIMIT":        "a count-only read (limit 0 or less)",
	"OFFSET":          "a read with an offset is not a prefix",
}

// Line is the one-line verdict a text read prints. NOT_APPLICABLE is said
// plainly and is neither a move nor an error: no live worker session of the
// reader's own drove the read, so there is no mark to report.
func (m *ReadMark) Line() string {
	if m == nil {
		return ""
	}
	if m.Reason == "NOT_APPLICABLE" {
		return "read mark: not applicable (no live worker session of your own drove this read)"
	}
	var b strings.Builder
	b.WriteString("read mark: ")
	switch {
	case m.Moved:
		b.WriteString("moved")
	default:
		b.WriteString("not moved")
		why, ok := readMarkWhy[m.Reason]
		if !ok {
			why = strings.ToLower(strings.ReplaceAll(m.Reason, "_", " "))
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
