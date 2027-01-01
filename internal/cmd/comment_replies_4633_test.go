package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func reply4633(i int) string {
	return strings.Replace(commentResult, `"id":"c1"`, fmt.Sprintf(`"id":"r%d"`, i), 1)
}

func replies4633(from, to int) string {
	rows := []string{}
	for i := from; i < to; i++ {
		rows = append(rows, reply4633(i))
	}
	return strings.Join(rows, ",")
}

type threadServer4633 struct {
	t       *testing.T
	total   int  // replies in the one thread
	older   bool // a server with no page fields
	ops     []string
	replyOf []string // variables of each CommentThreadRepliesPage
}

func (s *threadServer4633) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Op        string                     `json:"operationName"`
			Variables map[string]json.RawMessage `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.ops = append(s.ops, req.Op)
		w.Header().Set("Content-Type", "application/json")
		page := func(offset, limit int) (string, bool) {
			end := offset + limit
			if end > s.total {
				end = s.total
			}
			return replies4633(offset, end), end < s.total
		}
		switch req.Op {
		case "PageFieldsProbe":
			if s.older {
				fmt.Fprint(w, `{"errors":[{"message":"Cannot query field \"outgoingEdgesPage\" on type \"Node\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`)
				return
			}
			fmt.Fprint(w, `{"data":{"node":null,"commentThreads":{"items":[]}}}`)
		case "CommentThreads": // the old field: at most the first 200
			rows, _ := page(0, 200)
			fmt.Fprintf(w, `{"data":{"commentThreads":{"total":1,"items":[{"root":%s,"replies":[%s],"replyCount":%d}]}}}`, reply4633(0), rows, s.total)
		case "CommentThreadsPaged":
			var limit int
			_ = json.Unmarshal(req.Variables["replyLimit"], &limit)
			rows, more := page(0, limit)
			fmt.Fprintf(w, `{"data":{"commentThreads":{"total":1,"items":[{"root":%s,"replyCount":%d,"repliesPage":{"total":%d,"hasMore":%v,"items":[%s]}}]}}}`, reply4633(0), s.total, s.total, more, rows)
		case "CommentThreadRepliesPage":
			var off, limit int
			_ = json.Unmarshal(req.Variables["replyOffset"], &off)
			_ = json.Unmarshal(req.Variables["replyLimit"], &limit)
			s.replyOf = append(s.replyOf, string(req.Variables["replyOffset"]))
			rows, more := page(off, limit)
			fmt.Fprintf(w, `{"data":{"commentThreads":{"items":[{"root":{"id":"r0"},"repliesPage":{"total":%d,"hasMore":%v,"items":[%s]}}]}}}`, s.total, more, rows)
		default:
			s.t.Errorf("unexpected op %s", req.Op)
		}
	}
}

func listThread4633(t *testing.T, s *threadServer4633) (replies []struct{ ID string }, replyCount int, out string) {
	t.Helper()
	writeTeamBinding(t)
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	setTeamBindingServer(t, srv.URL)
	f, buf := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"comment", "list", "target", "-m", "hrn:mem:acme.com:kb", "--json", "--server", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var dto struct {
		Items []struct {
			Replies    []struct{ ID string }
			ReplyCount int
		}
	}
	if err := json.Unmarshal([]byte(buf.String()), &dto); err != nil || len(dto.Items) != 1 {
		t.Fatal(err, buf.String())
	}
	return dto.Items[0].Replies, dto.Items[0].ReplyCount, buf.String()
}

// A thread with more replies than one page lists every reply, in order
// (cli#4633, cor:api:120:04). Before: the old field's first 200 only.
func TestCommentListReadsEveryReplyOfALongThread4633(t *testing.T) {
	s := &threadServer4633{t: t, total: 450}
	replies, count, out := listThread4633(t, s)
	if len(replies) != 450 || count != 450 {
		t.Fatalf("replies=%d replyCount=%d", len(replies), count)
	}
	for i, r := range replies {
		if r.ID != fmt.Sprintf("r%d", i) {
			t.Fatalf("reply %d is %s: order or duplicate", i, r.ID)
		}
	}
	if strings.Contains(out, "later replies are not available") {
		t.Fatal("a complete read must not claim a truncation")
	}
	if strings.Join(s.replyOf, ",") != "20,220,420" {
		t.Fatalf("tail offsets %v ops %v", s.replyOf, s.ops)
	}
}

// A server with no page fields keeps working: the probe refuses at validation
// (decided by the code, not the text), and the old field serves its first 200
// with the existing "showing the oldest" notice.
func TestCommentListAgainstAnOlderServer4633(t *testing.T) {
	s := &threadServer4633{t: t, total: 450, older: true}
	replies, count, _ := listThread4633(t, s)
	if len(replies) != 200 || count != 450 {
		t.Fatalf("replies=%d replyCount=%d", len(replies), count)
	}
	for _, op := range s.ops {
		if op == "CommentThreadsPaged" || op == "CommentThreadRepliesPage" {
			t.Fatalf("an older server was sent %s", op)
		}
	}
}

func TestCommentListShortThreadIsOneRead4633(t *testing.T) {
	s := &threadServer4633{t: t, total: 3}
	replies, _, _ := listThread4633(t, s)
	if len(replies) != 3 || len(s.replyOf) != 0 {
		t.Fatalf("replies=%d tail reads=%v", len(replies), s.replyOf)
	}
}
