// Package pagedread is the shared reading rule of the list commands that moved to the server's paged twins
// (cli#4478): no paging flag reads the list to the end and prints it as the old command did; --limit or --offset
// reads exactly one page, with its total and whether more follow.
package pagedread

import (
	"context"
	"fmt"
	"io"
	"math"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// PageMax is the server's cap on one page (a larger --limit is served as 200, so it is refused here).
const PageMax = 200

// maxRequests bounds a read to the end: a server that keeps answering rows and hasMore cannot hold the command.
const maxRequests = 10000

// Page is one answer of a paged twin, and the --json shape of one page (paging mode). With no paging flag the list
// is a bare array.
type Page[T any] struct {
	Items   []T  `json:"items"`
	Total   int  `json:"total"`
	HasMore bool `json:"hasMore"`
}

// Fetch reads one page. A nil limit or offset is omitted from the request, so the server's default applies.
type Fetch[T any] func(ctx context.Context, limit, offset *int) (Page[T], error)

// Flags are the two paging flags a list command takes.
type Flags struct {
	Limit, Offset int
}

// Add registers --limit and --offset. noun names the rows ("calendars"); the help says what the flags do.
func (p *Flags) Add(cmd *cobra.Command, noun string) {
	cmd.Flags().IntVar(&p.Limit, "limit", 0, fmt.Sprintf("read one page of at most this many %s (0..%d; 0 counts only); with no paging flag the whole list is read", noun, PageMax))
	cmd.Flags().IntVar(&p.Offset, "offset", 0, fmt.Sprintf("skip this many %s and read one page; with no paging flag the whole list is read", noun))
}

// Resolve validates the flags before any request. paged is true when either was given (one page is asked for);
// a flag left out comes back nil.
func (p *Flags) Resolve(cmd *cobra.Command) (limit, offset *int, paged bool, err error) {
	if cmd.Flags().Changed("limit") {
		if p.Limit < 0 || p.Limit > PageMax {
			return nil, nil, false, exitcode.Newf(exitcode.Usage, "--limit takes 0..%d (a larger page is cut to %d by the server)", PageMax, PageMax)
		}
		v := p.Limit
		limit, paged = &v, true
	}
	if cmd.Flags().Changed("offset") {
		if p.Offset < 0 || p.Offset > math.MaxInt32 {
			return nil, nil, false, exitcode.Newf(exitcode.Usage, "--offset takes 0..%d", math.MaxInt32)
		}
		v := p.Offset
		offset, paged = &v, true
	}
	return limit, offset, paged, nil
}

// ReadAll reads the list to its end: PageMax rows a request, the offset advanced by the rows received, stopping on
// hasMore false and never on a short page or on total (cli#1547). A row seen twice is dropped (a list can shift
// between two replies). It warns once on warn when a row was dropped or total changed between requests; owner
// names whose list it is ("the provider's" for a provider-backed list, "the" otherwise).
// An empty page that still says hasMore, or an endless list, is refused as unavailable (exit 7).
func ReadAll[T any](ctx context.Context, fetch Fetch[T], key func(T) string, warn io.Writer, owner string) ([]T, error) {
	out := []T{}
	seen := map[string]bool{}
	offset, firstTotal := 0, -1
	changed, repeated := false, false
	for n := 0; ; n++ {
		if n >= maxRequests {
			return nil, exitcode.Newf(exitcode.Unavailable, "the server kept reporting more rows after %d requests; stopped", maxRequests)
		}
		limit, off := PageMax, offset
		page, err := fetch(ctx, &limit, &off)
		if err != nil {
			return nil, err
		}
		if firstTotal < 0 {
			firstTotal = page.Total
		} else if page.Total != firstTotal {
			changed = true
		}
		for _, it := range page.Items {
			k := key(it)
			if seen[k] {
				repeated = true
				continue
			}
			seen[k] = true
			out = append(out, it)
		}
		offset += len(page.Items)
		if !page.HasMore {
			break
		}
		if len(page.Items) == 0 {
			return nil, exitcode.Newf(exitcode.Unavailable, "the server reported more rows but sent an empty page at offset %d", offset)
		}
	}
	if changed || repeated {
		fmt.Fprintf(warn, "warning: %s list changed while reading; rows may be missing or repeated\n", owner)
	}
	return out, nil
}

// Footer ends a page. When the page holds fewer rows than the total it says "showing N of T (what T counts)", and
// when more follow it names the --offset that continues; a page that holds the whole list prints nothing. countOnly
// (--limit 0) prints the total alone, since an empty page is what was asked for. An empty page that still says hasMore
// is reported whatever the total. start is the effective offset.
func Footer(w io.Writer, shown, total int, hasMore bool, start int, totalMeans string, limit *int) error {
	var line string
	switch {
	case CountOnly(limit):
		line = fmt.Sprintf("total %d (%s); --limit 0 reads the count only", total, totalMeans)
	case shown < total || (hasMore && shown == 0):
		line = fmt.Sprintf("showing %d of %d (%s)", shown, total, totalMeans)
		if hasMore && shown > 0 {
			line += fmt.Sprintf("; more follow: --offset %d", start+shown)
		} else if hasMore {
			line += "; the server reports more, but this page was empty, so no next offset is suggested"
		}
	case hasMore && shown > 0:
		line = fmt.Sprintf("more follow: --offset %d", start+shown)
	default:
		return nil
	}
	_, err := fmt.Fprintln(w, line)
	return err
}

// CountOnly reports whether --limit 0 was given: the page is empty by request and only the total is wanted.
func CountOnly(limit *int) bool { return limit != nil && *limit == 0 }

// Start is the effective offset of a page: the flag as given, or 0.
func Start(offset *int) int {
	if offset != nil && *offset > 0 {
		return *offset
	}
	return 0
}

// RefuseOlder turns an older server's validation refusal of the page field into a clear refusal naming the minimum
// server version (no fallback to the old field: QAK and QDY, cor:api:220:01). Any other error is mapped as usual.
func RefuseOlder(err error, field, minServer string) error {
	if api.IsFrameworkValidationOnlyFor(err, field) {
		return exitcode.Newf(exitcode.Usage, "this server does not serve %s; it needs hadron-server %s or newer", field, minServer)
	}
	return api.MapError(err)
}
