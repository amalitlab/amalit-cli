package cmd

// cli#4068: `hadron node update-batch` over updateNodes.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

const (
	ref4068a = "hrn:node:acme.com:kb:findings:a"
	ref4068b = "hrn:node:acme.com:kb:findings:b"
)

func results4068(dryRun bool, rows ...string) string {
	d := "false"
	if dryRun {
		d = "true"
	}
	return `{"data":{"updateNodes":{"dryRun":` + d + `,"results":[` + strings.Join(rows, ",") + `]}}}`
}

func row4068(ref, status, rest string) string {
	if rest == "" {
		rest = `"reason":null,"revision":null`
	}
	return `{"ref":"` + ref + `","status":"` + status + `",` + rest + `}`
}

// run4068 runs `node update-batch` against srv and returns stdout and the error.
func run4068(t *testing.T, url string, args ...string) (string, error) {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"node", "update-batch"}, args...), "--server", url))
	err := root.Execute()
	return out.String(), err
}

func input4068(t *testing.T, captured map[string]json.RawMessage) map[string]any {
	t.Helper()
	raw, ok := captured["UpdateNodes"]
	if !ok {
		t.Fatal("no UpdateNodes request was sent")
	}
	var vars struct {
		Input map[string]any `json:"input"`
	}
	if err := json.Unmarshal(raw, &vars); err != nil {
		t.Fatalf("variables %s: %v", raw, err)
	}
	return vars.Input
}

