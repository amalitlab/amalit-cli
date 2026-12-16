package api

import (
	"errors"
	"reflect"
	"testing"
)

func cursorPtr(s string) *string { return &s }

func idOf(s string) *string { return &s }

// cli#3985: the cursor, not the page's length or total, decides the end.
func TestCollectCursorFollowsNextCursor3985(t *testing.T) {
	pages := map[string]CursorPage[string]{
		"":   {Items: []string{"a"}, HasMore: true, Next: cursorPtr("c1")},
		"c1": {Items: []string{"b", "c"}, HasMore: true, Next: cursorPtr("c2")},
		"c2": {Items: []string{"d"}},
	}
	var afters []string
	rows, err := CollectCursor(func(after *string) (CursorPage[string], error) {
		k := ""
		if after != nil {
			k = *after
		}
		afters = append(afters, k)
		return pages[k], nil
	}, idOf)
	if err != nil || !reflect.DeepEqual(rows, []string{"a", "b", "c", "d"}) {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if !reflect.DeepEqual(afters, []string{"", "c1", "c2"}) {
		t.Errorf("after values %v", afters)
	}
}

func TestCollectCursorRefusesAContradictedPage3985(t *testing.T) {
	first := CursorPage[string]{Items: []string{"a"}, HasMore: true, Next: cursorPtr("c1")}
	for name, second := range map[string]CursorPage[string]{
		"more without cursor": {Items: []string{"b"}, HasMore: true},
		"cursor without more": {Items: []string{"b"}, Next: cursorPtr("c2")},
		"empty page, more":    {HasMore: true, Next: cursorPtr("c2")},
		"repeated cursor":     {Items: []string{"b"}, HasMore: true, Next: cursorPtr("c1")},
		"repeated ID":         {Items: []string{"a"}},
	} {
		t.Run(name, func(t *testing.T) {
			n := 0
			rows, err := CollectCursor(func(after *string) (CursorPage[string], error) {
				n++
				if n == 1 {
					return first, nil
				}
				return second, nil
			}, idOf)
			if err == nil || rows != nil {
				t.Fatalf("rows=%v err=%v, want an error and no rows", rows, err)
			}
			if n > 2 {
				t.Errorf("kept reading after the contradiction: %d fetches", n)
			}
		})
	}
}

func TestCollectCursorFetchErrorDiscardsRows3985(t *testing.T) {
	boom := errors.New("later page refused")
	n := 0
	rows, err := CollectCursor(func(*string) (CursorPage[string], error) {
		n++
		if n == 2 {
			return CursorPage[string]{}, boom
		}
		return CursorPage[string]{Items: []string{"a"}, HasMore: true, Next: cursorPtr("c1")}, nil
	}, idOf)
	if !errors.Is(err, boom) || rows != nil {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
}

// A nil identity leaves a nullable row to the caller, as CollectHasMore does.
func TestCollectCursorNilIdentityKeepsRow3985(t *testing.T) {
	rows, err := CollectCursor(func(*string) (CursorPage[string], error) {
		return CursorPage[string]{Items: []string{"x", "x"}}, nil
	}, func(string) *string { return nil })
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
}
