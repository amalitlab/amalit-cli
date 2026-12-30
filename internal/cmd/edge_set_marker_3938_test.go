package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// ---- the edge-set marker (hadron-cli#3938, hadron-server#6049) ----
//
// edge rm runs on removeEdge; edge create|update --json carry
// Edge.sourceEdgeSetSeq; node get --json carries Node.edgeSetSeq. Each older-
// server fallback is the field-specific validation refusal alone, never a
// probe before the call and never a second write after any other answer.

// opServer answers each operation from answers (a func so a test can count) and
// records every operation name in order.
type opServer struct {
	mu  sync.Mutex
	ops []string
	url string
}

func (s *opServer) count(op string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, o := range s.ops {
		if o == op {
			n++
		}
	}
	return n
}

func newOpServer(t *testing.T, answer func(op string) (status int, body string)) *opServer {
	t.Helper()
	s := &opServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/capabilities" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var body struct {
			OperationName string          `json:"operationName"`
			Variables     json.RawMessage `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.ops = append(s.ops, body.OperationName)
		s.mu.Unlock()
		status, resp := answer(body.OperationName)
		if status == 0 && body.OperationName == "PageFieldsProbe" {
			if d, ok := unstubbedDefault(body.OperationName); ok {
				status, resp = 200, d
			}
		}
		if status == 0 && body.OperationName == "NodeEdgesLegacy" { // cli#4633: the edges ride the node stub
			if d, ok := legacyNodeEdgesFromStubs(func(op string) string { _, b := answer(op); return b }, body.Variables); ok {
				status, resp = 200, d
			}
		}
		if status == 0 {
			t.Errorf("unexpected operation %q", body.OperationName)
			status, resp = 200, `{"errors":[{"message":"unexpected operation"}]}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func skewJSON(field, typ string) string {
	return `{"errors":[{"message":"Cannot query field \"` + field + `\" on type \"` + typ + `\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
}

const edgeMarkerJSON = `{"id":"e1","name":"routes-to","loc":"a:routes-to:b","isRunnable":false,"priority":0,"data":null,"SEQ"
	"source":{"id":"n1","loc":"a"},"target":{"id":"n2","loc":"b"}}`

func edgeWithSeq(seq string) string {
	if seq == "" {
		return strings.Replace(edgeMarkerJSON, `"SEQ"`, "", 1)
	}
	return strings.Replace(edgeMarkerJSON, `"SEQ"`, `"sourceEdgeSetSeq":`+seq+`,`, 1)
}

func runCmd(t *testing.T, srvURL string, args ...string) (map[string]json.RawMessage, string, error) {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", srvURL))
	err := root.Execute()
	var dto map[string]json.RawMessage
	_ = json.Unmarshal([]byte(out.String()), &dto)
	return dto, out.String(), err
}

func TestEdgeRmUsesRemoveEdgeAndPrintsMarker3938(t *testing.T) {
	for _, tc := range []struct{ name, answer, want string }{
		{"a marker", `7`, `7`},
		{"zero prints as 0", `0`, `0`},
		{"null stays null", `null`, `null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newOpServer(t, func(op string) (int, string) {
				if op == "RemoveEdge" {
					return 200, `{"data":{"removeEdge":{"deleted":true,"sourceEdgeSetSeq":` + tc.answer + `}}}`
				}
				return 0, ""
			})
			dto, raw, err := runCmd(t, s.url, "edge", "rm", "e1", "--yes", "--json")
			if err != nil {
				t.Fatalf("edge rm: %v", err)
			}
			got, present := dto["sourceEdgeSetSeq"]
			if !present || string(got) != tc.want {
				t.Fatalf("sourceEdgeSetSeq must be %s (key always present), got %q in %s", tc.want, got, raw)
			}
			if string(dto["edge"]) != `"e1"` || string(dto["status"]) != `"deleted"` {
				t.Errorf("edge/status keys changed: %s", raw)
			}
			if s.count("DeleteEdge") != 0 {
				t.Errorf("deleteEdge must not run when removeEdge answered")
			}
		})
	}
}

