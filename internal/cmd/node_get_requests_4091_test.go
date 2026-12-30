package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4091: a plain `node get <ref>` read the revision before and after the
// content and paid for a request per advisory. These pins COUNT the requests
// a recording proxy sees (REST and GraphQL alike), so a command that goes back
// to a bracket, or sends one read twice, goes red.

// requestRecorder4091 fronts a fake GraphQL server and records every request as
// "GET /path" or the GraphQL operation name, in arrival order.
type requestRecorder4091 struct {
	mu  sync.Mutex
	log []string
}

func (r *requestRecorder4091) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.log...)
}

func recordRequests4091(t *testing.T, backend string) (string, *requestRecorder4091) {
	t.Helper()
	target, err := url.Parse(backend)
	if err != nil {
		t.Fatal(err)
	}
	rec := &requestRecorder4091{}
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.Method + " " + r.URL.Path
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var b struct {
				OperationName string `json:"operationName"`
			}
			_ = json.Unmarshal(raw, &b)
			name = b.OperationName
		}
		rec.mu.Lock()
		rec.log = append(rec.log, name)
		rec.mu.Unlock()
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, rec
}

// withLiveFields4091 adds the revision block to a GetNode answer, as the live
// read's server does: the revision rides the content, so no separate revision
// read is stubbed at all (an unstubbed operation fails the test).
func withLiveFields4091(t *testing.T, node string, extra string) string {
	t.Helper()
	i := strings.LastIndex(node, "}}}")
	if i < 0 {
		t.Fatalf("not a node answer: %s", node)
	}
	return node[:i] + "," + extra + node[i:]
}

func runPlainNodeGet4091(t *testing.T, args ...string) *requestRecorder4091 {
	t.Helper()
	stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
	stubs["GetNodeLive"] = withLiveFields4091(t, nodeGetJSON(testNodeURL), `"revision":12,"authorship":null,"contentValidation":null,"approvalStatus":null`)
	gql, _ := captureGraphQL(t, stubs)
	proxied, rec := recordRequests4091(t, gql.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"node", "get"}, args...), "--server", proxied))
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out)
	}
	return rec
}

func TestNodeGetPlainTextSendsNoRequestTwice4091(t *testing.T) {
	rec := runPlainNodeGet4091(t, testNodeURN)
	seen := map[string]int{}
	for _, op := range rec.list() {
		seen[op]++
	}
	for op, n := range seen {
		if n > 1 {
			t.Errorf("%s sent %d times; the request log was %v", op, n, rec.list())
		}
	}
}

// The bound is stated, not discovered: a text-mode read of one node by URN is
// at most SIX requests — the signing capability probe, the node URN resolve,
// the content (with its revision and stamps), the page-field probe and the
// edge read (cli#4633: the edges left the content read; the probe is asked
// once per client), and the comment summary. The signature summary is a
// seventh only where the server advertises signing, and the lint advisory
// only when asked for; this fake does neither.
const nodeGetTextBound4091 = 6

func TestNodeGetPlainTextRequestBound4091(t *testing.T) {
	rec := runPlainNodeGet4091(t, testNodeURN)
	if got := len(rec.list()); got > nodeGetTextBound4091 {
		t.Errorf("a text-mode node get sent %d requests, bound %d: %v", got, nodeGetTextBound4091, rec.list())
	}
}

func TestNodeGetPlainTextReadsNoSeparateRevision4091(t *testing.T) {
	rec := runPlainNodeGet4091(t, testNodeURN)
	for _, op := range rec.list() {
		if strings.HasPrefix(op, "NodeLiveRevisions") {
			t.Errorf("the revision must ride the content request, not its own: %v", rec.list())
		}
	}
}

// stampsFor4091 is one node state's stamps as the server returns them.
func stampsFor4091(rev int) (authorship, cv, approval string) {
	return taskAuthorship,
		validation("PASS", "PASS", rev),
		`{"state":"APPROVED","approval":{"revision":` + itoa(rev) + `,"approvedAt":"2026-10-01T23:00:00Z","approvedBy":null,"approvedByInfo":"app:abc","hash":"aaaa"}}`
}

func liveAnswer4091(t *testing.T, node string, rev int) string {
	t.Helper()
	a, c, p := stampsFor4091(rev)
	return withLiveFields4091(t, node, `"revision":`+itoa(rev)+`,"authorship":`+a+`,"contentValidation":`+c+`,"approvalStatus":`+p)
}

