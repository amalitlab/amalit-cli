package team

// amalit-cli#3959: `team host workers`, a read-only view of which host runs which worker, over the
// server's hostWorkerView (hadron-server#6367, workerUrn #7227). The pins are the issue's acceptance:
//
//   - Rows, totals and truncation flags are shown as returned; a cut list says so in text.
//   - Placed hosts and "lists the worker, no placement" hosts are told apart, and the second is never
//     called "unplaced".
//   - live / lostAt / refreshedAt: live, lost (with its time), window passed with no stamp, and a placed
//     host that never registered are four different texts.
//   - workerUrn is printed exactly as returned, nothing for null; --json carries it (null as null).
//   - The default drains 20 at a time (bare array); --limit/--offset read ONE page (envelope).
//   - FORBIDDEN is the server's refusal (exit 8); a server without the read gets one plain line.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func hostWorkersRun(t *testing.T, server string, args ...string) (string, error) {
	t.Helper()
	out, _, err := hostWorkersRunBoth(t, server, args...)
	return out, err
}

// hostWorkersRunBoth is hostWorkersRun that also returns stderr.
func hostWorkersRunBoth(t *testing.T, server string, args ...string) (string, string, error) {
	t.Helper()
	return hostWorkersRunWith(t, server, nil, args...)
}

// hostWorkersRunWith lets a test change the factory (for example break a stream) before the run.
func hostWorkersRunWith(t *testing.T, server string, tweak func(*cmdutil.Factory), args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "amalit"), 0o700); err != nil {
		t.Fatalf("the test config dir: %v", err)
	}
	f := cmdutil.NewFactory()
	f.ServerFlag = server
	f.AppFlag = "hrn:app:acme.com:ops"
	io, out, errOut := output.Test()
	f.IOStreams = io
	if tweak != nil {
		tweak(f)
	}
	root := &cobra.Command{Use: "host", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&f.JSON, "json", false, "")
	root.AddCommand(newCmdTeamHostWorkers(f))
	root.SetArgs(append([]string{"workers"}, args...))
	err := root.Execute()
	return out.String(), errOut.String(), err
}

func workersPageBody(items []string, total int, hasMore bool) string {
	return fmt.Sprintf(`{"data":{"hostWorkerView":{"items":[%s],"total":%d,"hasMore":%t}}}`, strings.Join(items, ","), total, hasMore)
}

// workerRow builds one row; placed and registered are pre-rendered host objects.
func workerRow(id, name, urn string, placed []string, placedTotal int, placedCut bool, reg []string, regTotal int, regCut bool) string {
	u := "null"
	if urn != "" {
		u = fmt.Sprintf("%q", urn)
	}
	return fmt.Sprintf(`{"workerId":%q,"workerName":%q,"workerUrn":%s,"placedHosts":[%s],"placedHostsTotal":%d,"placedHostsTruncated":%t,"registeredOnly":[%s],"registeredOnlyTotal":%d,"registeredOnlyTruncated":%t}`,
		id, name, u, strings.Join(placed, ","), placedTotal, placedCut, strings.Join(reg, ","), regTotal, regCut)
}

func placedHost(id string, live bool, refreshed, lost string) string {
	r, l := "null", "null"
	if refreshed != "" {
		r = fmt.Sprintf("%q", refreshed)
	}
	if lost != "" {
		l = fmt.Sprintf("%q", lost)
	}
	return fmt.Sprintf(`{"hostId":%q,"label":"%s label","workdir":"/w/%s","family":"claude","live":%t,"refreshedAt":%s,"lostAt":%s}`, id, id, id, live, r, l)
}

func regHost(id string, live bool, refreshed, lost string) string {
	l := "null"
	if lost != "" {
		l = fmt.Sprintf("%q", lost)
	}
	return fmt.Sprintf(`{"hostId":%q,"label":"%s label","family":"glm","live":%t,"refreshedAt":%q,"lostAt":%s}`, id, id, live, refreshed, l)
}

