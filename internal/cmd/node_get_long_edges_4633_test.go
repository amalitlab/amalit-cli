package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// cli#4633 (blind F3): the command-level test of a long edge list through the PAGE FIELDS. Every other command test
// answers the probe as an older server; here the probe is supported and a node has 450 outgoing and 250 incoming
// edges, so `node get --json` must page both directions to the end (three and two pages) and print every row.
func TestNodeGetJSONReadsEveryEdgeThroughThePageFields4633(t *testing.T) {
	const outN, inN = 450, 250
	base, _ := captureGraphQL(t, nodeGetStubs(nodeGetJSON(testNodeURL)))
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var q struct {
			Op   string                     `json:"operationName"`
			Vars map[string]json.RawMessage `json:"variables"`
		}
		_ = json.Unmarshal(raw, &q)
		w.Header().Set("Content-Type", "application/json")
		num := func(k string) int {
			var n int
			_ = json.Unmarshal(q.Vars[k], &n)
			return n
		}
		page := func(kind string, n, offset, limit int) string {
			end := min(offset+limit, n)
			rows := []string{}
			for i := offset; i < end; i++ {
				rows = append(rows, fmt.Sprintf(`{"type":"relation","id":"%s%d","name":"e","loc":"e:%d","isRunnable":false,"priority":0,"data":null,"%s":{"id":"f%d","name":"F","loc":"l:%d","urn":"u%d","memoryId":"m"}}`, kind, i, i, kind, i, i, i))
			}
			return fmt.Sprintf(`{"total":%d,"hasMore":%v,"items":[%s]}`, n, end < n, strings.Join(rows, ","))
		}
		switch q.Op {
		case "PageFieldsProbe":
			_, _ = w.Write([]byte(`{"data":{"node":null,"commentThreads":{"items":[]}}}`))
		case "NodeEdgesPages":
			pages = append(pages, fmt.Sprintf("out@%d in@%d", num("outOffset"), num("inOffset")))
			_, _ = fmt.Fprintf(w, `{"data":{"node":{"id":"n1","outgoingEdgesPage":%s,"incomingEdgesPage":%s}}}`, page("target", outN, num("outOffset"), num("outLimit")), page("source", inN, num("inOffset"), num("inLimit")))
		default:
			resp, err := http.Post(base.URL, "application/json", bytes.NewReader(raw))
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			_, _ = io.Copy(w, resp.Body)
		}
	}))
	t.Cleanup(srv.Close)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "get", testNodeURN, "--json", "--server", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out)
	}
	var got struct {
		Outgoing []map[string]any `json:"outgoingEdges"`
		Incoming []map[string]any `json:"incomingEdges"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(got.Outgoing) != outN || len(got.Incoming) != inN {
		t.Fatalf("outgoing=%d incoming=%d, want %d and %d (pages read: %v)", len(got.Outgoing), len(got.Incoming), outN, inN, pages)
	}
	if len(pages) < 3 {
		t.Fatalf("the long list was read in %d requests, want at least 3: %v", len(pages), pages)
	}
}
