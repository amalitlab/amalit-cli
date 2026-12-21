package team

// amalit-cli#4235 item 1: a server between hostWorkerView (#6367/#6664) and workerUrn (#7227) serves
// the read but rejects the document that asks for workerUrn. `team host workers` must keep working
// there: it retries ONCE without the field (loses only the URN) and says nothing is wrong.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

const workerUrnRejected = `{"errors":[{"message":"Cannot query field \"workerUrn\" on type \"HostWorkerViewRow\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

func opNames(cs []hostListCall) []string {
	out := []string{}
	for _, c := range cs {
		if c.op != "TeamAppIdentity" {
			out = append(out, c.op)
		}
	}
	return out
}

// Every shape retries exactly once, then keeps asking the field-less document: a two-page drain is
// HostWorkerView (rejected), then the field-less document for page one and for page two.
func TestHostWorkersRetriesWithoutWorkerUrn4235(t *testing.T) {
	rowA := workerRow("w1", "Jonas", "", []string{placedHost("h1", true, "2026-12-21T01:00:00Z", "")}, 1, false, nil, 0, false)
	rowB := workerRow("w2", "Ada", "", nil, 0, false, []string{regHost("h2", false, "2026-12-19T00:00:00Z", "")}, 1, false)
	noURN := func(s string) string { return strings.ReplaceAll(s, `"workerUrn":null,`, "") }
	t.Run("drain", func(t *testing.T) {
		server, calls := hostListPageFake(t, map[string][]string{
			"HostWorkerView":      {workerUrnRejected},
			"HostWorkerViewNoUrn": {noURN(workersPageBody([]string{rowA}, 2, true)), noURN(workersPageBody([]string{rowB}, 2, false))},
			"TeamAppIdentity":     {workersLabel},
		})
		out, err := hostWorkersRun(t, server)
		if err != nil {
			t.Fatalf("an older server that lacks workerUrn must still be read: %v\n%s", err, out)
		}
		for _, want := range []string{"worker: Jonas\n", "worker: Ada\n", "h1", "h2"} {
			if !strings.Contains(out, want) {
				t.Errorf("text must contain %q:\n%s", want, out)
			}
		}
		if got, want := strings.Join(opNames(calls()), ","), "HostWorkerView,HostWorkerViewNoUrn,HostWorkerViewNoUrn"; got != want {
			t.Errorf("requests = %s, want %s (one rejected try, then the field-less document per page)", got, want)
		}
	})
	t.Run("single page json", func(t *testing.T) {
		server, calls := hostListPageFake(t, map[string][]string{
			"HostWorkerView":      {workerUrnRejected},
			"HostWorkerViewNoUrn": {noURN(workersPageBody([]string{rowA}, 1, false))},
		})
		out, err := hostWorkersRun(t, server, "--json", "--limit", "5")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, `"workerUrn": null`) && !strings.Contains(out, `"workerUrn":null`) {
			t.Errorf("--json carries a null workerUrn when the server cannot say one:\n%s", out)
		}
		if got, want := strings.Join(opNames(calls()), ","), "HostWorkerView,HostWorkerViewNoUrn"; got != want {
			t.Errorf("requests = %s, want %s", got, want)
		}
	})
}

// A server that rejects BOTH hostWorkerView and workerUrn is the older-than-#6664 case: the
// not-available line, no retry. A rejection that names neither is not swallowed either.
func TestHostWorkersRetryDoesNotMaskOtherRejections4235(t *testing.T) {
	server, calls := hostListPageFake(t, map[string][]string{
		"HostWorkerView":  {`{"errors":[{"message":"Cannot query field \"hostWorkerView\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`},
		"TeamAppIdentity": {workersLabel},
	})
	_, err := hostWorkersRun(t, server)
	if err == nil || !strings.Contains(err.Error(), "is not available on it") || exitcode.FromError(err) != exitcode.Error {
		t.Fatalf("want the not-available line, got %v", err)
	}
	if n := len(workersCalls(calls())); n != 1 {
		t.Errorf("the missing read is not retried: %d requests", n)
	}
}

// ---- amalit-cli#4235 item 2 and 5: the pins the #4229 reviews asked for ----

// Control characters in a worker's or host's own strings never reach the terminal in text mode, and
// never forge a row; --json carries them as returned.
func TestHostWorkersTextNeutralisesControlCharacters4235(t *testing.T) {
	evil := "x\x1b[31mred\nforged\rrow\x07"
	host, _ := json.Marshal(map[string]any{"hostId": "h-ctl", "label": evil, "workdir": evil, "family": "claude", "live": false, "refreshedAt": "2026-12-20T01:00:00Z", "lostAt": evil})
	row, _ := json.Marshal(map[string]any{"workerId": "w1", "workerName": evil, "workerUrn": nil,
		"placedHosts": []json.RawMessage{host}, "placedHostsTotal": 1, "placedHostsTruncated": false,
		"registeredOnly": []json.RawMessage{}, "registeredOnlyTotal": 0, "registeredOnlyTruncated": false})
	body := workersPageBody([]string{string(row)}, 1, false)
	server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {body, body}, "TeamAppIdentity": {workersLabel}})
	out, err := hostWorkersRun(t, server)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\x1b\r\x07") {
		t.Errorf("a control character reached the text output: %q", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "forged") {
			t.Errorf("an embedded newline forged a line: %q", l)
		}
	}
	jsonOut, err := hostWorkersRun(t, server, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []hostWorkerRowDTO
	if err := json.Unmarshal([]byte(jsonOut), &rows); err != nil || len(rows) != 1 || rows[0].WorkerName != evil || rows[0].PlacedHosts[0].Label != evil {
		t.Errorf("--json carries the original strings: %v %+v", err, rows)
	}
}

