package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// ---- Edge.type: show it and set it (hadron-cli#3919, hadron-server#6773, cor:dmo:060:03) ----
//
// A type is sent only when the user typed one: an unset flag is omitted from the
// request (never null), so an old script that passes only --name works against a
// server that predates the field.

func edgeAnswer3919(typ string) string {
	t := ""
	if typ != "" {
		t = `"type":"` + typ + `",`
	}
	return `{"id":"e1","name":"routes-to","loc":"a:routes-to:b","isRunnable":false,"priority":0,"data":null,"sourceEdgeSetSeq":3,` + t +
		`"source":{"id":"n1","loc":"a"},"target":{"id":"n2","loc":"b"}}`
}

func createArgs3919(extra ...string) []string {
	return append([]string{"edge", "create", "--from", "hrn:node:acme.com:kb:a", "--to", "hrn:node:acme.com:kb:b", "--name", "routes-to", "--json"}, extra...)
}

func resolveBoth3919() map[string]string {
	return map[string]string{"ResolveUrn": resolveNodeJSON}
}

func TestEdgeCreateWithoutTypeOmitsItAndShowsTheServersType3919(t *testing.T) {
	responses := resolveBoth3919()
	responses["CreateEdgeMarked"] = `{"data":{"createEdge":` + edgeAnswer3919("relation") + `}}`
	captured, out, err := run1341(t, responses, createArgs3919()...)
	if err != nil {
		t.Fatalf("edge create: %v\n%s", err, out)
	}
	if _, sent := captured["CreateEdgeTyped"]; sent {
		t.Fatal("no --type: the typed operation must not be sent")
	}
	v := vars1341(t, captured, "CreateEdgeMarked")
	for k := range v {
		if strings.Contains(strings.ToLower(k), "type") {
			t.Errorf("an unset --type must be omitted from the request, got variable %q = %v", k, v[k])
		}
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil || dto["type"] != "relation" {
		t.Errorf("--json must show the server's type (relation): %v %s", err, out)
	}
}

func TestEdgeCreateWithTypeSendsItAndShowsIt3919(t *testing.T) {
	responses := resolveBoth3919()
	responses["CreateEdgeTyped"] = `{"data":{"createEdge":` + edgeAnswer3919("depends-on") + `}}`
	captured, out, err := run1341(t, responses, createArgs3919("--type", "depends-on")...)
	if err != nil {
		t.Fatalf("edge create --type: %v\n%s", err, out)
	}
	if v := vars1341(t, captured, "CreateEdgeTyped"); v["edgeType"] != "depends-on" {
		t.Errorf("the type must reach the request as typed: %v", v)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil || dto["type"] != "depends-on" {
		t.Errorf("--json type = %v (%v)", dto["type"], err)
	}
}

// A value is passed through as typed: no client-side cut at 64 characters (the
// server owns the cap, hadron-server#6933) and `next` is an ordinary value here.
func TestEdgeCreateTypePassesThroughUncut3919(t *testing.T) {
	long := strings.Repeat("x", 80)
	for _, typ := range []string{long, "next", "Has Spaces"} {
		responses := resolveBoth3919()
		responses["CreateEdgeTyped"] = `{"data":{"createEdge":` + edgeAnswer3919("relation") + `}}`
		captured, out, err := run1341(t, responses, createArgs3919("--type", typ)...)
		if err != nil {
			t.Fatalf("--type %q: %v\n%s", typ, err, out)
		}
		if got := vars1341(t, captured, "CreateEdgeTyped")["edgeType"]; got != typ {
			t.Errorf("edgeType = %q, want %q uncut", got, typ)
		}
	}
}

func TestEdgeTypeEmptyIsRefusedBeforeAnythingIsSent3919(t *testing.T) {
	for _, args := range [][]string{createArgs3919("--type", ""), createArgs3919("--type", "  "), {"edge", "update", "e1", "--type", ""}} {
		captured, _, err := run1341(t, resolveBoth3919(), args...)
		if exitCodeFor(err) != exitcode.Usage {
			t.Errorf("%v: want exit 2, got %v", args, err)
		}
		if len(captured) != 0 {
			t.Errorf("%v: nothing may be sent, sent %d operations", args, len(captured))
		}
	}
}

func TestEdgeUpdateTypeAloneIsAnUpdateAndOmitsItWhenUnset3919(t *testing.T) {
	responses := map[string]string{"UpdateEdgeTyped": `{"data":{"updateEdge":` + edgeAnswer3919("depends-on") + `}}`}
	captured, out, err := run1341(t, responses, "edge", "update", "e1", "--type", "depends-on", "--json")
	if err != nil {
		t.Fatalf("edge update --type: %v\n%s", err, out)
	}
	v := vars1341(t, captured, "UpdateEdgeTyped")
	if v["edgeType"] != "depends-on" || v["edgeRef"] != nil {
		t.Errorf("vars = %v", v)
	}
	for _, k := range []string{"name", "loc", "description", "isRunnable", "priority", "condition", "data"} {
		if _, has := v[k]; has {
			t.Errorf("--type alone must not send %s (omitted keeps the stored value): %v", k, v)
		}
	}

	// And an update that names no type leaves the stored one alone.
	responses = map[string]string{"UpdateEdgeMarked": `{"data":{"updateEdge":` + edgeAnswer3919("depends-on") + `}}`}
	captured, out, err = run1341(t, responses, "edge", "update", "e1", "--name", "renamed", "--json")
	if err != nil {
		t.Fatalf("edge update --name: %v\n%s", err, out)
	}
	for k := range vars1341(t, captured, "UpdateEdgeMarked") {
		if strings.Contains(strings.ToLower(k), "type") {
			t.Errorf("an unset --type must be omitted from the update, got %q", k)
		}
	}
}

// A server older than the field: an old script (no --type) keeps working, answered by
// the plain operation after one refusal that wrote nothing.
func TestEdgeCreateWithoutTypeWorksAgainstAServerWithoutTheField3919(t *testing.T) {
	plain := `{"id":"e1","name":"routes-to","loc":"a:routes-to:b","isRunnable":false,"priority":0,"data":null,"source":{"id":"n1","loc":"a"},"target":{"id":"n2","loc":"b"}}`
	for name, refusal := range map[string]string{
		"type alone":       skewJSON("type", "Edge"),
		"type and marker":  `{"errors":[{"message":"Cannot query field \"sourceEdgeSetSeq\" on type \"Edge\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"type\" on type \"Edge\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"the marker alone": skewJSON("sourceEdgeSetSeq", "Edge"),
	} {
		t.Run(name, func(t *testing.T) {
			s := newOpServer(t, func(op string) (int, string) {
				switch op {
				case "ResolveUrn":
					return 200, resolveNodeJSON
				case "CreateEdgeMarked":
					return 200, refusal
				case "CreateEdge":
					return 200, `{"data":{"createEdge":` + plain + `}}`
				}
				return 0, ""
			})
			dto, raw, err := runCmd(t, s.url, createArgs3919()...)
			if err != nil {
				t.Fatalf("edge create on an older server: %v\n%s", err, raw)
			}
			if s.count("CreateEdge") != 1 || s.count("CreateEdgeTyped") != 0 {
				t.Errorf("want one plain create and no typed one, got %v", s.ops)
			}
			if got := string(dto["type"]); got != `""` {
				t.Errorf("a server that cannot say the type shows none, got %s", got)
			}
		})
	}
}

// --type against a server without the argument is refused, and the edge is not
// created without the type the user asked for (no fall back to the plain operation).
func TestEdgeCreateWithTypeAgainstAServerWithoutTheArgumentIsRefused3919(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		switch op {
		case "ResolveUrn":
			return 200, resolveNodeJSON
		case "CreateEdgeTyped":
			return 200, `{"errors":[{"message":"Unknown argument \"type\" on field \"Mutation.createEdge\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
		}
		return 0, ""
	})
	_, _, err := runCmd(t, s.url, createArgs3919("--type", "depends-on")...)
	if err == nil {
		t.Fatal("want the refusal")
	}
	if s.count("CreateEdge") != 0 || s.count("CreateEdgeMarked") != 0 || s.count("CreateEdgeTyped") != 1 {
		t.Errorf("one typed attempt and no fallback write, got %v", s.ops)
	}
}

// ---- show ----

const edgeListNode3919 = `{"id":"n1","outgoingEdges":[{"id":"e1","name":"routes-to","loc":"a:routes-to:b","isRunnable":false,"priority":0,"type":"depends-on","createdAt":"2026-12-01T00:00:00Z","updatedAt":null,"createdByUser":null,"updatedByUser":null,"target":{"id":"n2","loc":"b"}}],"incomingEdges":[]}`

func TestEdgeListShowsTheType3919(t *testing.T) {
	responses := map[string]string{"ResolveUrn": resolveNodeJSON, "NodeEdgesAttributed": `{"data":{"node":` + edgeListNode3919 + `}}`}
	_, out, err := run1341(t, responses, "edge", "list", nodeURN, "--json")
	if err != nil {
		t.Fatalf("edge list --json: %v\n%s", err, out)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || rows[0]["type"] != "depends-on" {
		t.Errorf("--json rows must carry type: %v %s", err, out)
	}
	_, out, err = run1341(t, responses, "edge", "list", nodeURN)
	if err != nil || !strings.Contains(out, "TYPE") || !strings.Contains(out, "depends-on") {
		t.Errorf("the table must show the type: %v\n%s", err, out)
	}
}

const uniformEdge3919 = `{"id":"e1","urn":"hrn:edge:acme.com:kb:a:routes-to:b","loc":"a:routes-to:b","name":"routes-to","description":null,"isRunnable":false,"priority":0,"type":"depends-on","data":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":null,"createdByUser":null,"updatedByUser":null,"source":{"id":"n1","loc":"a"},"target":{"id":"n2","loc":"b"}}`

func TestEdgeGetAndUniformListShowTheType3919(t *testing.T) {
	responses := map[string]string{
		"GetEdge":   `{"data":{"edge":` + uniformEdge3919 + `}}`,
		"ListEdges": `{"data":{"edges":{"total":1,"items":[` + uniformEdge3919 + `]}}}`,
	}
	for _, args := range [][]string{{"edge", "get", "e1"}, {"edge", "list"}} {
		_, out, err := run1341(t, responses, args...)
		if err != nil || !strings.Contains(out, "depends-on") {
			t.Errorf("%v must show the type: %v\n%s", args, err, out)
		}
		_, out, err = run1341(t, responses, append(args, "--json")...)
		if err != nil || !strings.Contains(out, `"type": "depends-on"`) && !strings.Contains(out, `"type":"depends-on"`) {
			t.Errorf("%v --json must carry type: %v\n%s", args, err, out)
		}
	}
}

func TestNodeGetShowsEdgeTypes3919(t *testing.T) {
	detail := strings.Replace(nodeDetailJSON, `"outgoingEdges":[`, `"outgoingEdges":[{"id":"e9","name":"uses","loc":"x:uses:y","isRunnable":false,"priority":0,"type":"depends-on","data":null,"target":{"id":"n3","name":"Y","loc":"y","memoryId":"mem1"}},`, 1)
	if detail == nodeDetailJSON {
		t.Skip("fixture has no outgoingEdges list to extend")
	}
	responses := map[string]string{"ResolveUrn": resolveNodeJSON, "GetNode": `{"data":{"node":` + detail + `}}`}
	_, out, err := run1341(t, responses, "node", "get", nodeURN, "--json")
	if err != nil || !strings.Contains(out, `"type": "depends-on"`) && !strings.Contains(out, `"type":"depends-on"`) {
		t.Errorf("node get --json edges must carry type: %v\n%s", err, out)
	}
	_, out, err = run1341(t, responses, "node", "get", nodeURN)
	if err != nil || !strings.Contains(out, "[type: depends-on]") {
		t.Errorf("node get must note a non-default type: %v\n%s", err, out)
	}
}

// ---- the edge lists of the node writes ----

func TestNodeWriteEdgeTypeIsOmittedUnlessGiven3919(t *testing.T) {
	responses := map[string]string{
		"ResolveUrn": resolveNodeJSON,
		"GetNode":    `{"data":{"node":` + nodeDetailJSON + `}}`,
		"UpdateNode": `{"data":{"updateNode":` + authoredNode1341 + `}}`,
	}
	captured, out, err := run1341(t, responses, "node", "update", nodeURN, "--replace-edges",
		"--edge", `{"target":"start-here","name":"routes-to"}`,
		"--edge", `{"target":"other","name":"uses","type":"depends-on"}`,
		"--edge", "plain=third")
	if err != nil {
		t.Fatalf("node update: %v\n%s", err, out)
	}
	in, _ := vars1341(t, captured, "UpdateNode")["input"].(map[string]any)
	edges, _ := in["edges"].([]any)
	if len(edges) != 3 {
		t.Fatalf("input.edges = %v", in["edges"])
	}
	for i, wantType := range []any{nil, "depends-on", nil} {
		e, _ := edges[i].(map[string]any)
		got, has := e["type"]
		if wantType == nil && has {
			t.Errorf("edge %d: an unset type must be omitted, not null: %v", i, e)
		}
		if wantType != nil && got != wantType {
			t.Errorf("edge %d: type = %v, want %v", i, got, wantType)
		}
	}
}

func TestNodeEdgeFlagRefusesAnEmptyType3919(t *testing.T) {
	responses := map[string]string{"ResolveUrn": resolveNodeJSON, "GetNode": `{"data":{"node":` + nodeDetailJSON + `}}`}
	captured, _, err := run1341(t, responses, "node", "update", nodeURN, "--replace-edges", "--edge", `{"target":"x","type":""}`)
	refused1341(t, captured, err, "empty type", "UpdateNode")
}

// --replace-edges recreates each edge: the help says a type left out comes back as relation.
func TestReplaceEdgesHelpSaysTypeComesBackAsRelation3919(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "update", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	if !strings.Contains(text, "type, relation") || !strings.Contains(text, "whatever type it had before") {
		t.Errorf("node update --help must say an edge sent without a type comes back as relation")
	}
}

// Nothing routes on the type yet: no help may suggest --type next routes.
func TestTypeHelpDoesNotClaimRouting3919(t *testing.T) {
	for _, sub := range []string{"create", "update"} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"edge", sub, "--help"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(text, "--type") || !strings.Contains(text, "Nothing routes on the type yet") && !strings.Contains(text, "still goes by the edge NAME") {
			t.Errorf("edge %s --help must carry --type and say routing is by name:\n%s", sub, out.String())
		}
		if strings.Contains(text, "--type next routes") {
			t.Errorf("help must not say --type next routes")
		}
	}
}

// A file edge with a type is created with it (item 7: the frontmatter carries
// `type:`); one without goes through the plain operation, which names no type.
func TestNodeImportWithEdgesCarriesTheEdgeType3919(t *testing.T) {
	const existing = `{"data":{"node":{"id":"n1","memoryId":"mem1","loc":"findings:flaky-ci","name":"Flaky CI",
		"description":null,"abstract":null,"abstractOriginHash":null,"nodeType":"task","tags":[],
		"content":"x","data":null,"seq":null,"createdAt":"2026-06-11T00:00:00Z","updatedAt":"2026-06-11T00:00:00Z",
		"outgoingEdges":[],"incomingEdges":[]}}}`
	md := "---\nname: Flaky CI\nid: n1\nloc: findings:flaky-ci\nmemory: acme.com:kb\ntype: task\nnodes:\n" +
		"  - id: ne1\n    loc: start\n    rel: typed\n    type: depends-on\n" +
		"  - id: ne2\n    loc: other\n    rel: untyped\n---\n\nbody\n"
	gql, captured := captureGraphQL(t, map[string]string{
		"ResolveUrn":      `{"data":{"resolveUrn":{"id":"n2","kind":"node","memoryId":"mem1"}}}`,
		"UpdateNode":      `{"data":{"updateNode":` + nodeJSON + `}}`,
		"GetNode":         existing,
		"CreateEdgeTyped": `{"data":{"createEdge":` + edgeAnswer3919("depends-on") + `}}`,
		"CreateEdge":      `{"data":{"createEdge":` + edgeJSON + `}}`,
	})
	f, out := testFactory(t)
	file := filepath.Join(t.TempDir(), "flaky.md")
	if err := os.WriteFile(file, []byte(md), 0o600); err != nil {
		t.Fatal(err)
	}
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "import", file, "--with-edges", "--yes", "--json", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out.String())
	}
	var typed, plain map[string]any
	_ = json.Unmarshal(captured["CreateEdgeTyped"], &typed)
	_ = json.Unmarshal(captured["CreateEdge"], &plain)
	if typed["name"] != "typed" || typed["edgeType"] != "depends-on" {
		t.Errorf("the typed file edge must be created with its type: %v", typed)
	}
	if plain["name"] != "untyped" {
		t.Errorf("the untyped file edge goes through the plain create: %v", plain)
	}
	for k := range plain {
		if strings.Contains(strings.ToLower(k), "type") {
			t.Errorf("the plain create names no type, got %q", k)
		}
	}
}

// The update path has the same two rules as create (LOCAL F1 at 53ebf311): an old
// server's refusal of the selection falls back to the plain update, and a refused
// typed update sends nothing else.
func TestEdgeUpdateWithoutTypeWorksAgainstAServerWithoutTheField3919(t *testing.T) {
	plain := `{"id":"e1","name":"renamed","loc":"a:routes-to:b","isRunnable":false,"priority":0,"data":null,"source":{"id":"n1","loc":"a"},"target":{"id":"n2","loc":"b"}}`
	for name, refusal := range map[string]string{
		"type alone":       skewJSON("type", "Edge"),
		"type and marker":  `{"errors":[{"message":"Cannot query field \"sourceEdgeSetSeq\" on type \"Edge\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"type\" on type \"Edge\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"the marker alone": skewJSON("sourceEdgeSetSeq", "Edge"),
	} {
		t.Run(name, func(t *testing.T) {
			s := newOpServer(t, func(op string) (int, string) {
				switch op {
				case "UpdateEdgeMarked":
					return 200, refusal
				case "UpdateEdge":
					return 200, `{"data":{"updateEdge":` + plain + `}}`
				}
				return 0, ""
			})
			dto, raw, err := runCmd(t, s.url, "edge", "update", "e1", "--name", "renamed", "--json")
			if err != nil {
				t.Fatalf("edge update on an older server: %v\n%s", err, raw)
			}
			if s.count("UpdateEdge") != 1 || s.count("UpdateEdgeTyped") != 0 {
				t.Errorf("want one plain update and no typed one, got %v", s.ops)
			}
			if got := string(dto["type"]); got != `""` {
				t.Errorf("a server that cannot say the type shows none, got %s", got)
			}
		})
	}
}

func TestEdgeUpdateWithTypeAgainstAServerWithoutTheArgumentIsRefused3919(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		if op == "UpdateEdgeTyped" {
			return 200, `{"errors":[{"message":"Unknown argument \"type\" on field \"Mutation.updateEdge\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
		}
		return 0, ""
	})
	if _, _, err := runCmd(t, s.url, "edge", "update", "e1", "--type", "depends-on", "--name", "x"); err == nil {
		t.Fatal("want the refusal")
	}
	if s.count("UpdateEdge") != 0 || s.count("UpdateEdgeMarked") != 0 || s.count("UpdateEdgeTyped") != 1 {
		t.Errorf("one typed attempt and no fallback write, got %v", s.ops)
	}
}