// The live read and the bracketed read print the same thing, text and --json:
// moving the revision into the content request changes the requests, never the
// output (acceptance: "output does not change").
func TestNodeGetLiveAndBracketedOutputAreIdentical4091(t *testing.T) {
	a, c, p := stampsFor4091(12)
	node := nodeGetJSON(testNodeURL)
	bracket := nodeGetStubs(node)
	bracket["NodeLiveRevisionsContentChecked"] = `{"data":{"nodeBatch":{"truncated":false,"omitted":[],"unavailable":[],"nodes":[{"id":"n1","revision":12,"authorship":` + a + `,"contentValidation":` + c + `,"approvalStatus":` + p + `}]}}}`
	live := nodeGetStubs(node)
	live["GetNodeLive"] = liveAnswer4091(t, node, 12)
	for _, asJSON := range []bool{false, true} {
		args := []string{testNodeURN}
		if asJSON {
			args = append(args, "--json")
		}
		want, _, err := runNodeGet(t, bracket, args...)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := runNodeGet(t, live, args...)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("json=%v: the live read prints differently from the bracketed read\n--- bracketed\n%s\n--- live\n%s", asJSON, want, got)
		}
		if !strings.Contains(got, "12") {
			t.Errorf("json=%v: the revision is missing:\n%s", asJSON, got)
		}
	}
}

// An edit that lands during the read: the node is edited after the URN resolve
// and before the content request. This pins the CLIENT's half: it takes the
// revision and the content from the one answer, never an older revision (a
// second read) beside newer text. The server's half, that one request's fields
// describe one state, is the server's guarantee (get_live.go cites its
// resolvers) and cannot be tested from this fake: its fixture builds body and
// revision from one state by construction.
func TestNodeGetPrintedRevisionIsThePrintedContentsWhenAnEditLands4091(t *testing.T) {
	type state struct {
		body string
		rev  int
	}
	var mu sync.Mutex
	cur := state{"Old body.", 3}
	withBody := func(s state) string {
		n := strings.Replace(nodeGetJSON(testNodeURL), `"content":null`, `"content":"`+s.body+`"`, 1)
		if !strings.Contains(n, s.body) {
			t.Fatalf("the fixture does not carry its content marker: %s", n)
		}
		return liveAnswer4091(t, n, s.rev)
	}
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		mu.Lock()
		defer mu.Unlock()
		switch op {
		case "ResolveUrn":
			// the edit lands right after the resolve answers
			defer func() { cur = state{"New body.", 4} }()
			return `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
		case "GetNodeLive":
			return withBody(cur)
		}
		return ""
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "get", testNodeURN, "--json", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out)
	}
	var got struct {
		Content  string `json:"content"`
		Revision *int   `json:"revision"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.Revision == nil {
		t.Fatalf("no revision printed: %s", out)
	}
	paired := (got.Content == "Old body." && *got.Revision == 3) || (got.Content == "New body." && *got.Revision == 4)
	if !paired {
		t.Errorf("printed revision %d does not belong to the printed content %q", *got.Revision, got.Content)
	}
	if got.Content != "New body." {
		t.Errorf("the read began after the edit, so it must print the new body, got %q", got.Content)
	}
}

// The stamps ride the content request and describe the printed revision, with
// no probe of their own.
func TestNodeGetLiveStampsComeFromTheContentRequest4091(t *testing.T) {
	stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
	stubs["GetNodeLive"] = liveAnswer4091(t, nodeGetJSON(testNodeURL), 7)
	gql, _ := captureGraphQL(t, stubs)
	proxied, rec := recordRequests4091(t, gql.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "get", testNodeURN, "--json", "--server", proxied})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out)
	}
	var d stampsJSON
	if err := json.Unmarshal([]byte(out.String()), &d); err != nil {
		t.Fatal(err)
	}
	if d.Revision == nil || *d.Revision != 7 || d.Authorship == nil || d.Authorship.Kind != "TASK" ||
		d.ContentValidation == nil || d.ContentValidation.State != "PASS" || d.ContentValidation.LatestReport == nil || d.ContentValidation.LatestReport.NodeRevision != 7 {
		t.Errorf("the stamps must be those of the printed revision: %s", out)
	}
	for _, op := range rec.list() {
		if strings.HasPrefix(op, "NodeLiveRevisions") {
			t.Errorf("a stamp probe was sent: %v", rec.list())
		}
	}
}

