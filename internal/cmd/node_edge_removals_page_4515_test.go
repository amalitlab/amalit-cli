package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4515: `node edge-removals` reads the server's page twin nodeEdgeRemovalsPage (hadron-server#8609), the way
// `node revision list` reads nodeRevisionsPage (cli#1339): the real total and the next offset on stderr, --offset to
// page on, stdout and --json the bare array. A page of exactly the limit is not "more may exist": only hasMore says so
// (cor:api:120:04).

const edgeRemovalsPageResolve4515 = `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`

func edgeRemovalsPageResp4515(n, total int, hasMore bool) string {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"id":"rem%d","createdAt":"2026-10-01T00:00:00Z","edgeLoc":"e%d","edgeName":"n","reason":"TARGET_HARD_DELETED","removedBy":"u1","targetId":"t%d","targetLoc":"t"}`, i, i, i)
	}
	return fmt.Sprintf(`{"data":{"nodeEdgeRemovalsPage":{"total":%d,"hasMore":%v,"items":[%s]}}}`, total, hasMore, strings.Join(rows, ","))
}

func runEdgeRemovalsPage4515(t *testing.T, resp string, args ...string) (vars map[string]any, stdout, stderr string, err error) {
	t.Helper()
	gql, captured := captureGraphQL(t, map[string]string{"ResolveUrn": edgeRemovalsPageResolve4515, "NodeEdgeRemovalsPage": resp})
	out, errOut, err := runEdgeRemovals(t, gql.URL, args...)
	_ = json.Unmarshal(captured["NodeEdgeRemovalsPage"], &vars)
	return vars, out.String(), errOut.String(), err
}

// The default page is asked for by name (20), from offset 0; the real total and the next offset are on stderr.
func TestNodeEdgeRemovalsReadsThePageWithTotalAndNextOffset4515(t *testing.T) {
	vars, _, errOut, err := runEdgeRemovalsPage4515(t, edgeRemovalsPageResp4515(20, 57, true))
	if err != nil {
		t.Fatalf("node edge-removals: %v", err)
	}
	if vars["nodeRef"] != "n1" || vars["limit"] != float64(20) {
		t.Errorf("variables = %v, want nodeRef n1 and the explicit default limit 20", vars)
	}
	for _, want := range []string{"showing 1-20 of 57", "more: --offset 20"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q: %q", want, errOut)
		}
	}
}

// --offset is sent and pages on; the last page names no continuation.
func TestNodeEdgeRemovalsOffsetPagesOnAndTheLastPageEnds4515(t *testing.T) {
	vars, _, errOut, err := runEdgeRemovalsPage4515(t, edgeRemovalsPageResp4515(7, 27, false), "--offset", "20")
	if err != nil {
		t.Fatalf("node edge-removals: %v", err)
	}
	if vars["offset"] != float64(20) {
		t.Errorf("offset sent as %v, want 20", vars["offset"])
	}
	if !strings.Contains(errOut, "showing 21-27 of 27") || strings.Contains(errOut, "more:") {
		t.Errorf("last page: %q", errOut)
	}
}

// A full page whose hasMore is false is the whole list: the old "more may exist" guess is gone.
func TestNodeEdgeRemovalsAFullPageWithoutHasMoreNamesNoContinuation4515(t *testing.T) {
	_, _, errOut, err := runEdgeRemovalsPage4515(t, edgeRemovalsPageResp4515(20, 20, false))
	if err != nil {
		t.Fatalf("node edge-removals: %v", err)
	}
	if strings.Contains(errOut, "more") {
		t.Errorf("a full page that is the whole list must not hint at more: %q", errOut)
	}
}

// The continuation follows hasMore and the rows actually returned, not the limit asked for: a page the server cut short
// (limit 500 asked, the 200 cap, here 5 rows) names the offset after the rows it gave.
func TestNodeEdgeRemovalsContinuationFollowsHasMoreNotLength4515(t *testing.T) {
	_, _, errOut, err := runEdgeRemovalsPage4515(t, edgeRemovalsPageResp4515(5, 40, true), "--limit", "500", "--offset", "10")
	if err != nil {
		t.Fatalf("node edge-removals: %v", err)
	}
	if !strings.Contains(errOut, "showing 11-15 of 40") || !strings.Contains(errOut, "more: --offset 15") {
		t.Errorf("stderr: %q", errOut)
	}
}

// stdout and --json stay the bare array, and an offset past the end is an empty array with the total on stderr.
func TestNodeEdgeRemovalsJSONStaysTheBareArray4515(t *testing.T) {
	_, out, _, err := runEdgeRemovalsPage4515(t, edgeRemovalsPageResp4515(2, 2, false), "--json")
	if err != nil {
		t.Fatalf("node edge-removals: %v", err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 2 || rows[0]["id"] != "rem0" {
		t.Fatalf("--json must stay the bare array of entries: %v %q", err, out)
	}
	_, out, errOut, err := runEdgeRemovalsPage4515(t, edgeRemovalsPageResp4515(0, 2, false), "--json", "--offset", "50")
	if err != nil {
		t.Fatalf("node edge-removals: %v", err)
	}
	if strings.TrimSpace(out) != "[]" || !strings.Contains(errOut, "No edge-removal entries at offset 50 (total 2)") {
		t.Errorf("past the end: stdout %q stderr %q", out, errOut)
	}
}

// A negative offset is refused before anything is sent.
func TestNodeEdgeRemovalsNegativeOffsetIsAUsageError4515(t *testing.T) {
	gql, captured := captureGraphQL(t, map[string]string{"ResolveUrn": edgeRemovalsPageResolve4515, "NodeEdgeRemovalsPage": edgeRemovalsPageResp4515(1, 1, false)})
	_, _, err := runEdgeRemovals(t, gql.URL, "--offset", "-1")
	if exitCodeFor(err) != exitcode.Usage {
		t.Errorf("--offset -1: want exit %d, got %d (%v)", exitcode.Usage, exitCodeFor(err), err)
	}
	if _, sent := captured["NodeEdgeRemovalsPage"]; sent {
		t.Error("nothing may be sent for a negative offset")
	}
}

// The help names --offset and the server's page cap, so a caller does not read one page as the whole list.
func TestNodeEdgeRemovalsHelpNamesOffsetAndTheCap4515(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "edge-removals", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("help: %v", err)
	}
	for _, want := range []string{"--offset", "200", "showing a-b of N"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help must say %q:\n%s", want, out.String())
		}
	}
}

// A page that says more follows but carries no entry is malformed (exit 1), not an empty trail and not a continuation.
func TestNodeEdgeRemovalsAnEmptyPageThatPromisesMoreIsRefused4515(t *testing.T) {
	_, out, _, err := runEdgeRemovalsPage4515(t, edgeRemovalsPageResp4515(0, 57, true), "--offset", "300")
	if err == nil || exitCodeFor(err) != exitcode.Error || strings.TrimSpace(out) != "" {
		t.Errorf("want exit %d and no output, got %d (%v) %q", exitcode.Error, exitCodeFor(err), err, out)
	}
}

// A null page or a null entry is refused with exit 1, never a panic and never an empty trail.
func TestNodeEdgeRemovalsNullPageOrEntryIsRefused4515(t *testing.T) {
	for name, resp := range map[string]string{
		"null page":  `{"data":{"nodeEdgeRemovalsPage":null}}`,
		"null entry": `{"data":{"nodeEdgeRemovalsPage":{"total":1,"hasMore":false,"items":[null]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, out, _, err := runEdgeRemovalsPage4515(t, resp)
			if err == nil || exitCodeFor(err) != exitcode.Error {
				t.Errorf("want exit %d, got %v (%v)", exitcode.Error, exitCodeFor(err), err)
			}
			if strings.TrimSpace(out) != "" {
				t.Errorf("nothing may be printed as the trail: %q", out)
			}
		})
	}
}

