package api

import "github.com/hadron-memory/hadron-cli/internal/exitcode"

// ListNotAdvancing is the error returned when a non-empty page brings nothing the scan
// has not already read: the server is not honouring the offset. The list cannot
// be certified complete, so this is a failed read, never a successful partial.
func ListNotAdvancing(offset int) error {
	return exitcode.Newf(exitcode.Unavailable, "the server returned a page already read (offset %d): the list is not advancing, so it cannot be certified complete", offset)
}

// PageNodes drains a findNodes-shaped listing, calling visit once per node
// until visit returns false or the list is exhausted. fetch receives
// (limit, offset) and returns the page's rows and its hasMore (nil where the
// server does not say).
//
// It stops on hasMore=false (cor:api:090:04): the server says no rows remain, so
// no further call is made (cli#4107). Where hasMore is nil (a vector or hybrid
// search, minScore, an older server) it stops only on an EMPTY page: the server
// may serve fewer rows than asked for (a clamp, a concurrent delete) and
// findNodes.total is nullable, so a short page proves nothing (cli#967,
// cor:api:120:04), and nil never means "no more". hasMore=true with no rows is
// an error: the server says more exist but sent none, so the page cannot
// advance. It advances by the rows actually received, visits each node id once,
// and FAILS when a non-empty page brings nothing new (a server ignoring the
// offset) rather than looping or reporting a partial list as complete. A fetch
// error on any page is returned.
func PageNodes(pageSize int, fetch func(limit, offset int) ([]*ListNode, *bool, error), visit func(*ListNode) bool) error {
	seen := map[string]bool{}
	for offset := 0; ; {
		page, hasMore, err := fetch(pageSize, offset)
		if err != nil {
			return err
		}
		fresh := 0
		for _, n := range page {
			if n == nil {
				continue
			}
			key := n.Id
			if key == "" {
				key = n.Loc // a projection without ids still has unique locs
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			fresh++
			if !visit(n) {
				return nil
			}
		}
		if len(page) == 0 {
			// An empty page is the one place hasMore must be false: it is judged against the rows past THIS page, and a row
			// that changed since the previous page leaves the page empty with nothing past it. true here says rows remain
			// beyond an offset that returned none (a clamp, a server fault), so continuing would loop or certify a partial list.
			if hasMore != nil && *hasMore {
				return exitcode.Newf(exitcode.Unavailable, "the server returned an empty page at offset %d with hasMore=true: the list cannot be certified complete", offset)
			}
			return nil
		}
		if fresh == 0 {
			return ListNotAdvancing(offset)
		}
		if hasMore != nil && !*hasMore {
			return nil
		}
		offset += len(page)
	}
}