// --json is the text bound plus ONE: the edge-set marker, read before the content.
func TestNodeGetJSONRequestBoundIsTheTextBoundPlusOne4091(t *testing.T) {
	stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
	stubs["GetNodeLive"] = liveAnswer4091(t, nodeGetJSON(testNodeURL), 12)
	stubs["NodeEdgeSetSeqs"] = `{"data":{"nodeBatch":{"truncated":false,"omitted":[],"unavailable":[],"nodes":[{"id":"n1","edgeSetSeq":5}]}}}`
	gql, _ := captureGraphQL(t, stubs)
	proxied, rec := recordRequests4091(t, gql.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "get", testNodeURN, "--json", "--server", proxied})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out)
	}
	ops := rec.list()
	if len(ops) > nodeGetTextBound4091+1 {
		t.Errorf("--json sent %d requests, bound %d: %v", len(ops), nodeGetTextBound4091+1, ops)
	}
	seq, live := -1, -1
	for i, op := range ops {
		switch op {
		case "NodeEdgeSetSeqs":
			seq = i
		case "GetNodeLive":
			live = i
		}
	}
	if seq < 0 || live < 0 || seq > live {
		t.Errorf("the edge-set marker must be read once, before the content: %v", ops)
	}
}

// A server that predates the live fields refuses the whole document by name:
// the read falls back to the bracketed read (and --raw too), and prints the
// revision the bracket paired.
func TestNodeGetFallsBackOnAServerWithoutTheLiveFields4091(t *testing.T) {
	for _, raw := range []bool{false, true} {
		stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
		if raw {
			stubs["GetNodeRaw"] = nodeGetJSON(testNodeURL)
		}
		stubs["NodeLiveRevisions"] = liveRevisions(map[string]int{"n1": 9})
		stubs["NodeLiveRevisionsContentChecked"] = `{"errors":[{"message":"Cannot query field \"authorCheck\" on type \"NodeContentValidationReport\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
		args := []string{testNodeURN, "--json"}
		if raw {
			args = append(args, "--raw")
		}
		out, _, err := runNodeGet(t, stubs, args...)
		if err != nil {
			t.Fatalf("raw=%v: %v", raw, err)
		}
		if !strings.Contains(out, `"revision": 9`) {
			t.Errorf("raw=%v: the bracketed fallback must print its paired revision:\n%s", raw, out)
		}
	}
}

// The raw (stored-body) form reads the same way: revision and stamps in the
// content request, the stored body printed.
func TestNodeGetRawLiveReadCarriesTheRevision4091(t *testing.T) {
	stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
	stubs["GetNodeLiveRaw"] = liveAnswer4091(t, nodeGetJSON(testNodeURL), 21)
	out, _, err := runNodeGet(t, stubs, testNodeURN, "--raw", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"revision": 21`) || !strings.Contains(out, `"rendered": false`) {
		t.Errorf("raw live read:\n%s", out)
	}
}

// Any other refusal is the command's error, not a quiet fall back.
func TestNodeGetLiveReadErrorIsNotSwallowed4091(t *testing.T) {
	stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
	stubs["GetNodeLive"] = `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL"}}]}`
	_, _, err := runNodeGet(t, stubs, testNodeURN)
	if err == nil {
		t.Fatal("a failed live read must fail the command")
	}
}

// A node with every field the read selects populated, and `<`, `>` and `&` in
// each raw-JSON field (data, properties, an edge's data): the conversion from
// the live type to the printed one must keep the server's bytes.
const richNode4091 = `{"data":{"node":{"id":"n1","urn":"hrn:node:acme.com:kb:findings:flaky","eventCodeUrn":null,
 "portalUrl":"https://us.amalit.ai/app/u/hrn:node:acme.com:kb:findings:flaky","memoryId":"mem1","memory":{"urn":"hrn:mem:acme.com:kb"},
 "loc":"findings:flaky","name":"flaky <&>","description":"A description.","abstract":"An abstract.","abstractOriginHash":"8eb3757c",
 "nodeType":"info","role":"finding","objectType":"thing","tags":["ci","a&b"],"content":"Body <b>&</b>.",
 "data":{"k":"<a&b>"},"properties":{"p":"x>y&z"},"seq":4,"isRunnable":true,
 "createdAt":"2026-08-24T00:00:00Z","updatedAt":"2026-08-25T00:00:00Z",
 "createdByUser":{"handle":"ada","urn":"hrn:user:acme.com:ada"},
 "createdByWorker":{"name":"Rook","urn":"hrn:worker:acme.com:eng:rook"},
 "updatedByWorker":{"name":"Iris","urn":"hrn:worker:acme.com:eng:iris"},
 "indexTruncated":{"omittedChunks":3},
 "outgoingEdges":[{"id":"e1","name":"see","loc":"see","isRunnable":false,"priority":2,"data":{"crossMemory":true,"note":"<&>"},"target":{"id":"n2","name":"other","loc":"other","memoryId":"mem2"}}],
 "incomingEdges":[{"id":"e2","name":"from","loc":"from","isRunnable":true,"priority":1,"data":null,"source":{"id":"n3","loc":"src","memoryId":"mem1"}}]}}}`