// A negative offset is refused before the node is even resolved: nothing is sent at all.
func TestNodeEdgeRemovalsNegativeOffsetSendsNothingAtAll4515(t *testing.T) {
	gql, captured := captureGraphQL(t, map[string]string{"ResolveUrn": edgeRemovalsPageResolve4515, "NodeEdgeRemovalsPage": edgeRemovalsPageResp4515(1, 1, false)})
	_, _, err := runEdgeRemovals(t, gql.URL, "--offset", "-1")
	if exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("want exit %d, got %d (%v)", exitcode.Usage, exitCodeFor(err), err)
	}
	if len(captured) != 0 {
		t.Errorf("a usage error must send nothing, sent %v", captured)
	}
}

// --limit 0 stays valid (cli#1217, and the gate removes no capability): it is sent as 0, asks for no entries, prints the
// total once and names no continuation, even when the server says more follows (a "more: --offset 0" never advances).
func TestNodeEdgeRemovalsLimitZeroReportsOnlyTheTotal4515(t *testing.T) {
	vars, out, errOut, err := runEdgeRemovalsPage4515(t, edgeRemovalsPageResp4515(0, 57, true), "--limit", "0", "--json")
	if err != nil {
		t.Fatalf("--limit 0 must stay valid: %v", err)
	}
	if lim, ok := vars["limit"]; !ok || lim != float64(0) {
		t.Errorf("--limit 0 must be sent as 0, got %v", vars["limit"])
	}
	if strings.TrimSpace(out) != "[]" {
		t.Errorf("stdout must be the empty array: %q", out)
	}
	if !strings.Contains(errOut, "asks for no entries") || !strings.Contains(errOut, "57") {
		t.Errorf("stderr must give the total: %q", errOut)
	}
	if strings.Contains(errOut, "more:") || strings.Contains(errOut, "No edge-removal entries") {
		t.Errorf("no continuation and no 'no entries' line for --limit 0: %q", errOut)
	}
}