// --offset alone is single-page mode with the default limit (20), and --limit alone starts at 0.
func TestHostWorkersOffsetAloneReadsOnePageOfTwenty4235(t *testing.T) {
	row := workerRow("w1", "Jonas", "", nil, 0, false, nil, 0, false)
	server, calls := hostListPageFake(t, map[string][]string{"HostWorkerView": {workersPageBody([]string{row}, 8, false)}, "TeamAppIdentity": {workersLabel}})
	out, err := hostWorkersRun(t, server, "--offset", "7")
	if err != nil {
		t.Fatal(err)
	}
	cs := workersCalls(calls())
	if len(cs) != 1 || string(cs[0].vars["limit"]) != "20" || string(cs[0].vars["offset"]) != "7" {
		t.Errorf("want one request with limit 20 offset 7, got %+v", cs)
	}
	if !strings.Contains(out, "page: 1 of 8 from offset 7") {
		t.Errorf("single-page output expected:\n%s", out)
	}
}

// A host that lists the worker without a placement is told apart live from lost too (the placed rows
// are pinned in TestHostWorkersTextTellsTheStatesApart).
func TestHostWorkersRegisteredOnlyLiveAndLost4235(t *testing.T) {
	row := workerRow("w1", "Jonas", "", nil, 0, false,
		[]string{regHost("h-rlive", true, "2026-12-21T01:00:00Z", ""), regHost("h-rlost", false, "2026-12-20T01:00:00Z", "2026-12-20T05:00:00Z")}, 2, false)
	server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {workersPageBody([]string{row}, 1, false)}, "TeamAppIdentity": {workersLabel}})
	out, err := hostWorkersRun(t, server)
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]string{"h-rlive": "live", "h-rlost": "lost 2026-12-20T05:00:00Z"} {
		cells := cellsOf(lineWith(out, host+" "))
		if len(cells) < 4 || cells[3] != want {
			t.Errorf("host %s: STATE cell must be %q, cells %q", host, want, cells)
		}
	}
}

// A null row in a page is skipped and named; the continue offset still advances by what the server
// served, so the skipped row is not asked for again.
func TestHostWorkersNullRowIsSkippedAndNamed4235(t *testing.T) {
	row := workerRow("w1", "Jonas", "", nil, 0, false, nil, 0, false)
	server, _ := hostListPageFake(t, map[string][]string{
		"HostWorkerView":  {workersPageBody([]string{"null", row}, 5, true), workersPageBody([]string{"null", row}, 5, true), workersPageBody([]string{"null"}, 1, false)},
		"TeamAppIdentity": {workersLabel, workersLabel},
	})
	out, err := hostWorkersRun(t, server, "--limit", "2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "page: 1 of 5 from offset 0 (1 null row skipped)") || !strings.Contains(out, "--offset 2") {
		t.Errorf("the page line names the skipped row and the hint advances by 2:\n%s", out)
	}
	jsonOut, err := hostWorkersRun(t, server, "--limit", "2", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var page hostWorkerPageDTO
	if err := json.Unmarshal([]byte(jsonOut), &page); err != nil || page.Served != 2 || len(page.Items) != 1 || page.NextOffset == nil || *page.NextOffset != 2 {
		t.Errorf("served 2, shown 1, next 2: %v %+v", err, page)
	}
	out, err = hostWorkersRun(t, server, "--limit", "1")
	if err != nil || !strings.Contains(out, "no workers on this page (total 1 (1 null row skipped))") {
		t.Errorf("a page of only null rows says so: %v\n%s", err, out)
	}
}

// The default drain refuses a hasMore that stops progressing rather than spinning or printing part.
func TestHostWorkersDrainRefusesAStalledHasMore4235(t *testing.T) {
	row := workerRow("w1", "Jonas", "", nil, 0, false, nil, 0, false)
	server, calls := hostListPageFake(t, map[string][]string{
		"HostWorkerView":  {workersPageBody([]string{row}, 2, true), workersPageBody(nil, 2, true)},
		"TeamAppIdentity": {workersLabel},
	})
	out, err := hostWorkersRun(t, server)
	if err == nil || !strings.Contains(err.Error(), "empty inventory page with hasMore=true") {
		t.Fatalf("want the stalled-page refusal, got %v\n%s", err, out)
	}
	if strings.Contains(out, "Jonas") {
		t.Errorf("no partial list on failure:\n%s", out)
	}
	if n := len(workersCalls(calls())); n != 2 {
		t.Errorf("stops at the stalled page: %d requests", n)
	}
}

// A null entry inside a host list is named in the heading, beside the real total (item 5: named, not
// silently skipped), and --json does not carry the note.
func TestHostWorkersNullHostEntryIsNamed4235(t *testing.T) {
	row := workerRow("w1", "Jonas", "", []string{"null", placedHost("h1", true, "2026-12-21T01:00:00Z", "")}, 2, false,
		[]string{"null", "null", regHost("h2", true, "2026-12-21T01:00:00Z", "")}, 3, false)
	body := workersPageBody([]string{row}, 1, false)
	server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {body, body}, "TeamAppIdentity": {workersLabel}})
	out, err := hostWorkersRun(t, server)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"placed: 2 (1 null entry skipped)", "lists the worker, no placement: 3 (2 null entries skipped)"} {
		if !strings.Contains(out, want) {
			t.Errorf("text must contain %q:\n%s", want, out)
		}
	}
	jsonOut, err := hostWorkersRun(t, server, "--json")
	if err != nil || strings.Contains(jsonOut, "skipped") || strings.Contains(jsonOut, "Nulls") {
		t.Errorf("--json keeps its shape: %v\n%s", err, jsonOut)
	}
}
