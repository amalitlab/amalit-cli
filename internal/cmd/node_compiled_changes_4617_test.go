package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4617: `node compiled-changes`, one read-only command over
// compiledPromptPartChanges (cor:agt:040:12). Each test below pins one gate
// condition of the CHECKED comment on the issue.

const (
	ccURN   = "hrn:node:acme.com:iris-system:boot:compiled"
	ccURN2  = "hrn:node:acme.com:iris-system:boot:other"
	ccID    = "0123456789abcdef0123456789abcdef"
	ccID2   = "fedcba9876543210fedcba9876543210"
	ccNone  = `{"data":{"compiledPromptPartChanges":[]}}`
	ccPlain = "no answer (not readable, or not a compiled prompt)"
)

type ccServer struct {
	URL string
	mu  sync.Mutex
	ops []string
	// resolveErr, when set, answers ResolveUrn for the URN it names with this GraphQL error body.
	resolveErr map[string]string
	// kinds, when set, answers ResolveUrn for the URN it names with this kind instead of "node".
	kinds map[string]string
	// refs holds the nodeRefs variable of each CompiledPromptPartChanges call.
	refs [][]string
}

// setResolveErr and setKind set the fake's answers under the lock the handler reads them under.
func (s *ccServer) setResolveErr(urn, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resolveErr == nil {
		s.resolveErr = map[string]string{}
	}
	s.resolveErr[urn] = body
}

func (s *ccServer) setKind(urn, kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kinds == nil {
		s.kinds = map[string]string{}
	}
	s.kinds[urn] = kind
}

// opNames and sentRefs return copies read under the lock.
func (s *ccServer) opNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ops...)
}

func (s *ccServer) sentRefs() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]string(nil), s.refs...)
}