func TestEdgeRmHumanOutputUnchanged3938(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		if op == "RemoveEdge" {
			return 200, `{"data":{"removeEdge":{"deleted":true,"sourceEdgeSetSeq":7}}}`
		}
		return 0, ""
	})
	_, raw, err := runCmd(t, s.url, "edge", "rm", "e1", "--yes")
	if err != nil || raw != "✓ Deleted edge e1\n" {
		t.Fatalf("human output must stay %q, got %q (%v)", "✓ Deleted edge e1\n", raw, err)
	}
}

func TestEdgeRmFallsBackToDeleteEdgeOnlyOnTheRemoveEdgeSkew3938(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		switch op {
		case "RemoveEdge":
			return 200, skewJSON("removeEdge", "Mutation")
		case "DeleteEdge":
			return 200, `{"data":{"deleteEdge":true}}`
		}
		return 0, ""
	})
	dto, raw, err := runCmd(t, s.url, "edge", "rm", "e1", "--yes", "--json")
	if err != nil {
		t.Fatalf("edge rm against a server without removeEdge: %v", err)
	}
	if got, present := dto["sourceEdgeSetSeq"]; !present || string(got) != "null" {
		t.Errorf("the fallback carries sourceEdgeSetSeq null, got %q in %s", got, raw)
	}
	if s.count("RemoveEdge") != 1 || s.count("DeleteEdge") != 1 {
		t.Errorf("one removeEdge then one deleteEdge, got %v", s.ops)
	}
}

// The binding points: every answer but the field-specific refusal is the
// error it is. A write is never re-sent after it.
func TestEdgeRmNeverRetriesOnAnyOtherAnswer3938(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   int
	}{
		{"a coded refusal", 200, `{"errors":[{"message":"no write access","extensions":{"code":"FORBIDDEN"}}]}`, exitcode.Forbidden},
		{"not found", 200, `{"errors":[{"message":"edge not found","extensions":{"code":"NOT_FOUND"}}]}`, exitcode.NotFound},
		{"an internal error", 200, `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`, exitcode.Error},
		{"another validation failure (IsSchemaSkew would retry this)", 200, skewJSON("somethingElse", "Mutation"), -1},
		{"the refusal naming the field but with a path", 200, `{"errors":[{"message":"Cannot query field \"removeEdge\" on type \"Mutation\".","path":["removeEdge"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, -1},
		{"a validation envelope in a 502 (the write may have committed)", 502, skewJSON("removeEdge", "Mutation"), -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newOpServer(t, func(op string) (int, string) {
				switch op {
				case "RemoveEdge":
					return tc.status, tc.body
				case "DeleteEdge":
					return 200, `{"data":{"deleteEdge":true}}`
				}
				return 0, ""
			})
			dto, raw, err := runCmd(t, s.url, "edge", "rm", "e1", "--yes", "--json")
			if err == nil {
				t.Fatalf("must fail, printed %s", raw)
			}
			if tc.want >= 0 && exitCodeFor(err) != tc.want {
				t.Errorf("exit %d, want %d (%v)", exitCodeFor(err), tc.want, err)
			}
			if s.count("DeleteEdge") != 0 {
				t.Fatalf("deleteEdge must never run after this answer, ops %v", s.ops)
			}
			if _, present := dto["sourceEdgeSetSeq"]; present || dto["status"] != nil {
				t.Errorf("no marker or status on a refusal: %s", raw)
			}
		})
	}
}

func TestEdgeCreateAndUpdatePrintTheMarker3938(t *testing.T) {
	for _, tc := range []struct{ name, seq, want string }{
		{"a marker", `12`, `12`},
		{"zero prints as 0", `0`, `0`},
		{"null stays null", `null`, `null`},
	} {
		for _, cmdName := range []string{"create", "update"} {
			t.Run(cmdName+"/"+tc.name, func(t *testing.T) {
				s := newOpServer(t, func(op string) (int, string) {
					switch op {
					case "ResolveUrn":
						return 200, `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
					case "CreateEdgeMarked":
						return 200, `{"data":{"createEdge":` + edgeWithSeq(tc.seq) + `}}`
					case "UpdateEdgeMarked":
						return 200, `{"data":{"updateEdge":` + edgeWithSeq(tc.seq) + `}}`
					}
					return 0, ""
				})
				args := []string{"edge", "create", "--from", "a.com::m::x", "--to", "a.com::m::y", "--name", "routes-to", "--json"}
				if cmdName == "update" {
					args = []string{"edge", "update", "e1", "--name", "routes-to", "--json"}
				}
				dto, raw, err := runCmd(t, s.url, args...)
				if err != nil {
					t.Fatalf("edge %s: %v", cmdName, err)
				}
				if got, present := dto["sourceEdgeSetSeq"]; !present || string(got) != tc.want {
					t.Fatalf("sourceEdgeSetSeq must be %s, got %q in %s", tc.want, got, raw)
				}
			})
		}
	}
}

