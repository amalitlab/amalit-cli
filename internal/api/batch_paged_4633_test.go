package api

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
)

// pagedBatchServer4633 answers NodeBatchPaged / NodeBatchEdgesTail for nodes with the given edge counts.
type pagedBatchServer4633 struct {
	outN, inN map[string]int
	ops       []string
	tails     []string
}

func (s *pagedBatchServer4633) client() graphql.Client {
	return fn4633(func(_ context.Context, q *graphql.Request, r *graphql.Response) error {
		s.ops = append(s.ops, q.OpName)
		b, _ := json.Marshal(q.Variables)
		var v map[string]json.RawMessage
		_ = json.Unmarshal(b, &v)
		num := func(k string) int { var n int; _ = json.Unmarshal(v[k], &n); return n }
		str := func(k string) string { var x string; _ = json.Unmarshal(v[k], &x); return x }
		out := func(id string, from, limit int) string {
			n := s.outN[id]
			end := min(from+limit, n)
			rows := []string{}
			for i := from; i < end; i++ {
				rows = append(rows, fmt.Sprintf(`{"type":"relation","id":"%s-o%d","name":"e","loc":"e:%d","description":null,"isRunnable":false,"priority":0,"condition":null,"data":null,"target":{"id":"t%d","loc":"l","memoryId":"m"}}`, id, i, i, i))
			}
			return fmt.Sprintf(`{"hasMore":%v,"items":[%s]}`, end < n, strings.Join(rows, ","))
		}
		in := func(id string, from, limit int) string {
			n := s.inN[id]
			end := min(from+limit, n)
			rows := []string{}
			for i := from; i < end; i++ {
				rows = append(rows, fmt.Sprintf(`{"type":"relation","id":"%s-i%d","name":"e","loc":"e:%d","priority":0,"isRunnable":false,"data":null,"source":{"id":"s%d","loc":"l","memoryId":"m"}}`, id, i, i, i))
			}
			return fmt.Sprintf(`{"hasMore":%v,"items":[%s]}`, end < n, strings.Join(rows, ","))
		}
		switch q.OpName {
		case "PageFieldsProbe":
			return json.Unmarshal([]byte(`{"node":null,"commentThreads":{"items":[]}}`), r.Data)
		case "NodeBatchPaged":
			var refs []string
			_ = json.Unmarshal(v["refs"], &refs)
			lim := num("edgeLimit")
			nodes := []string{}
			for _, id := range refs {
				nodes = append(nodes, fmt.Sprintf(`{"id":%q,"loc":%q,"outgoingEdgesPage":%s,"incomingEdgesPage":%s}`, id, id, out(id, 0, lim), in(id, 0, lim)))
			}
			return json.Unmarshal([]byte(`{"nodeBatch":{"nodes":[`+strings.Join(nodes, ",")+`],"omitted":[],"unavailable":[],"truncated":false}}`), r.Data)
		case "NodeBatchEdgesTail":
			id := str("ref")
			s.tails = append(s.tails, fmt.Sprintf("%s out@%d/%d in@%d/%d", id, num("outOffset"), num("outLimit"), num("inOffset"), num("inLimit")))
			return json.Unmarshal([]byte(fmt.Sprintf(`{"node":{"id":%q,"outgoingEdgesPage":%s,"incomingEdgesPage":%s}}`, id, out(id, num("outOffset"), num("outLimit")), in(id, num("inOffset"), num("inLimit")))), r.Data)
		}
		return fmt.Errorf("unexpected op %s", q.OpName)
	})
}

