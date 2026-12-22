package team

// amalit-cli#4235 item 1: a server between hostWorkerView (#6367/#6664) and workerUrn (#7227) serves
// the read but rejects the document that asks for workerUrn. `team host workers` must keep working
// there: it retries ONCE without the field (loses only the URN) and says nothing is wrong.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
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

// withoutWorkerUrn renders a page body as a server without workerUrn sends it, and fails the test if
// the field is still in it (a replacement that matched nothing would leave the fixture lying).
func withoutWorkerUrn(t *testing.T, s string) string {
	t.Helper()
	out := strings.ReplaceAll(s, `"workerUrn":null,`, "")
	if strings.Contains(out, "workerUrn") {
		t.Fatalf("the fixture still carries workerUrn: %s", out)
	}
	return out
}

// Every shape retries exactly once, then keeps asking the field-less document: a two-page drain is
// HostWorkerView (rejected), then the field-less document for page one and for page two.
func TestHostWorkersRetriesWithoutWorkerUrn(t *testing.T) {
	rowA := workerRow("w1", "Jonas", "", []string{placedHost("h1", true, "2026-12-21T01:00:00Z", "")}, 1, false, nil, 0, false)
	rowB := workerRow("w2", "Ada", "", nil, 0, false, []string{regHost("h2", false, "2026-12-19T00:00:00Z", "")}, 1, false)
	t.Run("drain", func(t *testing.T) {
		server, calls := hostListPageFake(t, map[string][]string{
			"HostWorkerView":      {workerUrnRejected},
			"HostWorkerViewNoUrn": {withoutWorkerUrn(t, workersPageBody([]string{rowA}, 2, true)), withoutWorkerUrn(t, workersPageBody([]string{rowB}, 2, false))},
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
			"HostWorkerViewNoUrn": {withoutWorkerUrn(t, workersPageBody([]string{rowA}, 1, false))},
		})
		out, err := hostWorkersRun(t, server, "--json", "--limit", "5")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		var page struct {
			Items []map[string]any `json:"items"`
		}
		if err = json.Unmarshal([]byte(out), &page); err != nil {
			t.Fatalf("--json is not a page document: %v\n%s", err, out)
		}
		if len(page.Items) != 1 {
			t.Fatalf("--json page has %d rows, want 1\n%s", len(page.Items), out)
		}
		if urn, present := page.Items[0]["workerUrn"]; !present || urn != nil {
			t.Errorf("--json carries a null workerUrn when the server cannot say one: present=%v value=%v\n%s", present, urn, out)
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
	// Each control character becomes one space and the visible text around it stays, in the worker's
	// name and in the host's cells.
	if want := "worker: x [31mred forged row  nul bs c1\n"; !strings.Contains(out, want) {
		t.Errorf("the neutralised worker name must read %q:\n%s", want, out)
	}
	if got, want := tableCell(t, out, "h-ctl", "LABEL"), "x [31mred forged row  nul bs c1"; got != want {
		t.Errorf("the neutralised label = %q, want %q", got, want)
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
	t.Run("text", func(t *testing.T) {
		server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {workersPageBody([]string{"null", row}, 5, true)}, "TeamAppIdentity": {workersLabel}})
		out, err := hostWorkersRun(t, server, "--limit", "2")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "page: 1 of 5 from offset 0 (1 null row skipped)") || !strings.Contains(out, "--offset 2") {
			t.Errorf("the page line names the skipped row and the hint advances by 2:\n%s", out)
		}
	})
	t.Run("json", func(t *testing.T) {
		server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {workersPageBody([]string{"null", row}, 5, true)}})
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
		server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {workersPageBody([]string{"null"}, 1, false)}, "TeamAppIdentity": {workersLabel}})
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
	var page hostWorkerPageDTO
	if err != nil {
		t.Fatal(err)
	}
	if uerr := json.Unmarshal([]byte(jsonOut), &page); uerr != nil {
		t.Fatalf("--json is not one document: %v\n%s", uerr, jsonOut)
	}
	if !page.HasMore || page.NextOffset != nil || len(page.Items) != 0 {
		t.Errorf("--json keeps hasMore true, no items and a null nextOffset:\n%s", jsonOut)
	}
}

