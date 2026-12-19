package api

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// serveListNodes answers over total nodes, never more than serve per page.
func serveListNodes(total, serve int, calls *int) func(limit, offset int) ([]*ListNode, *bool, error) {
	return func(limit, offset int) ([]*ListNode, *bool, error) {
		*calls++
		n := limit
		if serve < n {
			n = serve
		}
		page := []*ListNode{}
		for i := offset; i < total && i < offset+n; i++ {
			page = append(page, &ListNode{Id: fmt.Sprintf("id%d", i), Loc: fmt.Sprintf("l:%d", i)})
		}
		return page, nil, nil
	}
}

func TestPageNodesNeverStopsOnAShortPage(t *testing.T) {
	var calls int
	var got []string
	err := PageNodes(500, serveListNodes(130, 50, &calls), func(n *ListNode) bool {
		got = append(got, n.Loc)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 130 {
		t.Fatalf("visited %d nodes, want 130 (stopped on a short page)", len(got))
	}
	for i, l := range got {
		if l != fmt.Sprintf("l:%d", i) {
			t.Fatalf("row %d is %s: skipped or duplicated", i, l)
		}
	}
	if calls != 4 {
		t.Errorf("want 4 requests (50+50+30+empty), got %d", calls)
	}
}

func TestPageNodesVisitCanStopEarly(t *testing.T) {
	var calls int
	err := PageNodes(500, serveListNodes(130, 50, &calls), func(n *ListNode) bool { return n.Loc != "l:60" })
	if err != nil || calls != 2 {
		t.Fatalf("err=%v calls=%d, want a stop on page 2", err, calls)
	}
}

func TestPageNodesLaterPageErrorPropagates(t *testing.T) {
	boom := errors.New("boom")
	n := 0
	err := PageNodes(500, func(limit, offset int) ([]*ListNode, *bool, error) {
		n++
		if n == 2 {
			return nil, nil, boom
		}
		return []*ListNode{{Id: "a"}}, nil, nil
	}, func(*ListNode) bool { return true })
	if !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
}

// A server that ignores the offset returns the same page forever. That is a
// failed read, NOT a complete one: reporting success would let a complete-list
// consumer certify a prefix (cli#967, Gene's P2-1).
func TestPageNodesRefusesAPageThatDoesNotAdvance(t *testing.T) {
	visits, calls := 0, 0
	err := PageNodes(500, func(limit, offset int) ([]*ListNode, *bool, error) {
		calls++
		return []*ListNode{{Id: "a"}, {Id: "b"}}, nil, nil
	}, func(*ListNode) bool { visits++; return true })
	if err == nil {
		t.Fatal("a repeated non-empty page must be an error, not a successful partial list")
	}
	if code := exitcode.FromError(err); code != exitcode.Unavailable {
		t.Fatalf("exit code = %d, want %d (Unavailable, exit 7)", code, exitcode.Unavailable)
	}
	if visits != 2 || calls != 2 {
		t.Fatalf("visits=%d calls=%d, want each node once and a stop on the second page", visits, calls)
	}
}

// A visitor that asks to stop is a legitimate early exit, never an error.
func TestPageNodesVisitStopIsNotAnError(t *testing.T) {
	err := PageNodes(500, func(limit, offset int) ([]*ListNode, *bool, error) {
		return []*ListNode{{Id: "a"}}, nil, nil
	}, func(*ListNode) bool { return false })
	if err != nil {
		t.Fatalf("early stop by the visitor must succeed, got %v", err)
	}
}

// serveListNodesMore is serveListNodes that also answers the envelope's hasMore: honest says whether rows remain
// past the page (true or false); otherwise it answers nil, as a vector or hybrid search or an older server does.
func serveListNodesMore(total, serve int, honest bool, calls *int) func(limit, offset int) ([]*ListNode, *bool, error) {
	rows := serveListNodes(total, serve, calls)
	return func(limit, offset int) ([]*ListNode, *bool, error) {
		page, _, err := rows(limit, offset)
		if err != nil || !honest {
			return page, nil, err
		}
		more := offset+len(page) < total
		return page, &more, nil
	}
}

// cli#4107: a drain whose last page is full ends on hasMore=false, with no extra call that returns no rows.
func TestPageNodesStopsOnHasMoreFalse4107(t *testing.T) {
	var calls int
	var got int
	err := PageNodes(50, serveListNodesMore(100, 50, true, &calls), func(*ListNode) bool { got++; return true })
	if err != nil {
		t.Fatal(err)
	}
	if got != 100 || calls != 2 {
		t.Fatalf("visited %d nodes in %d calls, want 100 in 2 (50+50, no empty probe)", got, calls)
	}
}

// cli#4107: hasMore=false on a short page also ends it: the server says nothing remains.
func TestPageNodesStopsOnAShortPageThatSaysNoMore4107(t *testing.T) {
	var calls int
	var got int
	err := PageNodes(500, serveListNodesMore(130, 500, true, &calls), func(*ListNode) bool { got++; return true })
	if err != nil || got != 130 || calls != 1 {
		t.Fatalf("err=%v visited %d in %d calls, want 130 in 1", err, got, calls)
	}
}

// cli#4107: a null hasMore is never read as "no more": today's rule, stop only on an empty page, so the same
// drain makes the extra call.
func TestPageNodesNullHasMoreKeepsTheEmptyPageRule4107(t *testing.T) {
	var calls int
	var got int
	err := PageNodes(50, serveListNodesMore(100, 50, false, &calls), func(*ListNode) bool { got++; return true })
	if err != nil {
		t.Fatal(err)
	}
	if got != 100 || calls != 3 {
		t.Fatalf("visited %d nodes in %d calls, want 100 in 3 (50+50+empty)", got, calls)
	}
}

// cli#4107: hasMore=true with no rows says more exist but sends none: the page cannot advance, so it is a failed
// read (exit 7), never a successful partial list.
func TestPageNodesHasMoreTrueOnAnEmptyPageFails4107(t *testing.T) {
	yes := true
	calls := 0
	err := PageNodes(50, func(limit, offset int) ([]*ListNode, *bool, error) {
		calls++
		if offset == 0 {
			return []*ListNode{{Id: "a"}}, &yes, nil
		}
		return []*ListNode{}, &yes, nil
	}, func(*ListNode) bool { return true })
	if err == nil {
		t.Fatal("hasMore=true on an empty page must be an error")
	}
	if code := exitcode.FromError(err); code != exitcode.Unavailable {
		t.Fatalf("exit code = %d, want %d (Unavailable)", code, exitcode.Unavailable)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want a stop on the empty page", calls)
	}
}

// cli#4107: the guards still hold under hasMore=true: a page that brings nothing new is ListNotAdvancing.
func TestPageNodesHasMoreTrueStillRefusesARepeatedPage4107(t *testing.T) {
	yes := true
	err := PageNodes(50, func(limit, offset int) ([]*ListNode, *bool, error) {
		return []*ListNode{{Id: "a"}}, &yes, nil
	}, func(*ListNode) bool { return true })
	if err == nil || exitcode.FromError(err) != exitcode.Unavailable {
		t.Fatalf("want ListNotAdvancing (Unavailable), got %v", err)
	}
}

// cli#4107 (LOCAL F1): the guard order. A non-empty page that brings nothing new is ListNotAdvancing even when the
// server says hasMore=false: the repeat is what is wrong, and stopping quietly would certify a prefix.
func TestPageNodesRepeatedPageWithHasMoreFalseStillFails4107(t *testing.T) {
	no := false
	err := PageNodes(50, func(limit, offset int) ([]*ListNode, *bool, error) {
		return []*ListNode{{Id: "a"}}, &no, nil
	}, func(*ListNode) bool { return true })
	// The first page is new and ends the drain on hasMore=false; the repeat is only reachable when the first page
	// said true, so ask for it that way: page one true, page two the same row with false.
	if err != nil {
		t.Fatalf("a single new page with hasMore=false must end cleanly, got %v", err)
	}
	yes := true
	err = PageNodes(50, func(limit, offset int) ([]*ListNode, *bool, error) {
		if offset == 0 {
			return []*ListNode{{Id: "a"}}, &yes, nil
		}
		return []*ListNode{{Id: "a"}}, &no, nil
	}, func(*ListNode) bool { return true })
	if err == nil || exitcode.FromError(err) != exitcode.Unavailable {
		t.Fatalf("a repeated page must be ListNotAdvancing even when it says hasMore=false, got %v", err)
	}
}

// cli#4107 (BLIND P2): rows that vanish between pages. The page that follows is empty and says hasMore=false (nothing
// remains past it), which ends the drain cleanly with the rows already read; only an empty page that says true fails.
func TestPageNodesRowsDeletedBetweenPagesEndCleanly4107(t *testing.T) {
	yes, no := true, false
	var got int
	err := PageNodes(2, func(limit, offset int) ([]*ListNode, *bool, error) {
		if offset == 0 {
			return []*ListNode{{Id: "a"}, {Id: "b"}}, &yes, nil
		}
		return []*ListNode{}, &no, nil // the rest was deleted after page one was read
	}, func(*ListNode) bool { got++; return true })
	if err != nil || got != 2 {
		t.Fatalf("err=%v visited=%d, want a clean end after 2 rows", err, got)
	}
}