// A node with more edges than the batch's first page is completed by its own tail read, in order and without a
// duplicate; a node that fits is never read again (cli#4633; the multi-node ops read the first page inline).
func TestReadNodeBatchPagedCompletesOnlyTheNodesWithMore4633(t *testing.T) {
	s := &pagedBatchServer4633{outN: map[string]int{"big": 450, "small": 3}, inN: map[string]int{"big": 12, "small": 0}}
	resp, err := ReadNodeBatch(context.Background(), s.client(), []string{"big", "small"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.NodeBatch.Nodes) != 2 {
		t.Fatalf("nodes=%d", len(resp.NodeBatch.Nodes))
	}
	big, small := resp.NodeBatch.Nodes[0], resp.NodeBatch.Nodes[1]
	if len(big.OutgoingEdges) != 450 || len(big.IncomingEdges) != 12 || len(small.OutgoingEdges) != 3 || len(small.IncomingEdges) != 0 {
		t.Fatalf("big %d/%d small %d/%d", len(big.OutgoingEdges), len(big.IncomingEdges), len(small.OutgoingEdges), len(small.IncomingEdges))
	}
	for i, e := range big.OutgoingEdges {
		if e.Id != fmt.Sprintf("big-o%d", i) || e.Target == nil {
			t.Fatalf("outgoing %d: %+v", i, e)
		}
	}
	for i, e := range big.IncomingEdges {
		if e.Id != fmt.Sprintf("big-i%d", i) || e.Source == nil {
			t.Fatalf("incoming %d: %+v", i, e)
		}
	}
	for _, tail := range s.tails {
		if !strings.HasPrefix(tail, "big ") {
			t.Fatalf("a node that fit the first page was read again: %v", s.tails)
		}
	}
	if len(s.tails) == 0 {
		t.Fatal("the long node was never completed")
	}
}

// The paged read yields what the old read yields, field for field (blind F1): one node whose edges carry every selected
// field, read by a server with the page fields and by one without, with the memory + prefix form too.
func TestReadNodeBatchPagedEqualsLegacyFieldForField4633(t *testing.T) {
	node := `"id":"n1","urn":"hrn:node:o:m:a","loc":"a","name":"A","memoryId":"m1","tags":["x"],"content":"body","seq":3,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-02T00:00:00Z"`
	out := `{"type":"relation","id":"e1","name":"n","loc":"e:1","description":"d","isRunnable":true,"priority":3,"condition":{"a":1},"data":{"crossMemory":true},"target":{"id":"t1","loc":"t:1","memoryId":"m2"}}`
	in := `{"type":"next","id":"e2","name":"m","loc":"e:2","priority":4,"isRunnable":false,"data":{"k":"v"},"source":{"id":"s1","loc":"s:1","memoryId":"m3"}}`
	var memVar, prefixVar json.RawMessage
	client := func(older bool) graphql.Client {
		return fn4633(func(_ context.Context, q *graphql.Request, r *graphql.Response) error {
			b, _ := json.Marshal(q.Variables)
			var v map[string]json.RawMessage
			_ = json.Unmarshal(b, &v)
			switch q.OpName {
			case "PageFieldsProbe":
				if older {
					return validation4633()
				}
				return json.Unmarshal([]byte(`{"node":null,"commentThreads":{"items":[]}}`), r.Data)
			case "NodeBatch":
				memVar, prefixVar = v["memory"], v["locPrefix"]
				return json.Unmarshal([]byte(`{"nodeBatch":{"nodes":[{`+node+`,"outgoingEdges":[`+out+`],"incomingEdges":[`+in+`]}],"omitted":[],"unavailable":[],"truncated":false}}`), r.Data)
			case "NodeBatchPaged":
				if string(v["memory"]) != string(memVar) || string(v["locPrefix"]) != string(prefixVar) {
					return fmt.Errorf("memory/prefix not passed through: %s %s", v["memory"], v["locPrefix"])
				}
				return json.Unmarshal([]byte(`{"nodeBatch":{"nodes":[{`+node+`,"outgoingEdgesPage":{"hasMore":false,"items":[`+out+`]},"incomingEdgesPage":{"hasMore":false,"items":[`+in+`]}}],"omitted":[],"unavailable":[],"truncated":false}}`), r.Data)
			}
			return fmt.Errorf("unexpected op %s", q.OpName)
		})
	}
	mem, prefix := "m1", "a:"
	for _, form := range []struct {
		name         string
		refs         []string
		memory, pref *string
	}{{"refs", []string{"n1"}, nil, nil}, {"memory+prefix", nil, &mem, &prefix}} {
		old, err := ReadNodeBatch(context.Background(), client(true), form.refs, form.memory, form.pref)
		if err != nil {
			t.Fatal(form.name, err)
		}
		got, err := ReadNodeBatch(context.Background(), client(false), form.refs, form.memory, form.pref)
		if err != nil {
			t.Fatal(form.name, err)
		}
		if !reflect.DeepEqual(old, got) {
			a, _ := json.MarshalIndent(old, "", " ")
			b, _ := json.MarshalIndent(got, "", " ")
			t.Fatalf("%s: paged differs from legacy\nlegacy: %s\npaged: %s", form.name, a, b)
		}
		if len(got.NodeBatch.Nodes[0].OutgoingEdges) != 1 || got.NodeBatch.Nodes[0].OutgoingEdges[0].Data == nil {
			t.Fatal("fixture lost its edges")
		}
	}
}
