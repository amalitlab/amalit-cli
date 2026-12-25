package pagedread

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

func key(s string) string { return s }

// rows serves a fixed list in pages of at most `serve` rows whatever the limit asked, and records the requests.
func rows(all []string, serve int, hasMore func(off, n int) bool) (Fetch[string], *[]int) {
	var offsets []int
	return func(_ context.Context, limit, offset *int) (Page[string], error) {
		off := 0
		if offset != nil {
			off = *offset
		}
		offsets = append(offsets, off)
		end := off + serve
		if end > len(all) {
			end = len(all)
		}
		items := append([]string{}, all[off:end]...)
		return Page[string]{Items: items, Total: len(all), HasMore: hasMore(off, len(items))}, nil
	}, &offsets
}

func TestReadAllAdvancesByRowsReceivedAndStopsOnHasMore(t *testing.T) {
	all := []string{"a", "b", "c", "d", "e"}
	// The server serves 2 a page though 200 were asked: the offset must follow the rows received, not the limit.
	fetch, offsets := rows(all, 2, func(off, n int) bool { return off+n < len(all) })
	got, err := ReadAll(context.Background(), fetch, key, &bytes.Buffer{}, "the")
	if err != nil || strings.Join(got, "") != "abcde" {
		t.Fatalf("got %v, %v", got, err)
	}
	if len(*offsets) != 3 || (*offsets)[1] != 2 || (*offsets)[2] != 4 {
		t.Fatalf("offsets %v", *offsets)
	}
}