// A server without workerUrn is read in both modes, and text mode says so on stderr (the URN is
// simply absent otherwise); --json stays clean. The note keeps its meaning without a tracker id. The
// field-less request really lacks the field.
func TestHostWorkersWithoutWorkerUrnIsSaidOnStderr(t *testing.T) {
	const note = "note: this server does not return worker URNs; showing workers without them"
	row := withoutWorkerUrn(t, workerRow("w1", "Jonas", "", nil, 0, false, nil, 0, false))
	for _, mode := range []struct {
		name string
		args []string
	}{{"drain", nil}, {"single page", []string{"--limit", "5"}}} {
		for _, format := range []struct {
			name     string
			args     []string
			wantNote bool
		}{{"text", nil, true}, {"json", []string{"--json"}, false}} {
			t.Run(mode.name+" "+format.name, func(t *testing.T) {
				server, calls := hostListPageFake(t, map[string][]string{
					"HostWorkerView":      {workerUrnRejected},
					"HostWorkerViewNoUrn": {workersPageBody([]string{row}, 1, false)},
					"TeamAppIdentity":     {workersLabel},
				})
				out, errOut, err := hostWorkersRunBoth(t, server, append(append([]string{}, mode.args...), format.args...)...)
				if err != nil {
					t.Fatal(err)
				}
				if has := strings.Contains(errOut, note+"\n"); has != format.wantNote {
					t.Errorf("stderr has the note = %v, want %v: %q", has, format.wantNote, errOut)
				}
				if format.wantNote {
					if !strings.Contains(out, "worker: Jonas\n") {
						t.Errorf("the worker row is still shown:\n%s", out)
					}
				} else {
					// The help promises workerUrn is null in --json when the server cannot return it: the key is
					// present, and null.
					var items []map[string]any
					if len(mode.args) == 0 {
						if uerr := json.Unmarshal([]byte(out), &items); uerr != nil {
							t.Fatalf("--json drain is not an array of rows: %v\n%s", uerr, out)
						}
					} else {
						var page struct {
							Items []map[string]any `json:"items"`
						}
						if uerr := json.Unmarshal([]byte(out), &page); uerr != nil {
							t.Fatalf("--json page is not one document: %v\n%s", uerr, out)
						}
						items = page.Items
					}
					if len(items) != 1 || items[0]["workerName"] != "Jonas" {
						t.Fatalf("the worker row is still shown: %v", items)
					}
					if v, ok := items[0]["workerUrn"]; !ok || v != nil {
						t.Errorf("workerUrn is present and null in --json: %v (present %v)", v, ok)
					}
				}
				if strings.Contains(errOut, "hadron-server#") || strings.Contains(out, "note:") {
					t.Errorf("no tracker id on stderr and nothing of the note on stdout: stderr %q stdout %q", errOut, out)
				}
				seen := calls()
				var asked, askedNoUrn string
				for _, c := range seen {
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
			})
		}
	}
}

// amalit-cli#4286: a null host entry is named in the field-less path too, since it is the same
// conversion.
func TestHostWorkersNullHostEntryWithoutWorkerUrn(t *testing.T) {
	row := withoutWorkerUrn(t, workerRow("w1", "Jonas", "", []string{"null", placedHost("h1", true, "2026-12-21T01:00:00Z", "")}, 2, false, []string{"null", regHost("h2", true, "2026-12-21T01:00:00Z", "")}, 2, false))
	server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {workerUrnRejected}, "HostWorkerViewNoUrn": {workersPageBody([]string{row}, 1, false)}, "TeamAppIdentity": {workersLabel}})
	out, err := hostWorkersRun(t, server)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"placed: 2 (1 null entry skipped)", "lists the worker, no placement: 2 (1 null entry skipped)"} {
		if !strings.Contains(out, want) {
			t.Errorf("text must contain %q:\n%s", want, out)
		}
	}
}

type fakePlaced struct{}

func (fakePlaced) GetHostId() string       { return "h" }
func (fakePlaced) GetLabel() string        { return "l" }
func (fakePlaced) GetWorkdir() string      { return "/w" }
func (fakePlaced) GetFamily() string       { return "f" }
func (fakePlaced) GetLive() bool           { return true }
func (fakePlaced) GetRefreshedAt() *string { r := "r"; return &r }
func (fakePlaced) GetLostAt() *string      { l := "lost"; return &l }

