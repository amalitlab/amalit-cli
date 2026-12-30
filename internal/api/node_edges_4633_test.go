package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
)

// edgeServer4633 answers the edge operations for one node with outN outgoing
// and inN incoming edges, as the page fields (or, older, the old fields) do.
type edgeServer4633 struct {
	outN, inN int
	older     bool
	ops       []string
	vars      []map[string]int
}

func (s *edgeServer4633) client() graphql.Client {
	return fn4633(func(_ context.Context, q *graphql.Request, r *graphql.Response) error {
		s.ops = append(s.ops, q.OpName)
		b, _ := json.Marshal(q.Variables)
		var v map[string]json.RawMessage
		_ = json.Unmarshal(b, &v)
		num := func(k string) int {
			var n int
			_ = json.Unmarshal(v[k], &n)
			return n
		}
		row := func(kind string, i int) string {
			far := fmt.Sprintf(`"%s":{"id":"n%d","name":"N%d","loc":"l:%d","urn":"u%d","memoryId":"m"}`, kind, i, i, i, i)
			return fmt.Sprintf(`{"type":"relation","id":"%s%d","name":"e","loc":"e:%d","isRunnable":false,"priority":0,"data":null,%s}`, kind, i, i, far)
		}
		page := func(kind string, n, offset, limit int) string {
			end := offset + limit
			if end > n {
				end = n
			}
			rows := []string{}
			for i := offset; i < end; i++ {
				rows = append(rows, row(kind, i))
			}
			return fmt.Sprintf(`{"total":%d,"hasMore":%v,"items":[%s]}`, n, end < n, strings.Join(rows, ","))
		}
		var data string
		switch q.OpName {
		case "PageFieldsProbe":
			if s.older {
				return validation4633()
			}
			data = `{"node":null,"commentThreads":{"items":[]}}`
		case "NodeEdgesPages":
			s.vars = append(s.vars, map[string]int{"outLimit": num("outLimit"), "outOffset": num("outOffset"), "inLimit": num("inLimit"), "inOffset": num("inOffset")})
			data = fmt.Sprintf(`{"node":{"id":"x","outgoingEdgesPage":%s,"incomingEdgesPage":%s}}`, page("target", s.outN, num("outOffset"), num("outLimit")), page("source", s.inN, num("inOffset"), num("inLimit")))
		case "NodeEdgesLegacy":
			outs, ins := []string{}, []string{}
			for i := 0; i < s.outN; i++ {
				outs = append(outs, row("target", i))
			}
			for i := 0; i < s.inN; i++ {
				ins = append(ins, row("source", i))
			}
			data = fmt.Sprintf(`{"node":{"id":"x","outgoingEdges":[%s],"incomingEdges":[%s]}}`, strings.Join(outs, ","), strings.Join(ins, ","))
		default:
			return fmt.Errorf("unexpected op %s", q.OpName)
		}
		return json.Unmarshal([]byte(data), r.Data)
	})
}

// A node with more edges than one page lists every edge, both directions, in
// order, with no duplicate (cli#4633). Before: no page loop.
func TestReadNodeEdgesPagesBothDirections4633(t *testing.T) {
	s := &edgeServer4633{outN: 450, inN: 230}
	got, err := ReadNodeEdges(context.Background(), s.client(), "node-ref")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Outgoing) != 450 || len(got.Incoming) != 230 {
		t.Fatalf("out=%d in=%d", len(got.Outgoing), len(got.Incoming))
	}
	for i, e := range got.Outgoing {
		if e.ID != fmt.Sprintf("target%d", i) || e.Target == nil || e.Target.Loc != fmt.Sprintf("l:%d", i) || e.Source != nil {
			t.Fatalf("outgoing %d: %+v", i, e)
		}
	}
	for i, e := range got.Incoming {
		if e.ID != fmt.Sprintf("source%d", i) || e.Source == nil || e.Target != nil {
			t.Fatalf("incoming %d: %+v", i, e)
		}
	}
	// Three rounds, both directions together; the direction that ends first asks a count only afterwards.
	if len(s.vars) != 3 {
		t.Fatalf("rounds: %v", s.vars)
	}
	if s.vars[2]["inLimit"] != 0 || s.vars[2]["outOffset"] != 400 {
		t.Fatalf("last round: %v", s.vars[2])
	}
}

func TestReadNodeEdgesShortListIsOneRound4633(t *testing.T) {
	s := &edgeServer4633{outN: 3, inN: 0}
	got, err := ReadNodeEdges(context.Background(), s.client(), "r")
	if err != nil || len(got.Outgoing) != 3 || len(got.Incoming) != 0 || len(s.vars) != 1 {
		t.Fatal(err, got, s.vars)
	}
}

// A server with no page fields answers through the old fields, and is never
// sent a page operation.
func TestReadNodeEdgesAgainstAnOlderServer4633(t *testing.T) {
	s := &edgeServer4633{outN: 450, inN: 5, older: true}
	got, err := ReadNodeEdges(context.Background(), s.client(), "r")
	if err != nil || len(got.Outgoing) != 450 || len(got.Incoming) != 5 {
		t.Fatal(err, len(got.Outgoing))
	}
	for _, op := range s.ops {
		if op == "NodeEdgesPages" {
			t.Fatalf("an older server was sent %s", op)
		}
	}
}

func TestReadNodeEdgesRefusesALongerThanCapList4633(t *testing.T) {
	s := &edgeServer4633{outN: PageSize*(MaxPages+1) + 1}
	_, err := ReadNodeEdges(context.Background(), s.client(), "r")
	if err == nil || !strings.Contains(err.Error(), "edges of r") {
		t.Fatalf("cap not reported: %v", err)
	}
}

// A node that vanishes between two pages must not return the rows read so far as if they were the whole list (blind F3).
func TestReadNodeEdgesNodeVanishingMidReadIsAnError4633(t *testing.T) {
	s := &edgeServer4633{outN: 450}
	inner := s.client()
	calls := 0
	c := fn4633(func(ctx context.Context, q *graphql.Request, r *graphql.Response) error {
		if q.OpName == "NodeEdgesPages" {
			calls++
			if calls == 2 {
				return json.Unmarshal([]byte(`{"node":null}`), r.Data)
			}
		}
		return inner.MakeRequest(ctx, q, r)
	})
	got, err := ReadNodeEdges(context.Background(), c, "r")
	if err == nil {
		t.Fatalf("a partial list was returned: %d rows", len(got.Outgoing))
	}
}
