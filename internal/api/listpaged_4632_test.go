package api

import (
	"errors"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

// The loop is bounded: a server that keeps saying hasMore is stopped with a clear message, not read forever.
func TestListPagedStopsAtThePageCap4632(t *testing.T) {
	calls := 0
	_, err := ListPaged("xPage", func(limit, offset int) (any, bool, error) {
		calls++
		return []int{offset}, true, nil
	}, func() ([]int, error) { return nil, errors.New("old field must not be read") })
	if err == nil || calls != MaxPages {
		t.Fatalf("calls=%d err=%v, want an error after %d pages", calls, err, MaxPages)
	}
}

// hasMore with no rows would loop on the same offset: it is refused, once, with the message that says the list is not
// complete and where it stopped.
func TestListPagedRefusesAnEmptyPageThatSaysMore4632(t *testing.T) {
	calls := 0
	_, err := ListPaged("xPage", func(limit, offset int) (any, bool, error) {
		calls++
		return []int{}, true, nil
	}, func() ([]int, error) { return nil, nil })
	if err == nil || calls != 1 {
		t.Fatalf("calls=%d err=%v, want one call and an error", calls, err)
	}
	for _, want := range []string{"more rows but sent none", "xPage", "offset 0", "not complete"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q lacks %q", err.Error(), want)
		}
	}
}

// Rows are Reshaped into the type the command already renders, in order, across pages.
func TestListPagedKeepsOrderAcrossPages4632(t *testing.T) {
	type row struct {
		N int `json:"n"`
	}
	got, err := ListPaged("xPage", func(limit, offset int) (any, bool, error) {
		var items []map[string]int
		for i := offset; i < offset+limit && i < 450; i++ {
			items = append(items, map[string]int{"n": i})
		}
		return items, offset+limit < 450, nil
	}, func() ([]row, error) { return nil, errors.New("old field must not be read") })
	if err != nil || len(got) != 450 || got[0].N != 0 || got[449].N != 449 {
		t.Fatalf("%d rows, %v", len(got), err)
	}
}

// A server that ignores the limit and sends more than was asked must not make a bounded read return more than max: the
// page path trims exactly as the fallback does (cli#4651). Without the trim this returns all 450 rows.
func TestListPagedUpToTrimsAServerThatIgnoresTheLimit4651(t *testing.T) {
	type row struct {
		N int `json:"n"`
	}
	all := make([]map[string]int, 450)
	for i := range all {
		all[i] = map[string]int{"n": i}
	}
	got, err := ListPagedUpTo("xPage", 50, func(limit, offset int) (any, bool, error) {
		return all, false, nil // ignores limit and offset
	}, func() ([]row, error) { return nil, errors.New("old field must not be read") })
	if err != nil || len(got) != 50 || got[0].N != 0 || got[49].N != 49 {
		t.Fatalf("%d rows, %v; want exactly 50", len(got), err)
	}
	// and one that over-delivers on the LAST of several pages
	calls := 0
	got, err = ListPagedUpTo("xPage", 230, func(limit, offset int) (any, bool, error) {
		calls++
		return all[offset : offset+200], true, nil // always a full 200 even when asked for 30
	}, func() ([]row, error) { return nil, errors.New("old field must not be read") })
	if err != nil || len(got) != 230 || calls != 2 {
		t.Fatalf("%d rows after %d pages, %v; want 230 after 2", len(got), calls, err)
	}
}

// The fallback is decided on the FIRST page only: the same rejection on page 2 is that page's own failure, returned as
// it is, and the old field is not read (it would answer a different, shorter list than the one half read).
func TestListPagedDoesNotFallBackOnALaterPage4651(t *testing.T) {
	rejection := unknownFieldError4651("xPage")
	_, err := ListPaged("xPage", func(limit, offset int) (any, bool, error) {
		if offset == 0 {
			return []map[string]int{{"n": 1}}, true, nil
		}
		return nil, false, rejection
	}, func() ([]struct{}, error) { t.Fatal("the old field was read after page 1 answered"); return nil, nil })
	if err == nil || err.Error() != rejection.Error() {
		t.Fatalf("err=%v, want the page-2 rejection itself", err)
	}
}

// Any other first-page failure is returned as it is, and the old field (which here answers rows) is not read: a
// mutant that falls back on every error turns this red.
func TestListPagedFallsBackOnlyOnTheUnknownFieldRejection4651(t *testing.T) {
	for name, perr := range map[string]error{
		"plain":            errors.New("boom"),
		"another field":    unknownFieldError4651("otherPage"),
		"mentions in text": errors.New(`Cannot query field "xPage" on type "Query".`),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ListPaged("xPage", func(limit, offset int) (any, bool, error) {
				return nil, false, perr
			}, func() ([]int, error) { return []int{1, 2, 3}, nil })
			if err == nil || got != nil {
				t.Fatalf("got %v, %v: a non-matching failure must be returned, not answered from the old field", got, err)
			}
		})
	}
	got, err := ListPaged("xPage", func(limit, offset int) (any, bool, error) {
		return nil, false, unknownFieldError4651("xPage")
	}, func() ([]int, error) { return []int{1, 2, 3}, nil })
	if err != nil || len(got) != 3 {
		t.Fatalf("the exact rejection must fall back: %v %v", got, err)
	}
}

// unknownFieldError4651 is the exact parsed rejection an older server gives for a Query field it lacks.
func unknownFieldError4651(field string) error {
	return gqlerror.List{{Message: `Cannot query field "` + field + `" on type "Query".`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}
}
