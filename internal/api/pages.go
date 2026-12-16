package api

import "fmt"

// PageLimit is the server's hard cap on a single page of the uniform
// paginated list queries (hadron-server#473: cap 200; the server's own default is not relied on, cli#967).
const PageLimit = 200

// CollectAll drains a uniform paginated { items, total } list query
// (hadron-server#473) to exhaustion, so "whole scope" commands never
// silently truncate at one server page. fetch receives (limit, offset)
// and returns one page's items plus the envelope total.
func CollectAll[T any](fetch func(limit, offset int) ([]T, int, error)) ([]T, error) {
	return CollectUntil(fetch, func([]T) bool { return false })
}

// CollectUntil is CollectAll with an early exit: after each page, done
// receives the items accumulated so far, and returning true stops paging
// (the accumulated items are returned as-is). Use it when a caller can
// tell mid-scan that it already has what it needs — e.g. an exact match
// in a sorted list — without draining the remaining pages.
func CollectUntil[T any](fetch func(limit, offset int) ([]T, int, error), done func(items []T) bool) ([]T, error) {
	items := make([]T, 0)
	for offset := 0; ; {
		page, total, err := fetch(PageLimit, offset)
		if err != nil {
			return nil, err
		}
		items = append(items, page...)
		// Advance by what was actually served — a page shorter than the
		// asked-for limit (a lower enforced cap, concurrent deletes) must
		// not skip rows. Termination is total-primary; the empty-page check
		// is the safety break when total overstates what the server will
		// actually serve.
		offset += len(page)
		if done(items) || len(items) >= total || len(page) == 0 {
			return items, nil
		}
	}
}

// CollectPages drains a list whose total may be unknown (findNodes returns a
// nullable total; sessions and revisions return none). fetch receives
// (limit, offset) and returns one page plus the total when the server gave one.
// It stops only on an empty page or when a known total is reached, and advances
// by the rows actually received, so a server that clamps pages below pageSize
// can neither end the scan early nor skip rows (cor:api:120:04). A fetch error
// on any page fails the whole collection.
func CollectPages[T any](pageSize int, fetch func(limit, offset int) ([]T, *int, error)) ([]T, error) {
	items := make([]T, 0)
	for offset := 0; ; {
		page, total, err := fetch(pageSize, offset)
		if err != nil {
			return nil, err
		}
		items = append(items, page...)
		offset += len(page)
		if len(page) == 0 || (total != nil && len(items) >= *total) {
			return items, nil
		}
	}
}

// InventoryPageSize follows the platform's default list limit; inventory
// commands have no user-requested larger page size.
const InventoryPageSize = 20

// CollectHasMore reads a complete offset inventory. Only hasMore ends traversal;
// neither total nor a short page proves that the inventory is complete. Total
// changes and repeated identities detect some concurrent drift, not a snapshot:
// equal-count changes without a repeated identity remain undetectable. A nil
// identity lets the caller retain its existing nullable-row handling.
// Do not return partial rows on failure: callers must not print a partial list.
func CollectHasMore[T any](fetch func(offset int) ([]T, int, bool, error), identity func(T) *string) ([]T, error) {
	rows := []T{}
	seen := map[string]struct{}{}
	initialTotal := 0
	for offset := 0; ; {
		items, total, more, err := fetch(offset)
		if err != nil {
			return nil, err
		}
		if offset == 0 {
			initialTotal = total
		} else if total != initialTotal {
			return nil, fmt.Errorf("the inventory changed while paging; retry after changes settle (no partial inventory)")
		}
		for _, item := range items {
			id := identity(item)
			if id == nil {
				continue
			}
			if _, exists := seen[*id]; exists {
				return nil, fmt.Errorf("the inventory changed while paging (repeated ID); retry after changes settle (no partial inventory)")
			}
			seen[*id] = struct{}{}
		}
		rows = append(rows, items...)
		if !more {
			return rows, nil
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("the server returned an empty inventory page with hasMore=true")
		}
		offset += len(items)
	}
}

// CursorPage is one page of a cursor-paged inventory (cor:api:120:05): the
// rows, the page's own hasMore, and the opaque cursor that continues after the
// last row (nil exactly at the end).
type CursorPage[T any] struct {
	Items   []T
	HasMore bool
	Next    *string
}

// CollectCursor reads a complete inventory by following nextCursor (cli#3985).
// The cursor continues after the last row the caller saw, so a row created,
// revoked or hidden between two pages neither skips nor repeats one, and total
// is allowed to move: it is not checked. The two end signals must agree: a page
// that says hasMore without a cursor, or a cursor without hasMore, is a
// protocol error, never a short or an endless inventory. A repeated cursor, a
// repeated identity and an empty page that claims more are refused too; rows
// are never silently deduplicated, since that could hide a missing credential.
// A nil identity lets the caller keep its own nullable-row handling. fetch gets
// nil for the first page. Nothing partial is returned on failure.
func CollectCursor[T any](fetch func(after *string) (CursorPage[T], error), identity func(T) *string) ([]T, error) {
	rows := []T{}
	seenIDs := map[string]struct{}{}
	seenCursors := map[string]struct{}{}
	var after *string
	for {
		page, err := fetch(after)
		if err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			id := identity(item)
			if id == nil {
				continue
			}
			if _, exists := seenIDs[*id]; exists {
				return nil, fmt.Errorf("the server returned a row twice (repeated ID); retry the command (no partial inventory)")
			}
			seenIDs[*id] = struct{}{}
		}
		rows = append(rows, page.Items...)
		hasCursor := page.Next != nil
		switch {
		case !page.HasMore && !hasCursor:
			return rows, nil
		case page.HasMore && !hasCursor:
			return nil, fmt.Errorf("the server said more rows remain but gave no cursor")
		case !page.HasMore:
			return nil, fmt.Errorf("the server gave a cursor but said no rows remain")
		case len(page.Items) == 0:
			return nil, fmt.Errorf("the server returned an empty inventory page with hasMore=true")
		}
		if _, repeated := seenCursors[*page.Next]; repeated {
			return nil, fmt.Errorf("the server returned a cursor already used; the list is not advancing")
		}
		seenCursors[*page.Next] = struct{}{}
		after = page.Next
	}
}