// The live and bracketed reads print the same thing for a FULLY populated node,
// text, --json and --raw alike, with HTML-sensitive characters in the raw JSON.
func TestNodeGetLiveAndBracketedAgreeOnAPopulatedNode4091(t *testing.T) {
	a, c, p := stampsFor4091(12)
	for _, raw := range []bool{false, true} {
		bracket := nodeGetStubs(richNode4091)
		bracket["GetNodeRaw"] = richNode4091
		bracket["NodeLiveRevisionsContentChecked"] = `{"data":{"nodeBatch":{"truncated":false,"omitted":[],"unavailable":[],"nodes":[{"id":"n1","revision":12,"authorship":` + a + `,"contentValidation":` + c + `,"approvalStatus":` + p + `}]}}}`
		live := nodeGetStubs(richNode4091)
		live["GetNodeLive"] = liveAnswer4091(t, richNode4091, 12)
		live["GetNodeLiveRaw"] = live["GetNodeLive"]
		for _, asJSON := range []bool{false, true} {
			args := []string{testNodeURN}
			if asJSON {
				args = append(args, "--json")
			}
			if raw {
				args = append(args, "--raw")
			}
			want, _, err := runNodeGet(t, bracket, args...)
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := runNodeGet(t, live, args...)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("raw=%v json=%v: the live read prints differently\n--- bracketed\n%s\n--- live\n%s", raw, asJSON, want, got)
			}
			for _, must := range []string{"Rook", "Iris", "ada"} {
				if !strings.Contains(got, must) {
					t.Errorf("raw=%v json=%v: %q is missing, so the fixture was not exercised:\n%s", raw, asJSON, must, got)
				}
			}
		}
	}
}

// With signing advertised the signature line is unchanged and the request
// count is the text bound plus the one signature read (the capability probe is
// a stub here, so it is not in the HTTP count; it is the fifth request in
// production).
func TestNodeGetLiveSignatureLineAndRequestCount4091(t *testing.T) {
	stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
	stubs["GetNodeLive"] = liveAnswer4091(t, nodeGetJSON(testNodeURL), 7)
	stubs["NodeSignatureStatus"] = signedStatusJSON
	gql, _ := captureGraphQL(t, stubs)
	proxied, rec := recordRequests4091(t, gql.URL)
	withSigningProbe(t, true, nil)
	out := nodeGetRun(t, proxied, false, testNodeURN)
	if !strings.Contains(out, "signature: SIGNED (2 signatures; 1 verified)") {
		t.Fatalf("the signature line is missing:\n%s", out)
	}
	ops := rec.list()
	seen := map[string]int{}
	for _, op := range ops {
		seen[op]++
		if seen[op] > 1 {
			t.Errorf("%s sent twice: %v", op, ops)
		}
	}
	if len(ops) > nodeGetTextBound4091+1 {
		t.Errorf("a signing server's read sent %d requests, bound %d: %v", len(ops), nodeGetTextBound4091+1, ops)
	}
}

// A refusal of any ONE of the live fields sends the read back to the bracket;
// a node the live read cannot find is the same not-found as the bracketed read.
func TestNodeGetFallsBackOnEachRefusedLiveField4091(t *testing.T) {
	for _, field := range []string{"revision", "authorship", "contentValidation", "approvalStatus", "authorCheck"} {
		stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
		stubs["GetNodeLive"] = `{"errors":[{"message":"Cannot query field \"` + field + `\" on type \"Node\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
		stubs["NodeLiveRevisions"] = liveRevisions(map[string]int{"n1": 9})
		stubs["NodeLiveRevisionsContentChecked"] = stubs["NodeLiveRevisions"]
		out, _, err := runNodeGet(t, stubs, testNodeURN, "--json")
		if err != nil {
			t.Fatalf("%s: %v", field, err)
		}
		if !strings.Contains(out, `"revision": 9`) {
			t.Errorf("%s refused: the bracketed fallback must print its revision:\n%s", field, out)
		}
	}
}

func TestNodeGetLiveReadOfAMissingNodeIsNotFound4091(t *testing.T) {
	stubs := nodeGetStubs(nodeGetJSON(testNodeURL))
	stubs["GetNodeLive"] = `{"data":{"node":null}}`
	_, _, err := runNodeGet(t, stubs, testNodeURN)
	if err == nil || !strings.Contains(err.Error(), "node not found, or not readable by you") {
		t.Fatalf("a missing node must be the same not-found as the bracketed read: %v", err)
	}
	if got := exitCodeFor(err); got != exitcode.NotFound {
		t.Errorf("exit code = %d, want %d", got, exitcode.NotFound)
	}
}
