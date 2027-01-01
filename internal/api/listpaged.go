package api

import (
	"encoding/json"
	"fmt"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// The page siblings of top-level lists (amalit-server#9357, cor:api:120:04, cli#4632): <field>Page(limit, offset)
// answers { items, total, hasMore }, default 20, at most 200, never a size refusal. A command that must show the whole
// list pages it to the end through ListPaged, so a long list is no longer cut silently; one that shows a bounded list
// asks for its own limit (ListPagedUpTo).
const (
	// PageSize is the largest page the server serves.
	PageSize = 200
	// MaxPages bounds a loop that never sees hasMore false (a server that keeps answering true): 200 000 rows.
	MaxPages = 1000
)

// ListPaged reads every row: pages of PageSize to hasMore false. page returns the generated page's items (any slice,
// copied into T by Reshape), hasMore and its own error. When the page field is unknown to the server (an older one, which
// answers the exact validation rejection of that Query field, never matched by its message), it returns old(), the
// unchanged operation. The fallback is decided only on the FIRST page: a failure later is the page's own.
func ListPaged[T any](pageField string, page func(limit, offset int) (items any, hasMore bool, err error), old func() ([]T, error)) ([]T, error) {
	return ListPagedUpTo(pageField, 0, page, old)
}

// ListPagedUpTo is ListPaged for a command that wants at most max rows (0 = all of them): it stops paging at max and
// trims, so a user's --limit is honoured exactly, even from a server that sends more than a page's limit.
//
// Paging by offset is not a snapshot: a row added or removed between two pages can shift the rest, so a long list read
// while it changes may repeat or skip a row. Each page is consistent; the whole is as of no single moment.
func ListPagedUpTo[T any](pageField string, max int, page func(limit, offset int) (items any, hasMore bool, err error), old func() ([]T, error)) ([]T, error) {
	out := []T{}
	for n := 0; n < MaxPages; n++ {
		size := PageSize
		if max > 0 && max-len(out) < size {
			size = max - len(out)
		}
		items, hasMore, err := page(size, len(out))
		if err != nil {
			if n == 0 && IsUnknownTypeField(err, "Query", pageField) {
				rows, oerr := old()
				if oerr != nil {
					return nil, oerr
				}
				if max > 0 && len(rows) > max {
					rows = rows[:max]
				}
				return rows, nil
			}
			return nil, err
		}
		rows := []T{}
		if items != nil {
			if rows, err = Reshape[T](items); err != nil {
				return nil, err
			}
		}
		out = append(out, rows...)
		if !hasMore || (max > 0 && len(out) >= max) {
			// A server that ignores limit can send more than was asked: the bound holds on this path as in the fallback.
			if max > 0 && len(out) > max {
				out = out[:max]
			}
			return out, nil
		}
		if len(rows) == 0 {
			return nil, exitcode.Newf(exitcode.Error, "the server says there are more rows but sent none (%s at offset %d); the list is not complete", pageField, len(out))
		}
	}
	return nil, exitcode.Newf(exitcode.Error, "the list is longer than %d rows (%d pages); stopped reading it, and nothing is shown that could pass for the whole list", MaxPages*PageSize, MaxPages)
}

// Reshape copies rows of one generated type into the type the command already renders. A page operation selects exactly
// what the old operation does, so the two types carry the same JSON fields, and the command's own code (and its --json
// DTO) cannot tell which field the rows came from.
func Reshape[Dst any](src any) ([]Dst, error) {
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, fmt.Errorf("copying page rows: %w", err)
	}
	var dst []Dst
	if err := json.Unmarshal(raw, &dst); err != nil {
		return nil, fmt.Errorf("copying page rows: %w", err)
	}
	return dst, nil
}
