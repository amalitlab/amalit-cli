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
func TestHostWorkersRetriesWithoutWorkerUrn(t *testing.T) {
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
func TestHostWorkersRetryDoesNotMaskOtherRejections(t *testing.T) {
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

// ---- amalit-cli#4272: the pins the #4229 reviews asked for ----

// Control characters in a worker's or host's own strings never reach the terminal in text mode, and
// never forge a row; --json carries them as returned.
func TestHostWorkersTextNeutralisesControlCharacters(t *testing.T) {
	evil := "x\x1b[31mred\nforged\rrow\x07\x00nul\x08bs\u0085c1"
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
	if strings.ContainsAny(out, "\x1b\r\x07\x00\x08\u0085") {
		t.Errorf("a control character reached the text output: %q", out)
	}
	for _, kept := range []string{"red", "forged", "row", "nul", "bs", "c1"} {
		if !strings.Contains(out, kept) {
			t.Errorf("neutralising keeps the visible text, %q is gone:\n%s", kept, out)
		}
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
func TestHostWorkersOffsetAloneReadsOnePageOfTwenty(t *testing.T) {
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
func TestHostWorkersRegisteredOnlyLiveAndLost(t *testing.T) {
	row := workerRow("w1", "Jonas", "", nil, 0, false,
		[]string{regHost("h-rlive", true, "2026-12-21T01:00:00Z", ""), regHost("h-rlost", false, "2026-12-20T01:00:00Z", "2026-12-20T05:00:00Z")}, 2, false)
	server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {workersPageBody([]string{row}, 1, false)}, "TeamAppIdentity": {workersLabel}})
	out, err := hostWorkersRun(t, server)
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]string{"h-rlive": "live", "h-rlost": "lost 2026-12-20T05:00:00Z"} {
		if got := tableCell(t, out, host, "STATE"); got != want {
			t.Errorf("host %s: STATE cell = %q, want %q", host, got, want)
		}
	}
}

// A null row in a page is skipped and named; the continue offset still advances by what the server
// served, so the skipped row is not asked for again. Each case has its own fake: none depends on
// another's call sequence.
func TestHostWorkersNullRowIsSkippedAndNamed(t *testing.T) {
	row := workerRow("w1", "Jonas", "", nil, 0, false, nil, 0, false)
	one := func(items []string, total int, more bool) string {
		return workersPageBody(items, total, more)
	}
	t.Run("text", func(t *testing.T) {
		server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {one([]string{"null", row}, 5, true)}, "TeamAppIdentity": {workersLabel}})
		out, err := hostWorkersRun(t, server, "--limit", "2")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "page: 1 of 5 from offset 0 (1 null row skipped)") || !strings.Contains(out, "--offset 2") {
			t.Errorf("the page line names the skipped row and the hint advances by 2:\n%s", out)
		}
	})
	t.Run("json", func(t *testing.T) {
		server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {one([]string{"null", row}, 5, true)}})
		jsonOut, err := hostWorkersRun(t, server, "--limit", "2", "--json")
		if err != nil {
			t.Fatal(err)
		}
		var page hostWorkerPageDTO
		if err := json.Unmarshal([]byte(jsonOut), &page); err != nil || page.Served != 2 || len(page.Items) != 1 || page.NextOffset == nil || *page.NextOffset != 2 {
			t.Errorf("served 2, shown 1, next 2: %v %+v", err, page)
		}
	})
	t.Run("only nulls", func(t *testing.T) {
		server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {one([]string{"null"}, 1, false)}, "TeamAppIdentity": {workersLabel}})
		out, err := hostWorkersRun(t, server, "--limit", "1")
		if err != nil || !strings.Contains(out, "no workers on this page (total 1; 1 null row skipped)") {
			t.Errorf("a page of only null rows says so, with no nested parentheses: %v\n%s", err, out)
		}
	})
}

// The server says more exist but served nothing: there is no offset to continue from, and the text
// says so rather than ending silently.
func TestHostWorkersMoreWithNoRowsServedIsSaid(t *testing.T) {
	server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {workersPageBody(nil, 9, true), workersPageBody(nil, 9, true)}, "TeamAppIdentity": {workersLabel}})
	out, err := hostWorkersRun(t, server, "--offset", "40")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "the server reports more workers but served none on this page, so there is no offset to continue from") {
		t.Errorf("the dead end is named:\n%s", out)
	}
	if strings.Contains(out, "continue:") {
		t.Errorf("no continue hint without a served row:\n%s", out)
	}
	jsonOut, err := hostWorkersRun(t, server, "--offset", "40", "--json")
	if err != nil || !strings.Contains(jsonOut, `"hasMore": true`) || !strings.Contains(jsonOut, `"nextOffset": null`) {
		t.Errorf("--json keeps hasMore true and a null nextOffset: %v\n%s", err, jsonOut)
	}
}