func TestEdgeCreateAndUpdateFallBackToThePlainOperationOnlyOnTheMarkerSkew3938(t *testing.T) {
	for _, cmdName := range []string{"create", "update"} {
		marked, plain, field := "CreateEdgeMarked", "CreateEdge", "createEdge"
		args := []string{"edge", "create", "--from", "a.com::m::x", "--to", "a.com::m::y", "--name", "routes-to", "--json"}
		if cmdName == "update" {
			marked, plain, field = "UpdateEdgeMarked", "UpdateEdge", "updateEdge"
			args = []string{"edge", "update", "e1", "--name", "routes-to", "--json"}
		}
		t.Run(cmdName+"/skew", func(t *testing.T) {
			s := newOpServer(t, func(op string) (int, string) {
				switch op {
				case "ResolveUrn":
					return 200, `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
				case marked:
					return 200, skewJSON("sourceEdgeSetSeq", "Edge")
				case plain:
					return 200, `{"data":{"` + field + `":` + edgeWithSeq("") + `}}`
				}
				return 0, ""
			})
			dto, raw, err := runCmd(t, s.url, args...)
			if err != nil {
				t.Fatalf("edge %s against a server without the marker: %v", cmdName, err)
			}
			if got, present := dto["sourceEdgeSetSeq"]; !present || string(got) != "null" {
				t.Errorf("fallback must carry sourceEdgeSetSeq null, got %q in %s", got, raw)
			}
			if string(dto["id"]) != `"e1"` || s.count(plain) != 1 {
				t.Errorf("the edge must still be saved once through %s: %s %v", plain, raw, s.ops)
			}
		})
		for _, other := range []struct{ name, body string }{
			{"a refusal", `{"errors":[{"message":"no write access","extensions":{"code":"FORBIDDEN"}}]}`},
			{"another validation failure", skewJSON("somethingElse", "Edge")},
			{"an internal error after the write may have run", `{"errors":[{"message":"boom","path":["` + field + `"],"extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`},
		} {
			t.Run(cmdName+"/"+other.name+" is never re-sent", func(t *testing.T) {
				s := newOpServer(t, func(op string) (int, string) {
					switch op {
					case "ResolveUrn":
						return 200, `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
					case marked:
						return 200, other.body
					case plain:
						return 200, `{"data":{"` + field + `":` + edgeWithSeq("") + `}}`
					}
					return 0, ""
				})
				if _, raw, err := runCmd(t, s.url, args...); err == nil {
					t.Fatalf("must fail, printed %s", raw)
				}
				if s.count(plain) != 0 {
					t.Fatalf("%s must not run after this answer, ops %v", plain, s.ops)
				}
			})
		}
	}
}

// 5b: the callers that do not print the marker never select it, so a server
// that lacks the field cannot break them.
func TestEdgeCallersThatDoNotPrintTheMarkerNeverSelectIt3938(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		switch op {
		case "ResolveUrn":
			return 200, resolveSpecJSON
		case "GetNode":
			return 200, linkSpecDetail
		case "CreateEdge":
			return 200, linkEdgeResp
		case "CreateEdgeMarked", "UpdateEdgeMarked", "NodeEdgeSetSeqs":
			return 200, skewJSON("sourceEdgeSetSeq", "Edge")
		}
		return 0, ""
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"spec", "link", "cor:dmo:020:04", "cor:dmo:060:02", "-m", specMem, "--json", "--server", s.url})
	if err := root.Execute(); err != nil {
		t.Fatalf("spec link against a server without the marker: %v", err)
	}
	if s.count("CreateEdge") != 1 || s.count("CreateEdgeMarked") != 0 {
		t.Errorf("spec link must use the plain createEdge only, ops %v", s.ops)
	}
}

func nodeGetServer(t *testing.T, seqAnswer func() (int, string)) *opServer {
	return newOpServer(t, func(op string) (int, string) {
		switch op {
		case "ResolveUrn":
			return 200, `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
		case "GetNode":
			return 200, `{"data":{"node":` + nodeDetailJSON + `}}`
		case "NodeEdgeSetSeqs":
			return seqAnswer()
		}
		d, ok := unstubbedDefault(op)
		if ok {
			return 200, d
		}
		return 0, ""
	})
}

func TestNodeGetJSONCarriesEdgeSetSeq3938(t *testing.T) {
	for _, tc := range []struct{ name, seq, want string }{
		{"a marker", `42`, `42`},
		{"zero prints as 0", `0`, `0`},
		{"null stays null", `null`, `null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := nodeGetServer(t, func() (int, string) {
				return 200, `{"data":{"nodeBatch":{"truncated":false,"omitted":[],"nodes":[{"id":"n1","edgeSetSeq":` + tc.seq + `}]}}}`
			})
			dto, raw, err := runCmd(t, s.url, "node", "get", "hrn:node:acme.com:kb:findings:flaky-ci", "--json")
			if err != nil {
				t.Fatalf("node get: %v", err)
			}
			if got, present := dto["edgeSetSeq"]; !present || string(got) != tc.want {
				t.Fatalf("edgeSetSeq must be %s, got %q in %s", tc.want, got, raw)
			}
			// Marker first, edges second: a marker read after the edge list could
			// run ahead of it and vouch for a save the list lacks.
			iSeq, iNode := -1, -1
			for i, o := range s.ops {
				if o == "NodeEdgeSetSeqs" && iSeq < 0 {
					iSeq = i
				}
				if o == "GetNode" && iNode < 0 {
					iNode = i
				}
			}
			if iSeq < 0 || iNode < 0 || iSeq > iNode {
				t.Errorf("the marker must be read before the content, ops %v", s.ops)
			}
		})
	}
}

func TestNodeGetEdgeSetSeqOlderServerAndOtherErrors3938(t *testing.T) {
	t.Run("a server without the field reads null", func(t *testing.T) {
		s := nodeGetServer(t, func() (int, string) { return 200, skewJSON("edgeSetSeq", "Node") })
		dto, raw, err := runCmd(t, s.url, "node", "get", "hrn:node:acme.com:kb:findings:flaky-ci", "--json")
		if err != nil {
			t.Fatalf("node get against an older server: %v", err)
		}
		if got, present := dto["edgeSetSeq"]; !present || string(got) != "null" {
			t.Errorf("want edgeSetSeq null, got %q in %s", got, raw)
		}
	})
	t.Run("any other failure is loud, never read as no marker", func(t *testing.T) {
		s := nodeGetServer(t, func() (int, string) {
			return 200, `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`
		})
		if _, raw, err := runCmd(t, s.url, "node", "get", "hrn:node:acme.com:kb:findings:flaky-ci", "--json"); err == nil {
			t.Fatalf("must fail, printed %s", raw)
		}
	})
	t.Run("another validation failure is loud too", func(t *testing.T) {
		s := nodeGetServer(t, func() (int, string) { return 200, skewJSON("somethingElse", "Node") })
		if _, raw, err := runCmd(t, s.url, "node", "get", "hrn:node:acme.com:kb:findings:flaky-ci", "--json"); err == nil {
			t.Fatalf("must fail, printed %s", raw)
		}
	})
}

func TestNodeGetHumanOutputCarriesNoEdgeSetSeq3938(t *testing.T) {
	s := nodeGetServer(t, func() (int, string) {
		return 200, `{"data":{"nodeBatch":{"truncated":false,"omitted":[],"nodes":[{"id":"n1","edgeSetSeq":5}]}}}`
	})
	_, raw, err := runCmd(t, s.url, "node", "get", "hrn:node:acme.com:kb:findings:flaky-ci")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "edgeSetSeq") || s.count("NodeEdgeSetSeqs") != 0 {
		t.Errorf("human node get must not read or print the marker (ops %v):\n%s", s.ops, raw)
	}
}

func TestNodeGetBatchAndPrefixJSONCarryEdgeSetSeq3938(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		switch op {
		case "NodeEdgeSetSeqs":
			return 200, `{"data":{"nodeBatch":{"truncated":false,"omitted":[],"nodes":[{"id":"n1","edgeSetSeq":3},{"id":"n2","edgeSetSeq":null}]}}}`
		case "NodeBatch":
			return 200, nodeBatchResult([]string{batchNodeJSON("n1", "findings:a"), batchNodeJSON("n2", "findings:b")}, "")
		}
		d, ok := unstubbedDefault(op)
		if ok {
			return 200, d
		}
		return 0, ""
	})
	dto, raw, err := runCmd(t, s.url, "node", "get", "--prefix", "findings:", "-m", "acme.com::kb", "--json")
	if err != nil {
		t.Fatalf("node get --prefix: %v", err)
	}
	var nodes []map[string]json.RawMessage
	_ = json.Unmarshal(dto["nodes"], &nodes)
	if len(nodes) != 2 || string(nodes[0]["edgeSetSeq"]) != "3" || string(nodes[1]["edgeSetSeq"]) != "null" {
		t.Errorf("each node carries its own marker (3, null), got %s", raw)
	}
}

// A byte-capped marker answer is followed through its omitted refs, as the
// revision probe does: a node the first answer left out is not a node without a
// marker (blind F4).
func TestNodeGetBatchFollowsATruncatedMarkerRead3938(t *testing.T) {
	var mu sync.Mutex
	asked := [][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string `json:"operationName"`
			Variables     struct {
				Refs []string `json:"refs"`
			} `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		switch body.OperationName {
		case "NodeEdgeSetSeqs":
			mu.Lock()
			asked = append(asked, body.Variables.Refs)
			mu.Unlock()
			if len(body.Variables.Refs) == 2 {
				_, _ = w.Write([]byte(`{"data":{"nodeBatch":{"truncated":true,"omitted":["n2"],"nodes":[{"id":"n1","edgeSetSeq":3}]}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"nodeBatch":{"truncated":false,"omitted":[],"nodes":[{"id":"n2","edgeSetSeq":9}]}}}`))
		case "NodeBatch":
			_, _ = w.Write([]byte(nodeBatchResult([]string{batchNodeJSON("n1", "findings:a"), batchNodeJSON("n2", "findings:b")}, "")))
		default:
			if d, ok := unstubbedDefault(body.OperationName); ok {
				_, _ = w.Write([]byte(d))
				return
			}
			t.Errorf("unexpected operation %q", body.OperationName)
		}
	}))
	t.Cleanup(srv.Close)
	dto, raw, err := runCmd(t, srv.URL, "node", "get", "hrn:node:acme.com:kb:findings:a", "hrn:node:acme.com:kb:findings:b", "--json")
	if err != nil {
		t.Fatalf("node get: %v", err)
	}
	var nodes []map[string]json.RawMessage
	_ = json.Unmarshal(dto["nodes"], &nodes)
	if len(nodes) != 2 || string(nodes[0]["edgeSetSeq"]) != "3" || string(nodes[1]["edgeSetSeq"]) != "9" {
		t.Errorf("the omitted node's marker must be read on the continuation (3, 9), got %s", raw)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 2 || len(asked[1]) != 1 || asked[1][0] != "n2" {
		t.Errorf("the continuation must ask only for the omitted ref, got %v", asked)
	}
}

// A removeEdge answer with no payload is an error, never a panic and never a
// second delete through deleteEdge (blind F1; the generated field is a pointer).
func TestEdgeRmNilPayloadIsAnErrorAndNeverFallsBack3938(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		switch op {
		case "RemoveEdge":
			return 200, `{"data":{"removeEdge":null}}`
		case "DeleteEdge":
			return 200, `{"data":{"deleteEdge":true}}`
		}
		return 0, ""
	})
	_, raw, err := runCmd(t, s.url, "edge", "rm", "e1", "--yes", "--json")
	if err == nil {
		t.Fatalf("must fail, printed %s", raw)
	}
	if s.count("RemoveEdge") != 1 || s.count("DeleteEdge") != 0 {
		t.Fatalf("one removeEdge and no deleteEdge, got %v", s.ops)
	}
}
