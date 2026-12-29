package api

import (
	"errors"
	"testing"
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

// hasMore with no rows would loop on the same offset: it is refused, not spun.
func TestListPagedRefusesAnEmptyPageThatSaysMore4632(t *testing.T) {
	_, err := ListPaged("xPage", func(limit, offset int) (any, bool, error) {
		return []int{}, true, nil
	}, func() ([]int, error) { return nil, nil })
	if err == nil {
		t.Fatal("hasMore with no rows must be an error")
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