// tableCell returns the cell under column of the table row whose first cell is exactly host. Tables
// are space-padded, so a column runs from its header's start to the next header's start; the row is
// found by its first cell, never by a prefix match (a host "h-1" is not "h-10").
//
// Assumptions, checked or documented rather than silent: the column name is ONE word (a name with a
// space is refused), it is matched as a whole header word, and offsets are bytes, so the cells of the
// table under test must be ASCII (the fixtures are; a wide rune would shift every later column).
func tableCell(t *testing.T, out, host, column string) string {
	t.Helper()
	if strings.ContainsAny(column, " \t") {
		t.Fatalf("tableCell reads single-word headers; %q has a space", column)
	}
	word := regexp.MustCompile(`\S+`)
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, "HOST") {
			continue
		}
		heads := word.FindAllStringIndex(l, -1)
		start, end := -1, len(l)
		for _, h := range heads {
			if l[h[0]:h[1]] == column {
				start = h[0]
				break
			}
		}
		if start < 0 {
			continue
		}
		for _, h := range heads {
			if h[0] > start && h[0] < end {
				end = h[0]
			}
		}
		for _, r := range lines[i+1:] {
			if r == "" || strings.HasPrefix(r, "HOST") {
				break // the end of this table
			}
			if !strings.HasPrefix(r, host) || (len(r) > len(host) && r[len(host)] != ' ') {
				continue
			}
			if len(r) < start {
				return ""
			}
			if end > len(r) {
				end = len(r)
			}
			return strings.TrimSpace(r[start:end])
		}
	}
	t.Fatalf("no row for host %q under %q in:\n%s", host, column, out)
	return ""
}

func workersCalls(cs []hostListCall) []hostListCall {
	out := []hostListCall{}
	for _, c := range cs {
		if c.op == "HostWorkerView" {
			out = append(out, c)
		}
	}
	return out
}

const workersLabel = hostListLabelBody

func TestHostWorkersTextTellsTheStatesApart(t *testing.T) {
	row := workerRow("w1", "Jonas", "hrn:worker:acme.com:ops:jonas",
		[]string{
			placedHost("h-live", true, "2026-12-21T01:00:00Z", ""),
			placedHost("h-lost", false, "2026-12-20T01:00:00Z", "2026-12-20T05:00:00Z"),
			placedHost("h-window", false, "2026-12-20T02:00:00Z", ""),
			placedHost("h-never", false, "", ""),
		}, 4, false,
		[]string{regHost("h-reg", false, "2026-12-19T00:00:00Z", "")}, 1, false)
	server, _ := hostListPageFake(t, map[string][]string{
		"HostWorkerView":  {workersPageBody([]string{row}, 1, false)},
		"TeamAppIdentity": {workersLabel},
	})
	out, err := hostWorkersRun(t, server)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"worker: Jonas  hrn:worker:acme.com:ops:jonas",
		"placed: 4",
		"lists the worker, no placement: 1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text must contain %q:\n%s", want, out)
		}
	}
	// Each host with ITS state: "live" is also a substring of "not live", so a bare Contains would pass
	// a table that printed every host as not live. The STATE cell of the host's own row is compared.
	for host, want := range map[string]string{
		"h-live":   "live",
		"h-lost":   "lost 2026-12-20T05:00:00Z",
		"h-window": "not live, window passed, no lost time",
		"h-never":  "not live, never registered",
		"h-reg":    "not live, window passed, no lost time",
	} {
		if got := tableCell(t, out, host, "STATE"); got != want {
			t.Errorf("host %s: STATE cell = %q, want %q", host, got, want)
		}
	}
	if strings.Contains(strings.ToLower(out), "unplaced") {
		t.Errorf("the second list is never called unplaced:\n%s", out)
	}
	// The no-placement table carries no WORKDIR column; the placed one does.
	i := strings.Index(out, "lists the worker, no placement")
	if strings.Contains(out[i:], "WORKDIR") || !strings.Contains(out[:i], "WORKDIR") {
		t.Errorf("only the placed table has a WORKDIR column:\n%s", out)
	}
}