func (s *ccServer) count(op string) int {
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

// newCCServer answers ResolveUrn from urns (url -> id; absent = null) and the
// compiled-changes query with changes.
func newCCServer(t *testing.T, urns map[string]string, changes string) *ccServer {
	t.Helper()
	s := &ccServer{}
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
		w.Header().Set("Content-Type", "application/json")
		switch body.OperationName {
		case "ResolveUrn":
			var v struct {
				Urn string `json:"urn"`
			}
			_ = json.Unmarshal(body.Variables, &v)
			s.mu.Lock()
			e, isErr := s.resolveErr[v.Urn]
			kind, isKind := s.kinds[v.Urn]
			s.mu.Unlock()
			if isErr {
				_, _ = w.Write([]byte(e))
				return
			}
			if !isKind {
				kind = "node"
			}
			if id, ok := urns[v.Urn]; ok {
				_, _ = w.Write([]byte(`{"data":{"resolveUrn":{"id":"` + id + `","kind":"` + kind + `","memoryId":"m1"}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"resolveUrn":null}}`))
		case "CompiledPromptPartChanges":
			var v struct {
				NodeRefs []string `json:"nodeRefs"`
			}
			_ = json.Unmarshal(body.Variables, &v)
			s.mu.Lock()
			s.refs = append(s.refs, v.NodeRefs)
			s.mu.Unlock()
			_, _ = w.Write([]byte(changes))
		default:
			t.Errorf("unexpected operation %q", body.OperationName)
			_, _ = w.Write([]byte(`{"errors":[{"message":"unexpected operation"}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

func runCC(t *testing.T, s *ccServer, args ...string) (string, error) {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"node", "compiled-changes"}, args...), "--server", s.URL))
	err := root.Execute()
	return out.String(), err
}

func ccEntry(id string, rev string, change string, parts ...string) string {
	return `{"nodeId":"` + id + `","revNo":` + rev + `,"change":"` + change + `","parts":[` + strings.Join(parts, ",") + `]}`
}

func ccPart(order int, kind, id, change string) string {
	return `{"order":` + strconv.Itoa(order) + `,"parent":null,"kind":"` + kind + `","nodeId":"` + id + `","revNo":3,"change":"` + change + `"}`
}

func ccData(entries ...string) string {
	return `{"data":{"compiledPromptPartChanges":[` + strings.Join(entries, ",") + `]}}`
}

// Condition 1: a query only. The operation file holds one query and no mutation.
func TestCompiledChangesOperationIsOneQuery4617(t *testing.T) {
	raw, err := os.ReadFile("../api/queries/compiled_changes.graphql")
	if err != nil {
		t.Fatal(err)
	}
	doc, perr := parser.ParseQuery(&ast.Source{Name: "compiled_changes.graphql", Input: string(raw)})
	if perr != nil {
		t.Fatal(perr)
	}
	if len(doc.Operations) != 1 || doc.Operations[0].Operation != ast.Query || len(doc.Fragments) != 0 {
		t.Fatalf("the operation file must hold exactly one query operation and no mutation or subscription: %d operations", len(doc.Operations))
	}
}

// Condition 2: a ref the caller cannot read, a ref that names no node and a node
// that is not a compiled prompt print the same line, in text and in --json,
// whichever step found it missing.
func TestCompiledChangesNoAnswerIsOneLineWhateverTheCause4617(t *testing.T) {
	for _, mode := range [][]string{{}, {"--json"}} {
		// (a) the URN names nothing: resolveUrn is null, the query is never sent.
		a := newCCServer(t, nil, ccNone)
		outA, errA := runCC(t, a, append([]string{ccURN}, mode...)...)
		// (b) it names a node, and the server leaves it out (not readable, or not compiled).
		b := newCCServer(t, map[string]string{ccURN: ccID}, ccNone)
		outB, errB := runCC(t, b, append([]string{ccURN}, mode...)...)
		// (c) the same, with another node answered in the same call: the ref still has no answer.
		c := newCCServer(t, map[string]string{ccURN: ccID, ccURN2: ccID2}, ccData(ccEntry(ccID2, "2", "UNCHANGED")))
		outC, _ := runCC(t, c, append([]string{ccURN, ccURN2}, mode...)...)
		if exitCodeFor(errA) != exitcode.NotFound || exitCodeFor(errB) != exitcode.NotFound {
			t.Fatalf("no answered ref must exit 4: %v / %v", errA, errB)
		}
		if outA != outB {
			t.Fatalf("a missing node and an unanswered node must print the same bytes (mode %v):\n%q\n%q", mode, outA, outB)
		}
		if len(mode) == 0 && !strings.Contains(outA, ccURN+": "+ccPlain) {
			t.Fatalf("want the one plain line, got %q", outA)
		}
		if !strings.Contains(outC, ccURN) || !strings.Contains(outC, ccPlain) && len(mode) == 0 {
			t.Fatalf("an unanswered ref beside an answered one must still print the line: %q", outC)
		}
		if a.count("CompiledPromptPartChanges") != 0 {
			t.Fatalf("nothing resolved, so nothing is asked")
		}
	}
}

// Condition 3: UNKNOWN keeps the server's word, in text and --json; a node with no
// compile record reads "-" for its revision, never as unchanged.
func TestCompiledChangesUnknownNeverShownAsUnchanged4617(t *testing.T) {
	s := newCCServer(t, map[string]string{ccURN: ccID, ccURN2: ccID2}, ccData(
		ccEntry(ccID, "7", "UNKNOWN", ccPart(0, "source", "s1", "UNCHANGED"), ccPart(1, "include", "i1", "UNKNOWN")),
		ccEntry(ccID2, "null", "UNKNOWN")))
	out, err := runCC(t, s, ccURN, ccURN2)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(out, "\n") {
		if (strings.HasPrefix(line, ccURN+" ") || strings.HasPrefix(line, ccURN2+" ")) && (strings.Contains(line, "UNCHANGED") || !strings.Contains(line, "UNKNOWN")) {
			t.Fatalf("an UNKNOWN node was shown as something else: %q", line)
		}
	}
	for _, want := range []string{ccID + " ", "UNKNOWN", "i1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "s1") {
		t.Fatalf("an UNCHANGED part is listed only with --parts:\n%s", out)
	}
	j, err := runCC(t, s, ccURN, ccURN2, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct {
		Results []struct {
			Ref, NodeID, Change string
			RevNo               *int
		}
	}
	if err := json.Unmarshal([]byte(j), &dto); err != nil {
		t.Fatal(err)
	}
	if len(dto.Results) != 2 || dto.Results[0].Change != "UNKNOWN" || dto.Results[1].Change != "UNKNOWN" || dto.Results[1].RevNo != nil {
		t.Fatalf("--json must keep the server's word: %s", j)
	}
}

// Condition 4: more than 50 refs is exit 2 and nothing is sent; a repeated ref is
// sent once and answered once.
func TestCompiledChangesRefLimitAndRepeats4617(t *testing.T) {
	s := newCCServer(t, nil, ccNone)
	var refs []string
	for i := 0; i < 51; i++ {
		refs = append(refs, "hrn:node:acme.com:iris-system:boot:n"+strings.Repeat("a", i+1))
	}
	_, err := runCC(t, s, refs...)
	if exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("51 refs: want exit 2, got %v", err)
	}
	if ops := s.opNames(); len(ops) != 0 {
		t.Fatalf("nothing may be sent for 51 refs: %v", ops)
	}
	// 50 distinct refs, one of them given twice (51 arguments) is allowed.
	s2 := newCCServer(t, map[string]string{ccURN: ccID}, ccData(ccEntry(ccID, "7", "UNCHANGED")))
	out, err := runCC(t, s2, append(refs[:49:49], ccURN, ccURN)...)
	if err != nil {
		t.Fatalf("a repeated ref must not count twice: %v", err)
	}
	if sent := s2.sentRefs(); s2.count("CompiledPromptPartChanges") != 1 || len(sent[0]) != 1 || sent[0][0] != ccID {
		t.Fatalf("the repeated ref must be sent once, as its id: %v", sent)
	}
	if strings.Count(out, ccID) != 1 {
		t.Fatalf("answered once, got:\n%s", out)
	}
}

// Condition 5: the server's 5000-part refusal is passed through, nothing else printed.
func TestCompiledChangesTooLargePassesThrough4617(t *testing.T) {
	s := newCCServer(t, map[string]string{ccURN: ccID}, `{"errors":[{"message":"too many parts","extensions":{"code":"BOOT_PROMPT_CHANGES_LIST_TOO_LARGE"}}]}`)
	out, err := runCC(t, s, ccURN)
	if err == nil || !strings.Contains(err.Error(), "too many parts") {
		t.Fatalf("the refusal must reach the caller: %v", err)
	}
	if out != "" {
		t.Fatalf("nothing else may be printed, got %q", out)
	}
	// review:map-new-server-error-codes: the suffix rule makes it a usage refusal (2), a list the caller can shorten.
	if got := exitCodeFor(err); got != exitcode.Usage {
		t.Fatalf("BOOT_PROMPT_CHANGES_LIST_TOO_LARGE must exit %d, got %d", exitcode.Usage, got)
	}
}

// Condition 6: --json has [] never null, and ref and nodeId per result.
func TestCompiledChangesJSONShape4617(t *testing.T) {
	s := newCCServer(t, map[string]string{ccURN: ccID}, ccData(ccEntry(ccID, "7", "UNCHANGED")))
	out, err := runCC(t, s, ccURN, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Results    []map[string]json.RawMessage `json:"results"`
		Unanswered json.RawMessage              `json:"unanswered"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw.Unanswered) != "[]" || len(raw.Results) != 1 || string(raw.Results[0]["parts"]) != "[]" ||
		string(raw.Results[0]["ref"]) != `"`+ccURN+`"` || string(raw.Results[0]["nodeId"]) != `"`+ccID+`"` {
		t.Fatalf("shape: %s", out)
	}
}

// Condition 7: exit 0 whatever CHANGE says; a bare loc with no -m is exit 2; a
// bare id is sent as it is, with no lookup.
func TestCompiledChangesExitCodes4617(t *testing.T) {
	s := newCCServer(t, nil, ccData(ccEntry(ccID, "7", "CHANGED", ccPart(0, "source", "s1", "CHANGED"))))
	out, err := runCC(t, s, ccID)
	if err != nil || !strings.Contains(out, "CHANGED") || !strings.Contains(out, "s1") {
		t.Fatalf("a CHANGED prompt is a successful read: %v\n%s", err, out)
	}
	if s.count("ResolveUrn") != 0 {
		t.Fatalf("an id needs no lookup")
	}
	s2 := newCCServer(t, nil, ccNone)
	if _, err := runCC(t, s2, "boot:compiled"); exitCodeFor(err) != exitcode.Usage || len(s2.opNames()) != 0 {
		t.Fatalf("a bare loc without -m: want exit 2 and nothing sent, got %v %v", err, s2.opNames())
	}
	if _, err := runCC(t, s2); err == nil || len(s2.opNames()) != 0 {
		t.Fatalf("no ref: want a usage refusal and nothing sent, got %v %v", err, s2.opNames())
	}
	s3 := newCCServer(t, nil, `{"errors":[{"message":"nope","extensions":{"code":"UNAUTHENTICATED"}}]}`)
	if _, err := runCC(t, s3, ccID); exitCodeFor(err) != exitcode.AuthRequired {
		t.Fatalf("unauthenticated: want exit 3, got %v", err)
	}
}

// Two spellings of one node are asked once, as one id.
func TestCompiledChangesTwoSpellingsOfOneNodeAskedOnce4617(t *testing.T) {
	s := newCCServer(t, map[string]string{ccURN: ccID}, ccData(ccEntry(ccID, "7", "UNCHANGED")))
	if _, err := runCC(t, s, ccURN, ccID); err != nil {
		t.Fatal(err)
	}
	if sent := s.sentRefs(); len(sent) != 1 || len(sent[0]) != 1 {
		t.Fatalf("one node, one id in the call: %v", sent)
	}
}

// The counts column: an UNKNOWN part counts as unknown, a CHANGED one as changed.
func TestCompiledChangesCountsPartsByChange4617(t *testing.T) {
	s := newCCServer(t, map[string]string{ccURN: ccID}, ccData(ccEntry(ccID, "7", "CHANGED",
		ccPart(0, "source", "s1", "CHANGED"), ccPart(1, "include", "i1", "UNKNOWN"), ccPart(2, "include", "i2", "UNCHANGED"))))
	out, err := runCC(t, s, ccURN)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, ccURN) {
			if got := strings.Fields(line); len(got) != 7 || got[4] != "1" || got[5] != "1" || got[6] != "3" {
				t.Fatalf("want CHANGED=1 UNKNOWN=1 PARTS=3, got %q", line)
			}
			return
		}
	}
	t.Fatalf("no row for the node:\n%s", out)
}

// BLIND P2-1: "unanswered" keeps the order the refs were asked in, whatever the cause
// of each missing answer (unresolved, left out by the server, refused on lookup).
func TestCompiledChangesUnansweredKeepsInputOrder4617(t *testing.T) {
	const a, b, c, d = "hrn:node:acme.com:s:a", "hrn:node:acme.com:s:b", "hrn:node:acme.com:s:c", "hrn:node:acme.com:s:d"
	// a: resolves, server omits; b: names nothing; c: lookup refused; d: answered.
	s := newCCServer(t, map[string]string{a: ccID, d: ccID2}, ccData(ccEntry(ccID2, "2", "UNCHANGED")))
	s.setResolveErr(c, `{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`)
	out, err := runCC(t, s, a, b, c, d, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct{ Unanswered []string }
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatal(err)
	}
	if strings.Join(dto.Unanswered, ",") != a+","+b+","+c {
		t.Fatalf("unanswered must follow the order asked, got %v", dto.Unanswered)
	}
	text, terr := runCC(t, s, a, b, c, d)
	if terr != nil {
		t.Fatal(terr)
	}
	if strings.Index(text, a) >= strings.Index(text, b) || strings.Index(text, b) >= strings.Index(text, c) {
		t.Fatalf("text order must follow the order asked:\n%s", text)
	}
}

// BLIND P2-2: a refused lookup is a ref with no answer, not a different error; a
// sign-in failure still fails the call.
func TestCompiledChangesRefusedLookupIsNoAnswer4617(t *testing.T) {
	forbidden := `{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`
	s := newCCServer(t, nil, ccNone)
	s.setResolveErr(ccURN, forbidden)
	got, errF := runCC(t, s, ccURN)
	missing, errM := runCC(t, newCCServer(t, nil, ccNone), ccURN)
	if exitCodeFor(errF) != exitcode.NotFound || exitCodeFor(errM) != exitcode.NotFound || got != missing {
		t.Fatalf("a refused lookup must read like a missing node: %v %v\n%q\n%q", errF, errM, got, missing)
	}
	s2 := newCCServer(t, nil, ccNone)
	s2.setResolveErr(ccURN, `{"errors":[{"message":"sign in","extensions":{"code":"UNAUTHENTICATED"}}]}`)
	if _, err := runCC(t, s2, ccURN); exitCodeFor(err) != exitcode.AuthRequired {
		t.Fatalf("unauthenticated must still fail the call with 3, got %v", err)
	}
}

// #4751 item 2: the text table leads with the ref as typed, so a URN ref maps to its row;
// --json is unchanged (ref stays the normalised ref, no extra key).
func TestCompiledChangesTableShowsTypedRef4751(t *testing.T) {
	s := newCCServer(t, map[string]string{ccURN: ccID}, ccData(ccEntry(ccID, "7", "UNCHANGED")))
	out, err := runCC(t, s, "  "+ccURN+"  ")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if f := strings.Fields(lines[0]); len(f) < 3 || f[0] != "REF" {
		t.Fatalf("the table must lead with a REF column: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], ccURN+" ") || !strings.Contains(lines[1], ccID) {
		t.Fatalf("the row must show the typed ref, then the node id: %q", lines[1])
	}
	j, err := runCC(t, s, ccURN, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct{ Results []map[string]json.RawMessage }
	if err := json.Unmarshal([]byte(j), &raw); err != nil || len(raw.Results) != 1 {
		t.Fatalf("%v %s", err, j)
	}
	if len(raw.Results[0]) != 5 {
		t.Fatalf("--json keeps its five result keys (ref, nodeId, revNo, change, parts), got %s", j)
	}
}

// #4751 item 1: a 32-digit id typed in capitals is asked as the lower-case id; an
// answer for a node that was NOT asked is still the hard integrity error.
func TestCompiledChangesCapitalIDAskedLowercase4751(t *testing.T) {
	upper := strings.ToUpper(ccID)
	s := newCCServer(t, nil, ccData(ccEntry(ccID, "7", "UNCHANGED")))
	out, err := runCC(t, s, upper)
	if err != nil {
		t.Fatalf("a capital id must be read as the id: %v", err)
	}
	if sent := s.sentRefs(); len(sent) != 1 || len(sent[0]) != 1 || sent[0][0] != ccID {
		t.Fatalf("the id must be asked in lower case: %v", sent)
	}
	if !strings.HasPrefix(strings.Split(out, "\n")[1], upper+" ") {
		t.Fatalf("the REF column shows what was typed: %q", out)
	}
	// both spellings of one id are one node, asked once.
	s2 := newCCServer(t, nil, ccData(ccEntry(ccID, "7", "UNCHANGED")))
	if _, err := runCC(t, s2, upper, ccID); err != nil || len(s2.sentRefs()[0]) != 1 {
		t.Fatalf("one node, asked once: %v %v", err, s2.sentRefs())
	}
	// an answer for another node is still refused.
	s3 := newCCServer(t, nil, ccData(ccEntry(ccID2, "7", "UNCHANGED")))
	if _, err := runCC(t, s3, upper); exitCodeFor(err) != exitcode.Error || !strings.Contains(err.Error(), "not asked") {
		t.Fatalf("an answer for a node that was not asked must stay a hard error: %v", err)
	}
}

// #4751 item 3 and the no-oracle rule: a URN that resolves to something that is not a
// node reads as no answer, byte for byte like a missing node (the Usage arm).
func TestCompiledChangesWrongKindURNIsNoAnswer4751(t *testing.T) {
	wrong := newCCServer(t, map[string]string{ccURN: ccID}, ccNone)
	wrong.setKind(ccURN, "memory")
	got, errW := runCC(t, wrong, ccURN)
	missing, errM := runCC(t, newCCServer(t, nil, ccNone), ccURN)
	if exitCodeFor(errW) != exitcode.NotFound || exitCodeFor(errM) != exitcode.NotFound || got != missing {
		t.Fatalf("a URN that is not a node must read like a missing one: %v %v\n%q\n%q", errW, errM, got, missing)
	}
	if wrong.count("CompiledPromptPartChanges") != 0 {
		t.Fatalf("nothing resolved, so nothing is asked")
	}
}

// #4751 item 4: --parts lists every part; a null revision is "-" in the table;
// a partial answer keeps the answered row and names the rest; -m composes a bare loc.
func TestCompiledChangesPartsPartialAndMemory4751(t *testing.T) {
	const loc = "ama:node:acme.com:iris-system:boot:compiled" // what -m composes
	s := newCCServer(t, map[string]string{loc: ccID, ccURN2: ccID2}, ccData(
		ccEntry(ccID, "null", "UNKNOWN", ccPart(0, "source", "s1", "UNCHANGED"))))
	out, err := runCC(t, s, "boot:compiled", ccURN2, "-m", "hrn:mem:acme.com:iris-system", "--parts")
	if err != nil {
		t.Fatal(err)
	}
	var row string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, ccID) && strings.Contains(l, "UNKNOWN") {
			row = l
			break
		}
	}
	// ref, node, revision "-", change UNKNOWN, 0 changed, 0 unknown, 1 part
	if f := strings.Fields(row); len(f) != 7 || f[2] != "-" || f[3] != "UNKNOWN" {
		t.Fatalf("a null revision must read '-': %q\n%s", row, out)
	}
	if !strings.Contains(out, "s1") {
		t.Fatalf("--parts lists the UNCHANGED part too:\n%s", out)
	}
	if !strings.Contains(out, ccURN2+": "+ccPlain) {
		t.Fatalf("the ref the server left out is named beside the answered one:\n%s", out)
	}
	if sent := s.sentRefs(); len(sent) != 1 || len(sent[0]) != 2 {
		t.Fatalf("both ids in one call: %v", sent)
	}
}