// A server without workerUrn is read, and text mode says so on stderr (the URN column is simply
// absent otherwise); --json stays clean. The field-less request really lacks the field.
func TestHostWorkersWithoutWorkerUrnIsSaidOnStderr(t *testing.T) {
	row := strings.ReplaceAll(workerRow("w1", "Jonas", "", nil, 0, false, nil, 0, false), `"workerUrn":null,`, "")
	if strings.Contains(row, "workerUrn") {
		t.Fatal("the fixture row must not carry workerUrn")
	}
	for _, asJSON := range []bool{false, true} {
		server, calls := hostListPageFake(t, map[string][]string{
			"HostWorkerView":      {workerUrnRejected},
			"HostWorkerViewNoUrn": {workersPageBody([]string{row}, 1, false)},
			"TeamAppIdentity":     {workersLabel},
		})
		args := []string{}
		if asJSON {
			args = append(args, "--json")
		}
		out, errOut, err := hostWorkersRunBoth(t, server, args...)
		if err != nil {
			t.Fatal(err)
		}
		note := "note: this server does not return worker URNs (hadron-server#7227); showing workers without them"
		if got := strings.Contains(errOut, note); got == asJSON {
			t.Errorf("json=%v: stderr note present=%v, want %v: %q", asJSON, got, !asJSON, errOut)
		}
		if strings.Contains(out, "note:") {
			t.Errorf("the note goes to stderr, never stdout: %q", out)
		}
		var asked, askedNoUrn string
		for _, c := range calls() {
			switch c.op {
			case "HostWorkerView":
				asked = c.query
			case "HostWorkerViewNoUrn":
				askedNoUrn = c.query
			}
		}
		if !strings.Contains(asked, "workerUrn") || askedNoUrn == "" || strings.Contains(askedNoUrn, "workerUrn") {
			t.Errorf("the first document asks workerUrn and the retry does not:\n%s\n---\n%s", asked, askedNoUrn)
		}
	}
}

// Rejections that are not exactly "workerUrn is unknown" are not swallowed by the retry.
func TestHostWorkersRetryOnlyForWorkerUrnAlone(t *testing.T) {
	validation := func(field string) string {
		return `{"errors":[{"message":"Cannot query field \"` + field + `\" on type \"HostWorkerViewRow\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	}
	two := `{"errors":[{"message":"Cannot query field \"workerUrn\" on type \"HostWorkerViewRow\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"placedHosts\" on type \"HostWorkerViewRow\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	for name, body := range map[string]string{
		"names neither field":        validation("somethingElse"),
		"workerUrn plus another one": two,
	} {
		t.Run(name, func(t *testing.T) {
			server, calls := hostListPageFake(t, map[string][]string{"HostWorkerView": {body}, "TeamAppIdentity": {workersLabel}})
			_, err := hostWorkersRun(t, server)
			if err == nil {
				t.Fatal("the rejection must surface")
			}
			if n := len(workersCalls(calls())) + len(opNamesOf(calls(), "HostWorkerViewNoUrn")); n != 1 {
				t.Errorf("no retry: %d requests", n)
			}
		})
	}
	t.Run("the retry itself fails", func(t *testing.T) {
		server, calls := hostListPageFake(t, map[string][]string{
			"HostWorkerView":      {validation("workerUrn")},
			"HostWorkerViewNoUrn": {`{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`},
			"TeamAppIdentity":     {workersLabel},
		})
		out, err := hostWorkersRun(t, server)
		if err == nil || !strings.Contains(err.Error(), "internal error") {
			t.Fatalf("the retry's own error surfaces: %v\n%s", err, out)
		}
		if got := strings.Join(opNames(calls()), ","); got != "HostWorkerView,HostWorkerViewNoUrn" {
			t.Errorf("exactly one retry, got %s", got)
		}
	})
}

func opNamesOf(cs []hostListCall, op string) []hostListCall {
	out := []hostListCall{}
	for _, c := range cs {
		if c.op == op {
			out = append(out, c)
		}
	}
	return out
}

// The default drain refuses a hasMore that stops progressing rather than spinning or printing part.
func TestHostWorkersDrainRefusesAStalledHasMore(t *testing.T) {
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
func TestHostWorkersNullHostEntryIsNamed(t *testing.T) {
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