func TestHostWorkersNullURNPrintsNothingAndJSONCarriesNull(t *testing.T) {
	row := workerRow("w2", "Ada", "", nil, 0, false, nil, 0, false)
	for _, asJSON := range []bool{false, true} {
		server, _ := hostListPageFake(t, map[string][]string{
			"HostWorkerView":  {workersPageBody([]string{row}, 1, false)},
			"TeamAppIdentity": {workersLabel},
		})
		args := []string{}
		if asJSON {
			args = append(args, "--json")
		}
		out, err := hostWorkersRun(t, server, args...)
		if err != nil {
			t.Fatal(err)
		}
		if asJSON {
			var rows []map[string]any
			if e := json.Unmarshal([]byte(out), &rows); e != nil {
				t.Fatalf("%v\n%s", e, out)
			}
			if v, ok := rows[0]["workerUrn"]; !ok || v != nil {
				t.Errorf("workerUrn must be present as null: %s", out)
			}
			if rows[0]["placedHosts"] == nil || rows[0]["registeredOnly"] == nil {
				t.Errorf("empty host lists render as [], not null: %s", out)
			}
		} else if !strings.Contains(out, "worker: Ada\n") {
			t.Errorf("a null URN prints nothing after the name:\n%s", out)
		}
	}
}

func TestHostWorkersCutListSaysSoWithRealTotal(t *testing.T) {
	row := workerRow("w3", "Big", "", []string{placedHost("h1", true, "2026-12-21T01:00:00Z", "")}, 73, true,
		[]string{regHost("h2", true, "2026-12-21T01:00:00Z", "")}, 51, true)
	server, _ := hostListPageFake(t, map[string][]string{
		"HostWorkerView": {workersPageBody([]string{row}, 1, false)}, "TeamAppIdentity": {workersLabel},
	})
	out, err := hostWorkersRun(t, server)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"placed: 1 of 73 shown (list cut by the server)", "lists the worker, no placement: 1 of 51 shown (list cut by the server)"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q:\n%s", want, out)
		}
	}
}