func TestNodeUpdateBatchSendsOnlyTheNamedFields4068(t *testing.T) {
	cases := []struct {
		name  string
		flags []string
		patch string
	}{
		{"type", []string{"--type", "info"}, `{"nodeType":"info"}`},
		{"tags replace", []string{"--tag", "x", "--tag", "y"}, `{"tags":["x","y"]}`},
		{"clear tags", []string{"--clear-tags"}, `{"tags":[]}`},
		{"object type", []string{"--object-type", "competitor"}, `{"objectType":"competitor"}`},
		{"object type blank, as node update spells it", []string{"--object-type", ""}, `{"objectType":""}`},
		{"clear object type", []string{"--clear-object-type"}, `{"objectType":null}`},
		{"seq zero", []string{"--seq", "0"}, `{"seq":0}`},
		{"clear seq", []string{"--clear-seq"}, `{"seq":null}`},
		{"all", []string{"--type", "info", "--clear-tags", "--clear-object-type", "--clear-seq"},
			`{"nodeType":"info","tags":[],"objectType":null,"seq":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gql, captured := captureGraphQL(t, map[string]string{
				"UpdateNodes": results4068(false, row4068(ref4068a, "UNCHANGED", "")),
			})
			args := append([]string{ref4068a, "--reason", "tidy"}, tc.flags...)
			if _, err := run4068(t, gql.URL, args...); err != nil {
				t.Fatal(err)
			}
			in := input4068(t, captured)
			var want map[string]any
			if err := json.Unmarshal([]byte(tc.patch), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(in["patch"], want) {
				t.Errorf("patch = %#v, want %#v", in["patch"], want)
			}
			if in["reason"] != "tidy" {
				t.Errorf("reason = %#v", in["reason"])
			}
			if _, sent := in["dryRun"]; sent {
				t.Errorf("dryRun sent without --dry-run: %#v", in["dryRun"])
			}
		})
	}
}

// Refs go out in order, canonicalized as `node get` does it, repeats kept.
func TestNodeUpdateBatchRefs4068(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	gql, captured := captureGraphQL(t, map[string]string{
		"UpdateNodes": results4068(true,
			row4068(ref4068b, "WOULD_UPDATE", ""), row4068(ref4068a, "UNCHANGED", ""),
			row4068(id, "UNCHANGED", ""), row4068(ref4068b, "UNCHANGED", "")),
	})
	if _, err := run4068(t, gql.URL, "findings:b", ref4068a, id, "findings:b",
		"-m", "hrn:mem:acme.com:kb", "--type", "info", "--reason", "r", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	in := input4068(t, captured)
	want := []any{ref4068b, ref4068a, id, ref4068b}
	if !reflect.DeepEqual(in["nodes"], want) {
		t.Errorf("nodes = %#v, want %#v", in["nodes"], want)
	}
	if in["dryRun"] != true {
		t.Errorf("dryRun = %#v, want true", in["dryRun"])
	}
}

// An event code is one of `node get`'s references: it is resolved to its node,
// and the row is reported under the code as typed.
func TestNodeUpdateBatchEventCodeRefs4068(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	const code = "hrn:eventcode:acme.com:team-agent:task.finish"
	gql, captured := captureGraphQL(t, map[string]string{
		"ResolveUrn":  `{"data":{"resolveUrn":{"id":"` + id + `","entityType":"node","urn":"` + ref4068b + `"}}}`,
		"UpdateNodes": results4068(false, row4068(ref4068a, "UNCHANGED", ""), row4068(id, "UNCHANGED", "")),
	})
	out, err := run4068(t, gql.URL, ref4068a, code, "--type", "info", "--reason", "r", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if got := input4068(t, captured)["nodes"]; !reflect.DeepEqual(got, []any{ref4068a, id}) {
		t.Errorf("nodes = %#v", got)
	}
	if !strings.Contains(out, `"ref": "`+code+`"`) {
		t.Errorf("the row is not under the event code as typed:\n%s", out)
	}
}

// An event code that resolves to nothing is UNAVAILABLE in its own place; with
// nothing left to send, no write request goes out.
func TestNodeUpdateBatchUnresolvedEventCode4068(t *testing.T) {
	const code = "hrn:eventcode:acme.com:team-agent:no.such"
	gql, captured := captureGraphQL(t, map[string]string{
		"ResolveUrn": `{"data":{"resolveUrn":null}}`,
	})
	out, err := run4068(t, gql.URL, code, "--type", "info", "--reason", "r")
	if got := exitCodeFor(err); got != exitcode.NotFound {
		t.Errorf("exit %d (%v), want %d", got, err, exitcode.NotFound)
	}
	if _, sent := captured["UpdateNodes"]; sent {
		t.Error("UpdateNodes was sent with no node to name")
	}
	if !strings.Contains(out, "UNAVAILABLE  "+code) {
		t.Errorf("output:\n%s", out)
	}
}

func TestNodeUpdateBatchUsageErrors4068(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no node", []string{"--type", "info", "--reason", "r"}, "at least one node"},
		{"no patch flag", []string{ref4068a, "--reason", "r"}, "nothing to change"},
		{"no reason", []string{ref4068a, "--type", "info"}, "--reason is required"},
		{"blank reason", []string{ref4068a, "--type", "info", "--reason", "  "}, "--reason is required"},
		{"tag and clear", []string{ref4068a, "--reason", "r", "--tag", "x", "--clear-tags"}, "--tag"},
		{"object type and clear", []string{ref4068a, "--reason", "r", "--object-type", "x", "--clear-object-type"}, "--object-type"},
		{"seq and clear", []string{ref4068a, "--reason", "r", "--seq", "1", "--clear-seq"}, "--seq"},
		{"only a false clear flag", []string{ref4068a, "--reason", "r", "--clear-seq=false"}, "nothing to change"},
		{"bare loc", []string{"findings:a", "--reason", "r", "--type", "info"}, "fully-qualified node URN"},
		{"blank type", []string{ref4068a, "--reason", "r", "--type", " "}, "--type must not be blank"},
		{"blank tag", []string{ref4068a, "--reason", "r", "--tag", "x", "--tag", ""}, "--clear-tags"},
		{"seq past int32", []string{ref4068a, "--reason", "r", "--seq", "2147483648"}, "--seq"},
		{"seq below int32", []string{ref4068a, "--reason", "r", "--seq", "-2147483649"}, "--seq"},
		{"wrong kind of URN", []string{"hrn:mem:acme.com:kb", "--reason", "r", "--type", "info"}, "node URN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gql, captured := captureGraphQL(t, map[string]string{})
			_, err := run4068(t, gql.URL, tc.args...)
			if got := exitCodeFor(err); got != exitcode.Usage {
				t.Fatalf("exit %d (%v), want %d", got, err, exitcode.Usage)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not name %q", err, tc.want)
			}
			if len(captured) != 0 {
				t.Errorf("a request was sent: %v", captured)
			}
		})
	}
}

func TestNodeUpdateBatchOutputAndExitStatus4068(t *testing.T) {
	updated := row4068(ref4068a, "UPDATED", `"reason":null,"revision":7`)
	skipped := row4068(ref4068b, "SKIPPED", `"reason":"PROTECTED_LOC","revision":null`)
	unavailable := row4068("hrn:node:acme.com:kb:gone", "UNAVAILABLE", "")
	cases := []struct {
		name string
		rows []string
		exit int
	}{
		{"updated", []string{updated}, exitcode.OK},
		{"would update and unchanged", []string{row4068(ref4068a, "WOULD_UPDATE", ""), row4068(ref4068b, "UNCHANGED", "")}, exitcode.OK},
		{"unavailable", []string{updated, unavailable}, exitcode.NotFound},
		{"skipped", []string{updated, skipped}, exitcode.Error},
		{"skipped wins over unavailable", []string{unavailable, skipped}, exitcode.Error},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gql := fakeGraphQL(t, map[string]string{"UpdateNodes": results4068(false, tc.rows...)})
			// One ref per row: the server answers each in turn.
			args := []string{"--type", "info", "--reason", "r"}
			for i := range tc.rows {
				args = append(args, []string{ref4068a, ref4068b}[i])
			}
			out, err := run4068(t, gql.URL, args...)
			if got := exitCodeFor(err); got != tc.exit {
				t.Errorf("exit %d (%v), want %d", got, err, tc.exit)
			}
			// Results are printed whatever the exit status.
			if n := strings.Count(out, "\n"); n != len(tc.rows) {
				t.Errorf("%d lines, want %d:\n%s", n, len(tc.rows), out)
			}
		})
	}

	gql := fakeGraphQL(t, map[string]string{"UpdateNodes": results4068(false, updated, skipped, unavailable)})
	three := []string{ref4068a, ref4068b, "hrn:node:acme.com:kb:gone", "--type", "info", "--reason", "r"}
	out, _ := run4068(t, gql.URL, three...)
	want := "UPDATED  " + ref4068a + "  revision 7\n" +
		"SKIPPED  " + ref4068b + "  PROTECTED_LOC\n" +
		"UNAVAILABLE  hrn:node:acme.com:kb:gone\n"
	if out != want {
		t.Errorf("text:\n%q\nwant:\n%q", out, want)
	}

	out, _ = run4068(t, gql.URL, append(three, "--json")...)
	var got, expected any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	_ = json.Unmarshal([]byte(`{"dryRun":false,"results":[`+updated+`,`+skipped+`,`+unavailable+`]}`), &expected)
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("--json:\n%s", out)
	}
}

func refusing4068(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The cap is the server's: the list is sent whole and its refusal shown.
func TestNodeUpdateBatchCapRefusal4068(t *testing.T) {
	const msg = "updateNodes: 51 nodes exceeds the 50-node cap. Split into smaller calls; the batch update does not silently truncate."
	srv := refusing4068(t, 200, `{"errors":[{"message":"`+msg+`","path":["updateNodes"],"extensions":{"code":"NODE_BATCH_TOO_LARGE","max":50,"count":51}}],"data":null}`)
	out, err := run4068(t, srv.URL, ref4068a, "--type", "info", "--reason", "r")
	if got := exitCodeFor(err); got != exitcode.Usage {
		t.Fatalf("exit %d (%v), want %d", got, err, exitcode.Usage)
	}
	if err.Error() != msg {
		t.Errorf("message %q", err)
	}
	if out != "" {
		t.Errorf("stdout %q", out)
	}
}

func TestNodeUpdateBatchOlderServer4068(t *testing.T) {
	srv := refusing4068(t, 400, `{"errors":[`+
		`{"message":"Unknown type \"UpdateNodesInput\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},`+
		`{"message":"Cannot query field \"updateNodes\" on type \"Mutation\". Did you mean \"updateNode\"?","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`)
	_, err := run4068(t, srv.URL, ref4068a, "--type", "info", "--reason", "r")
	if err == nil || !strings.Contains(err.Error(), "does not support batch updates yet") || !strings.Contains(err.Error(), "nothing was written") {
		t.Fatalf("error %v", err)
	}
	if got := exitCodeFor(err); got != exitcode.Usage {
		t.Errorf("exit %d, want %d", got, exitcode.Usage)
	}
}

// A fault can strike after some nodes were committed, so it says so. A coded
// refusal of the whole request wrote nothing and says no such thing.
func TestNodeUpdateBatchFailedCall4068(t *testing.T) {
	const note = "some nodes may already have been changed"
	fault := refusing4068(t, 200, `{"errors":[{"message":"Internal server error","path":["updateNodes"],"extensions":{"code":"INTERNAL_SERVER_ERROR"}}],"data":null}`)
	_, err := run4068(t, fault.URL, ref4068a, "--type", "info", "--reason", "r")
	if err == nil || !strings.Contains(err.Error(), note) {
		t.Errorf("fault: %v", err)
	}
	refusal := refusing4068(t, 200, `{"errors":[{"message":"a node is named twice","path":["updateNodes"],"extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`)
	_, err = run4068(t, refusal.URL, ref4068a, ref4068a, "--type", "info", "--reason", "r")
	if got := exitCodeFor(err); got != exitcode.Usage || strings.Contains(err.Error(), note) {
		t.Errorf("refusal: exit %d, %v", got, err)
	}
}

// A qualified ref the batch refuses exits before ANY request, the -m memory
// lookup included, as in `node get`.
func TestNodeUpdateBatchBadRefSendsNothing4068(t *testing.T) {
	gql, captured := captureGraphQL(t, map[string]string{})
	_, err := run4068(t, gql.URL, "hrn:mem:acme.com:kb", "findings:a",
		"-m", "0123456789abcdef0123456789abcdef", "--type", "info", "--reason", "r")
	if got := exitCodeFor(err); got != exitcode.Usage {
		t.Fatalf("exit %d (%v), want %d", got, err, exitcode.Usage)
	}
	if len(captured) != 0 {
		t.Errorf("a request was sent: %v", captured)
	}
}

// A result list shorter than the request is never read as success.
func TestNodeUpdateBatchShortResults4068(t *testing.T) {
	gql := fakeGraphQL(t, map[string]string{"UpdateNodes": results4068(false, row4068(ref4068a, "UNCHANGED", ""))})
	out, err := run4068(t, gql.URL, ref4068a, ref4068b, "--type", "info", "--reason", "r")
	if err == nil || !strings.Contains(err.Error(), "one result per node") {
		t.Fatalf("error %v", err)
	}
	if out != "" {
		t.Errorf("stdout %q", out)
	}
}

// Rows stay in request order when unresolved event codes sit between sent refs.
func TestNodeUpdateBatchMixedAbsentRefs4068(t *testing.T) {
	const code = "hrn:eventcode:acme.com:team-agent:no.such"
	gql, captured := captureGraphQL(t, map[string]string{
		"ResolveUrn":  `{"data":{"resolveUrn":null}}`,
		"UpdateNodes": results4068(false, row4068(ref4068a, "UNCHANGED", ""), row4068(ref4068b, "UNCHANGED", "")),
	})
	out, _ := run4068(t, gql.URL, code, ref4068a, code, ref4068b, "--type", "info", "--reason", "r")
	if got := input4068(t, captured)["nodes"]; !reflect.DeepEqual(got, []any{ref4068a, ref4068b}) {
		t.Errorf("nodes = %#v", got)
	}
	want := "UNAVAILABLE  " + code + "\nUNCHANGED  " + ref4068a + "\nUNAVAILABLE  " + code + "\nUNCHANGED  " + ref4068b + "\n"
	if out != want {
		t.Errorf("text:\n%q\nwant:\n%q", out, want)
	}
}

// A memory ID on -m is read and composed into each bare loc's URN.
func TestNodeUpdateBatchMemoryID4068(t *testing.T) {
	gql, captured := captureGraphQL(t, map[string]string{
		"GetMemory":   `{"data":{"memory":{"id":"0123456789abcdef0123456789abcdef","urn":"hrn:mem:acme.com:kb"}}}`,
		"UpdateNodes": results4068(false, row4068(ref4068a, "UNCHANGED", "")),
	})
	if _, err := run4068(t, gql.URL, "findings:a", "-m", "0123456789abcdef0123456789abcdef", "--type", "info", "--reason", "r"); err != nil {
		t.Fatal(err)
	}
	if got := input4068(t, captured)["nodes"]; !reflect.DeepEqual(got, []any{ref4068a}) {
		t.Errorf("nodes = %#v", got)
	}
}

// A status this CLI does not know is not read as success, and a server string
// cannot forge a second line.
func TestNodeUpdateBatchUnknownStatusAndUnsafeText4068(t *testing.T) {
	gql := fakeGraphQL(t, map[string]string{"UpdateNodes": results4068(false, row4068(ref4068a, "DEFERRED", ""))})
	_, err := run4068(t, gql.URL, ref4068a, "--type", "info", "--reason", "r")
	if got := exitCodeFor(err); got != exitcode.Error {
		t.Errorf("unknown status: exit %d (%v), want %d", got, err, exitcode.Error)
	}
	gql = fakeGraphQL(t, map[string]string{"UpdateNodes": results4068(false,
		row4068(ref4068a, "SKIPPED", `"reason":"X\nUPDATED  forged","revision":null`))})
	out, _ := run4068(t, gql.URL, ref4068a, "--type", "info", "--reason", "r")
	if strings.Count(out, "\n") != 1 {
		t.Errorf("the reason added a line:\n%q", out)
	}
}

func TestNodeUpdateBatchNilResult4068(t *testing.T) {
	gql := fakeGraphQL(t, map[string]string{"UpdateNodes": `{"data":{"updateNodes":null}}`})
	_, err := run4068(t, gql.URL, ref4068a, "--type", "info", "--reason", "r")
	if err == nil || !strings.Contains(err.Error(), "one result per node") {
		t.Fatalf("error %v", err)
	}
}

// A lost answer: a real write may have happened and says so; a dry run wrote
// nothing and says that instead. A request that was never processed says neither.
func TestNodeUpdateBatchLostAnswer4068(t *testing.T) {
	const partial = "some nodes may already have been changed"
	cut := refusing4068(t, 200, `{"data":`)
	_, err := run4068(t, cut.URL, ref4068a, "--type", "info", "--reason", "r")
	if err == nil || !strings.Contains(err.Error(), partial) {
		t.Errorf("lost answer: %v", err)
	}
	_, err = run4068(t, cut.URL, ref4068a, "--type", "info", "--reason", "r", "--dry-run")
	if err == nil || strings.Contains(err.Error(), partial) || !strings.Contains(err.Error(), "dry run: nothing was written") {
		t.Errorf("lost dry run: %v", err)
	}
	unprocessed := refusing4068(t, 429, `rate limited`)
	_, err = run4068(t, unprocessed.URL, ref4068a, "--type", "info", "--reason", "r")
	if err == nil || strings.Contains(err.Error(), partial) {
		t.Errorf("not processed: %v", err)
	}
}