type fakeRegistered struct{ fakePlaced }

func (fakeRegistered) GetRefreshedAt() string { return "r" }

func TestHostWorkerConversionsCopyEveryField(t *testing.T) {
	r, l := "r", "lost"
	if got, want := placedDTO(fakePlaced{}), (hostWorkerPlacedDTO{HostID: "h", Label: "l", Workdir: "/w", Family: "f", Live: true, RefreshedAt: &r, LostAt: &l}); !reflect.DeepEqual(got, want) {
		t.Errorf("placedDTO = %+v, want %+v", got, want)
	}
	if got, want := registeredDTO(fakeRegistered{}), (hostWorkerRegisteredDTO{HostID: "h", Label: "l", Family: "f", Live: true, RefreshedAt: "r", LostAt: &l}); !reflect.DeepEqual(got, want) {
		t.Errorf("registeredDTO = %+v, want %+v", got, want)
	}
	// Null entries are counted and skipped, in order; the result is never nil.
	a, b := &fakePlaced{}, &fakePlaced{}
	out, nulls := mapHosts([]*fakePlaced{a, nil, b, nil}, placedDTO)
	if len(out) != 2 || nulls != 2 {
		t.Errorf("mapHosts = %d rows, %d nulls", len(out), nulls)
	}
	if out, nulls := mapHosts[fakePlaced, hostWorkerPlacedDTO](nil, placedDTO); out == nil || nulls != 0 {
		t.Errorf("an empty list maps to an empty, non-nil slice: %v %d", out, nulls)
	}
}

// amalit-cli#4286: the dead end (hasMore with no rows served) is in the help, and its exit status stays 0.
func TestHostWorkersHelpNamesTheDeadEnd(t *testing.T) {
	cmd := newCmdTeamHostWorkers(cmdutil.NewFactory())
	help := strings.Join(strings.Fields(cmd.Long), " ") // the help wraps lines
	for _, want := range []string{"more exist but none is served", "no offset to continue from", "exit status stays 0"} {
		if !strings.Contains(help, want) {
			t.Errorf("help must say %q:\n%s", want, cmd.Long)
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
			if got := strings.Join(opNames(calls()), ","); got != "HostWorkerView" {
				t.Errorf("no retry: requests = %s", got)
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

// The no-URN note is written before the data and its write error is returned, on both call sites (the
// drain and the single page): with stderr broken on a server without workerUrn, the text-mode command
// fails with a non-empty error and writes no rows, instead of ignoring the error; --json writes no
// note, so it is unaffected (amalit-cli#4286, the note's write error is not swallowed).
func TestHostWorkersNoUrnNoteWriteErrorFailsTheCommand(t *testing.T) {
	row := withoutWorkerUrn(t, workerRow("w1", "Jonas", "", nil, 0, false, nil, 0, false))
	broken := func(f *cmdutil.Factory) { f.IOStreams.ErrOut = brokenWriter{} }
	for _, mode := range []struct {
		name string
		args []string
	}{{"drain", nil}, {"single page", []string{"--limit", "1"}}} {
		for _, format := range []struct {
			name    string
			args    []string
			wantErr bool
		}{{"text", nil, true}, {"json", []string{"--json"}, false}} {
			t.Run(mode.name+" "+format.name, func(t *testing.T) {
				server, _ := hostListPageFake(t, map[string][]string{
					"HostWorkerView":      {workerUrnRejected},
					"HostWorkerViewNoUrn": {workersPageBody([]string{row}, 1, false)},
					"TeamAppIdentity":     {workersLabel},
				})
				out, _, err := hostWorkersRunWith(t, server, broken, append(append([]string{}, mode.args...), format.args...)...)
				if (err != nil) != format.wantErr {
					t.Fatalf("err = %v, want an error: %v", err, format.wantErr)
				}
				if format.wantErr && strings.TrimSpace(out) != "" {
					t.Errorf("a failed note writes no rows:\n%s", out)
				}
				if !format.wantErr && !strings.Contains(out, `"workerName": "Jonas"`) && !strings.Contains(out, `"workerName":"Jonas"`) {
					t.Errorf("--json still writes the row:\n%s", out)
				}
			})
		}
	}
}
