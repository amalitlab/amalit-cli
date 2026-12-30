package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
)

// `edge list <node>` reads every attributed edge through the page fields (cli#4633), both directions, in order.
func TestReadNodeEdgesAttributedPagesToTheEnd4633(t *testing.T) {
	const outN, inN = 430, 210
	rounds := 0
	c := fn4633(func(_ context.Context, q *graphql.Request, r *graphql.Response) error {
		b, _ := json.Marshal(q.Variables)
		var v map[string]int
		_ = json.Unmarshal(b, &v)
		switch q.OpName {
		case "PageFieldsProbe":
			return json.Unmarshal([]byte(`{"node":null,"commentThreads":{"items":[]}}`), r.Data)
		case "NodeEdgesAttributedPages":
			rounds++
			page := func(kind string, n, off, lim int) string {
				end := min(off+lim, n)
				rows := []string{}
				for i := off; i < end; i++ {
					rows = append(rows, fmt.Sprintf(`{"type":"relation","id":"%s%d","name":"e","loc":"e:%d","isRunnable":false,"priority":0,"createdAt":"2026-01-01T00:00:00Z","updatedAt":null,"createdByUser":{"handle":"h","urn":"u"},"updatedByUser":null,%q:{"id":"f%d","loc":"l","memoryId":"m"}}`, kind, i, i, kind, i))
				}
				return fmt.Sprintf(`{"hasMore":%v,"items":[%s]}`, end < n, strings.Join(rows, ","))
			}
			return json.Unmarshal([]byte(fmt.Sprintf(`{"node":{"id":"x","outgoingEdgesPage":%s,"incomingEdgesPage":%s}}`, page("target", outN, v["outOffset"], v["outLimit"]), page("source", inN, v["inOffset"], v["inLimit"]))), r.Data)
		}
		return fmt.Errorf("unexpected op %s", q.OpName)
	})
	got, err := ReadNodeEdgesAttributed(context.Background(), c, "x")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || len(got.Outgoing) != outN || len(got.Incoming) != inN || rounds != 3 {
		t.Fatalf("found=%v out=%d in=%d rounds=%d", got.Found, len(got.Outgoing), len(got.Incoming), rounds)
	}
	for i, e := range got.Outgoing {
		if e.Id != fmt.Sprintf("target%d", i) || e.Target == nil || e.CreatedByUser == nil || e.CreatedByUser.Handle == nil {
			t.Fatalf("outgoing %d: %+v", i, e)
		}
	}
	for i, e := range got.Incoming {
		if e.Id != fmt.Sprintf("source%d", i) || e.Source == nil {
			t.Fatalf("incoming %d: %+v", i, e)
		}
	}
}
