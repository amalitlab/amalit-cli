package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"

	"github.com/Khan/genqlient/graphql"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
)

// Memory.vectorIndex in `memory get` (hadron-cli#4022; server field
// hadron-server#6771; cor:rag:010:01, cor:api:280:01, cor:acl:010:01).
//
// The server returns it to a manager of the memory and null, with no error, to
// anyone else. The command tells four answers apart and never turns one into
// another: shown, withheld (null), not offered (an older server: nothing is
// printed and --json leaves the field out), and unreadable (the server answered
// this one field with an error while the memory read fine).

const (
	vectorIndexRecorded   = "recorded"
	vectorIndexWithheld   = "withheld"
	vectorIndexUnreadable = "unreadable"
)

// vectorIndexDTO is the --json shape of a shown vectorIndex. NotIndexed is
// computed here, not sent: zeros alone cannot tell a memory that is not indexed
// from an indexed one with nothing stored.
type vectorIndexDTO struct {
	Indexed     int     `json:"indexed"`
	Waiting     int     `json:"waiting"`
	Failed      int     `json:"failed"`
	LastError   *string `json:"lastError"`
	LastErrorAt *string `json:"lastErrorAt"`
	NotIndexed  bool    `json:"notIndexed"`
}

// vectorIndexView is what get renders: the --json raw value and status, and the
// parsed object when there is one.
type vectorIndexView struct {
	status string
	raw    json.RawMessage
	index  *vectorIndexDTO
}

// parseVectorIndex reads the raw field. It returns nil when the server did not
// offer the field at all (an absent key). A value that is neither null nor a
// readable object is unreadable, never a guess.
func parseVectorIndex(raw json.RawMessage, unreadable bool, class string, enabled bool) *vectorIndexView {
	null := json.RawMessage("null")
	if unreadable {
		return &vectorIndexView{status: vectorIndexUnreadable, raw: null}
	}
	if len(raw) == 0 {
		return nil
	}
	if string(raw) == "null" {
		return &vectorIndexView{status: vectorIndexWithheld, raw: null}
	}
	var wire struct {
		Indexed     *int    `json:"indexed"`
		Waiting     *int    `json:"waiting"`
		Failed      *int    `json:"failed"`
		LastError   *string `json:"lastError"`
		LastErrorAt *string `json:"lastErrorAt"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || wire.Indexed == nil || wire.Waiting == nil || wire.Failed == nil {
		return &vectorIndexView{status: vectorIndexUnreadable, raw: null}
	}
	dto := &vectorIndexDTO{Indexed: *wire.Indexed, Waiting: *wire.Waiting, Failed: *wire.Failed, LastError: wire.LastError, LastErrorAt: wire.LastErrorAt}
	// A system memory is always indexed (cor:rag:010:01), whatever its switch says.
	allZero := dto.Indexed == 0 && dto.Waiting == 0 && dto.Failed == 0
	dto.NotIndexed = allZero && !enabled && class != string(gen.MemoryClassSystem)
	out, err := json.Marshal(dto)
	if err != nil {
		return &vectorIndexView{status: vectorIndexUnreadable, raw: null}
	}
	return &vectorIndexView{status: vectorIndexRecorded, raw: out, index: dto}
}

// writeVectorIndex prints the health lines. A withheld field prints nothing: for
// a non-manager the line would claim something about a thing they may not see.
func writeVectorIndex(w io.Writer, v *vectorIndexView) {
	switch v.status {
	case vectorIndexUnreadable:
		fmt.Fprintln(w, "  vector index: could not be read (the server could not answer index health; the memory itself is shown)")
	case vectorIndexRecorded:
		if v.index.NotIndexed {
			fmt.Fprintln(w, "  vector index: not indexed")
			return
		}
		// The three counts are disjoint and need not add up to the node count: a
		// node with nothing to index is in none. failed includes nodes the server
		// retries by itself.
		fmt.Fprintf(w, "  vector index: %d indexed, %d waiting, %d failed (failed includes nodes retried automatically)\n",
			v.index.Indexed, v.index.Waiting, v.index.Failed)
		if v.index.LastError != nil {
			// The code is printed as the server sent it, known or not; only a value with
			// characters that could act on a terminal is quoted, as a server string is
			// everywhere else in this command.
			line := "  last index error: " + plainOrQuoted(*v.index.LastError)
			if v.index.LastErrorAt != nil {
				line += " at " + plainOrQuoted(*v.index.LastErrorAt)
			}
			fmt.Fprintln(w, line)
		}
	}
}

// plainTokenRE is a server code or timestamp that is safe to print as it is.
var plainTokenRE = regexp.MustCompile(`^[A-Za-z0-9._:+-]{1,200}$`)

func plainOrQuoted(s string) string {
	if plainTokenRE.MatchString(s) {
		return s
	}
	return quoteCapped(s, syncStringCap)
}

// memoryDetailWithoutVectorIndex is GetMemoryDetail for a server that has no
// Memory.vectorIndex: the same read in the older document, carried into the
// newer response type (the two are field for field the same, vectorIndex aside)
// so one renderer serves both.
func memoryDetailWithoutVectorIndex(ctx context.Context, client graphql.Client, ref string) (*gen.GetMemoryDetailResponse, error) {
	old, err := gen.GetMemoryDetailNoVectorIndex(ctx, client, ref)
	if err != nil {
		return nil, err
	}
	resp := &gen.GetMemoryDetailResponse{}
	if old == nil || old.Memory == nil {
		return resp, nil
	}
	b, err := json.Marshal(old)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, resp); err != nil {
		return nil, err
	}
	return resp, nil
}