func TestReadAllDoesNotStopOnAShortPage(t *testing.T) {
	all := []string{"a", "b", "c"}
	// A short page that still says hasMore is read on; stopping on "fewer than asked" would lose "c".
	fetch, _ := rows(all, 1, func(off, n int) bool { return off+n < len(all) })
	got, err := ReadAll(context.Background(), fetch, key, &bytes.Buffer{}, "the")
	if err != nil || len(got) != 3 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestReadAllDoesNotStopOnTotal(t *testing.T) {
	// total says 2 but hasMore says more: hasMore decides.
	n := 0
	fetch := func(context.Context, *int, *int) (Page[string], error) {
		n++
		return Page[string]{Items: []string{strconv.Itoa(n)}, Total: 2, HasMore: n < 4}, nil
	}
	got, err := ReadAll(context.Background(), fetch, key, &bytes.Buffer{}, "the")
	if err != nil || len(got) != 4 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestReadAllRefusesAnEmptyPageThatSaysMore(t *testing.T) {
	fetch := func(context.Context, *int, *int) (Page[string], error) {
		return Page[string]{Items: []string{}, Total: 9, HasMore: true}, nil
	}
	_, err := ReadAll(context.Background(), fetch, key, &bytes.Buffer{}, "the")
	if err == nil || exitcode.FromError(err) != exitcode.Unavailable {
		t.Fatalf("want unavailable, got %v", err)
	}
}

func TestReadAllStopsAnEndlessList(t *testing.T) {
	n := 0
	fetch := func(context.Context, *int, *int) (Page[string], error) {
		n++
		return Page[string]{Items: []string{strconv.Itoa(n)}, Total: 1, HasMore: true}, nil
	}
	_, err := ReadAll(context.Background(), fetch, key, &bytes.Buffer{}, "the")
	if err == nil || n != maxRequests {
		t.Fatalf("want a stop after %d requests, got %d, %v", maxRequests, n, err)
	}
}

func TestReadAllDropsRepeatsAndWarnsOnce(t *testing.T) {
	pages := [][]string{{"a", "b"}, {"b", "c"}, {"c", "d"}}
	i := 0
	fetch := func(context.Context, *int, *int) (Page[string], error) {
		p := Page[string]{Items: pages[i], Total: 4, HasMore: i < 2}
		i++
		return p, nil
	}
	var warn bytes.Buffer
	got, err := ReadAll(context.Background(), fetch, key, &warn, "the")
	if err != nil || strings.Join(got, "") != "abcd" {
		t.Fatalf("got %v, %v", got, err)
	}
	if strings.Count(warn.String(), "changed while reading") != 1 {
		t.Fatalf("want one warning, got %q", warn.String())
	}
}

func TestReadAllWarnsWhenTotalChanges(t *testing.T) {
	i := 0
	fetch := func(context.Context, *int, *int) (Page[string], error) {
		i++
		return Page[string]{Items: []string{strconv.Itoa(i)}, Total: 10 + i, HasMore: i < 2}, nil
	}
	var warn bytes.Buffer
	if _, err := ReadAll(context.Background(), fetch, key, &warn, "the"); err != nil || !strings.Contains(warn.String(), "list changed while reading") {
		t.Fatalf("want a warning, got %q, %v", warn.String(), err)
	}
}

func TestReadAllIsQuietWhenNothingMoved(t *testing.T) {
	fetch, _ := rows([]string{"a", "b", "c"}, 2, func(off, n int) bool { return off+n < 3 })
	var warn bytes.Buffer
	if _, err := ReadAll(context.Background(), fetch, key, &warn, "the"); err != nil || warn.Len() != 0 {
		t.Fatalf("want no warning, got %q, %v", warn.String(), err)
	}
}

func TestResolveRange(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		ok     bool
		limit  int
		offset int
		paged  bool
	}{
		{nil, true, -1, -1, false},
		{[]string{"--limit", "0"}, true, 0, -1, true},
		{[]string{"--limit", "200"}, true, 200, -1, true},
		{[]string{"--limit", "201"}, false, 0, 0, false},
		{[]string{"--limit", "-1"}, false, 0, 0, false},
		{[]string{"--offset", "0"}, true, -1, 0, true},
		{[]string{"--offset", "-1"}, false, 0, 0, false},
	} {
		var pf Flags
		cmd := &cobra.Command{Use: "x"}
		pf.Add(cmd, "rows")
		_ = cmd.ParseFlags(tc.args)
		l, o, paged, err := pf.Resolve(cmd)
		if (err == nil) != tc.ok {
			t.Fatalf("%v: err = %v", tc.args, err)
		}
		if !tc.ok {
			if exitcode.FromError(err) != exitcode.Usage {
				t.Fatalf("%v: want usage, got %v", tc.args, err)
			}
			continue
		}
		if paged != tc.paged || (tc.limit < 0) != (l == nil) || (tc.limit >= 0 && *l != tc.limit) || (tc.offset < 0) != (o == nil) || (tc.offset >= 0 && *o != tc.offset) {
			t.Fatalf("%v: got %v %v %v", tc.args, l, o, paged)
		}
	}
}

func TestFooter(t *testing.T) {
	zero := 0
	var b bytes.Buffer
	_ = Footer(&b, 2, 9, true, 4, "things", nil)
	if got := b.String(); !strings.Contains(got, "showing 2 of 9 (things)") || !strings.Contains(got, "more follow: --offset 6") {
		t.Fatal(got)
	}
	b.Reset()
	_ = Footer(&b, 2, 2, false, 0, "things", nil)
	if b.Len() != 0 {
		t.Fatalf("a page holding the whole list prints no footer: %q", b.String())
	}
	b.Reset()
	_ = Footer(&b, 0, 9, true, 0, "things", &zero)
	if got := b.String(); !strings.Contains(got, "total 9") || strings.Contains(got, "empty") || strings.Contains(got, "showing") {
		t.Fatalf("--limit 0 prints the count, not a fault: %q", got)
	}
	b.Reset()
	_ = Footer(&b, 0, 9, true, 4, "things", nil)
	if strings.Contains(b.String(), "--offset") {
		t.Fatalf("an empty page names no next offset: %q", b.String())
	}
	b.Reset()
	_ = Footer(&b, 2, 2, true, 4, "things", nil)
	if !strings.Contains(b.String(), "more follow: --offset 6") {
		t.Fatalf("hasMore with a full total still names the next offset: %q", b.String())
	}
	b.Reset()
	_ = Footer(&b, 0, 0, true, 4, "things", nil)
	if got := b.String(); strings.Contains(got, "--offset") || !strings.Contains(got, "this page was empty") {
		t.Fatalf("an empty page that says more is reported, with no next offset: %q", got)
	}
}