func TestHostWorkersDefaultDrainsByTwentyBareArray(t *testing.T) {
	a := workerRow("w1", "A", "", nil, 0, false, nil, 0, false)
	b := workerRow("w2", "B", "", nil, 0, false, nil, 0, false)
	server, calls := hostListPageFake(t, map[string][]string{
		"HostWorkerView": {workersPageBody([]string{a}, 2, true), workersPageBody([]string{b}, 2, false)},
	})
	out, err := hostWorkersRun(t, server, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []hostWorkerRowDTO
	if e := json.Unmarshal([]byte(out), &rows); e != nil || len(rows) != 2 {
		t.Fatalf("default --json is the bare array of both rows: %v\n%s", e, out)
	}
	cs := workersCalls(calls())
	if len(cs) != 2 || string(cs[0].vars["limit"]) != "20" || string(cs[0].vars["offset"]) != "0" || string(cs[1].vars["offset"]) != "1" {
		t.Errorf("the drain pages by 20 from offset 0, then past what it got: %+v", cs)
	}
}

func TestHostWorkersSinglePageEnvelopeAndContinueHint(t *testing.T) {
	a := workerRow("w1", "A", "", nil, 0, false, nil, 0, false)
	server, calls := hostListPageFake(t, map[string][]string{
		"HostWorkerView": {workersPageBody([]string{a}, 5, true)},
	})
	out, err := hostWorkersRun(t, server, "--json", "--limit", "1", "--offset", "2")
	if err != nil {
		t.Fatal(err)
	}
	var page hostWorkerPageDTO
	if e := json.Unmarshal([]byte(out), &page); e != nil {
		t.Fatalf("%v\n%s", e, out)
	}
	if page.Total != 5 || !page.HasMore || page.Offset != 2 || page.Limit != 1 || page.Served != 1 || page.NextOffset == nil || *page.NextOffset != 3 {
		t.Errorf("envelope: %+v", page)
	}
	if cs := workersCalls(calls()); len(cs) != 1 || string(cs[0].vars["limit"]) != "1" {
		t.Errorf("one call carrying the limit as given: %+v", cs)
	}

	server, _ = hostListPageFake(t, map[string][]string{
		"HostWorkerView": {workersPageBody([]string{a}, 5, true)}, "TeamAppIdentity": {workersLabel},
	})
	out, err = hostWorkersRun(t, server, "--limit", "1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "page: 1 of 5 from offset 0") || !strings.Contains(out, "continue: amalit team host workers") || !strings.Contains(out, "--limit 1 --offset 1") {
		t.Errorf("a one-page text says so and continues:\n%s", out)
	}
}

func TestHostWorkersCountOnlyPageNamesTheTotal(t *testing.T) {
	server, _ := hostListPageFake(t, map[string][]string{
		"HostWorkerView": {workersPageBody(nil, 7, true)}, "TeamAppIdentity": {workersLabel},
	})
	out, err := hostWorkersRun(t, server, "--limit", "0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no workers on this page (total 7)") {
		t.Errorf("an empty page names the total:\n%s", out)
	}
}

func TestHostWorkersForbiddenIsTheServersRefusal(t *testing.T) {
	refusal := `{"data":null,"errors":[{"message":"host:operate was revoked for this key","path":["hostWorkerView"],"extensions":{"code":"FORBIDDEN"}}]}`
	server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {refusal}, "TeamAppIdentity": {workersLabel}})
	out, err := hostWorkersRun(t, server)
	if err == nil {
		t.Fatalf("a refusal must fail:\n%s", out)
	}
	if code := exitcode.FromError(err); code != exitcode.Forbidden {
		t.Errorf("exit %d, want %d (%v)", code, exitcode.Forbidden, err)
	}
	if !strings.Contains(err.Error(), "host:operate was revoked for this key") {
		t.Errorf("the server's sentence must reach the caller: %v", err)
	}
}

func TestHostWorkersOlderServerSaysNotAvailable(t *testing.T) {
	missing := `{"errors":[{"message":"Cannot query field \"hostWorkerView\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	for _, args := range [][]string{{}, {"--limit", "5"}} {
		server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {missing}, "TeamAppIdentity": {workersLabel}})
		_, err := hostWorkersRun(t, server, args...)
		if err == nil || !strings.Contains(err.Error(), "is not available on it") || exitcode.FromError(err) != exitcode.Error {
			t.Errorf("%v: want the plain not-available line, exit %d, got %v", args, exitcode.Error, err)
		}
	}
}

func TestHostWorkersNegativePagingIsRefused(t *testing.T) {
	_, err := hostWorkersRun(t, "http://127.0.0.1:1", "--limit", "-1")
	if err == nil || exitcode.FromError(err) != exitcode.Usage {
		t.Errorf("a negative --limit is a usage error: %v", err)
	}
}

// An empty reply (no hostWorkerView in data) is a contract fault, refused by name, never a panic.
func TestHostWorkersEmptyReplyIsRefusedNotPanic(t *testing.T) {
	for _, args := range [][]string{{}, {"--limit", "5"}} {
		server, _ := hostListPageFake(t, map[string][]string{"HostWorkerView": {`{"data":{}}`}, "TeamAppIdentity": {workersLabel}})
		_, err := hostWorkersRun(t, server, args...)
		if err == nil || !strings.Contains(err.Error(), "server returned no host worker view") {
			t.Errorf("%v: want the named refusal, got %v", args, err)
		}
	}
}
