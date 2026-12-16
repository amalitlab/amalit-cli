package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#4009: negativeReviews and withdrawnNegativeReviews (hadron-server#6818).
// Every review is exactly one of approving, negative or withdrawn.

// reviewStatsOlder4009 is the same report from a server without the two fields.
var reviewStatsOlder4009 = strings.NewReplacer(
	`"negativeReviews":1,`, "", `"negativeReviews":0,`, "",
	`"withdrawnNegativeReviews":1,`, "", `"withdrawnNegativeReviews":0,`, "",
).Replace(reviewStatsReport2190)

const (
	noNegative4009  = `{"message":"Cannot query field \"negativeReviews\" on type \"ReviewQualityRow\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
	noWithdrawn4009 = `{"message":"Cannot query field \"withdrawnNegativeReviews\" on type \"ReviewQualityRow\". Did you mean \"reviews\"?","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
)

func reviewStats4009(t *testing.T, answer string, extra ...string) (*[]attnCall, string, error) {
	t.Helper()
	return reviewStatsReads4009(t, answer, reviewStatsOlder4009, extra...)
}

// reviewStatsReads4009 answers the full read and the reduced one.
func reviewStatsReads4009(t *testing.T, full, reduced string, extra ...string) (*[]attnCall, string, error) {
	t.Helper()
	return runTeamTask(t, map[string]string{
		"TeamReviewQualityReport":      full,
		"TeamReviewQualityReportBasic": reduced,
		"TeamAppIdentity":              teamAppIdentityJSON,
	}, append([]string{"team", "review-stats", "--month", "2026-10"}, extra...)...)
}

// tableCell4033 reads the cell of row under the header name, by position, so an
// empty cell elsewhere in the row moves nothing.
func tableCell4033(t *testing.T, header, row, name string) string {
	t.Helper()
	i := strings.Index(header, name)
	if i < 0 {
		t.Fatalf("no column %q in %q", name, header)
	}
	// The table pads by character, and — is one character of several bytes.
	at, cells := len([]rune(header[:i])), []rune(row)
	if at >= len(cells) {
		return ""
	}
	cell, _, _ := strings.Cut(string(cells[at:]), "  ")
	return strings.TrimSpace(cell)
}

func TestReviewStatsNegativesShown4009(t *testing.T) {
	calls, out, err := reviewStats4009(t, reviewStatsReport2190)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(strings.Fields(out), " "), "APPROVING NEGATIVE WITHDRAWN DEFECTS MISSED") {
		t.Errorf("the two columns follow APPROVING:\n%s", out)
	}
	if n := len(callsFor(calls, "TeamReviewQualityReportBasic")); n != 0 {
		t.Errorf("a server with the fields got %d fallback reads", n)
	}
	_, out, err = reviewStats4009(t, reviewStatsReport2190, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct{ Rows []map[string]any }
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	for i, want := range [][2]float64{{1, 0}, {1, 0}, {0, 1}} {
		if d.Rows[i]["negativeReviews"] != want[0] || d.Rows[i]["withdrawnNegativeReviews"] != want[1] {
			t.Errorf("row %d: %v, want negative, withdrawn %v", i, d.Rows[i], want)
		}
	}
}

// An older server refuses the query for the two fields. The report still
// prints: the counts are unknown (null, —), never 0.
func TestReviewStatsOlderServer4009(t *testing.T) {
	refusal := `{"errors":[` + noNegative4009 + `,` + noWithdrawn4009 + `]}`
	calls, out, err := reviewStats4009(t, refusal)
	if err != nil {
		t.Fatal(err)
	}
	basic := callsFor(calls, "TeamReviewQualityReportBasic")
	if len(basic) != 1 || basic[0].Vars["month"] != "2026-10" || basic[0].Vars["appRef"] != "capp100000000000000000000" {
		t.Fatalf("fallback read: %+v", basic)
	}
	_, table, ok := strings.Cut(out, "FAMILY ")
	if !ok {
		t.Fatalf("no table:\n%s", out)
	}
	lines := strings.Split(strings.TrimRight("FAMILY "+table, "\n"), "\n")
	if len(lines) < 4 {
		t.Fatalf("want a header and three rows:\n%s", out)
	}
	header, reported := lines[0], 0
	for _, l := range lines[1:4] {
		for _, name := range []string{"NEGATIVE", "WITHDRAWN"} {
			if got := tableCell4033(t, header, l, name); got != "—" {
				t.Errorf("%s = %q: an unknown count must print —, never 0:\n%s", name, got, out)
			}
		}
		if tableCell4033(t, header, l, "REPORTED") != "yes" {
			continue
		}
		reported++
		for name, want := range map[string]string{"APPROVING": "3", "DEFECTS MISSED": "1", "PER APPROVING": "0.33"} {
			if got := tableCell4033(t, header, l, name); got != want {
				t.Errorf("%s = %q, want %q:\n%s", name, got, want, out)
			}
		}
	}
	if reported != 1 {
		t.Errorf("%d rows with REPORTED yes, want 1:\n%s", reported, out)
	}
	_, out, err = reviewStats4009(t, refusal, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct{ Rows []map[string]any }
	if err := json.Unmarshal([]byte(out), &d); err != nil || len(d.Rows) != 3 {
		t.Fatalf("%v %s", err, out)
	}
	for _, row := range d.Rows {
		for _, k := range []string{"negativeReviews", "withdrawnNegativeReviews"} {
			if v, ok := row[k]; !ok || v != nil {
				t.Errorf("%s must be present and null: %v", k, row)
			}
		}
		if row["approvingReviews"] == nil || len(row) != 16 {
			t.Errorf("the other fields stay: %v", row)
		}
	}
}

// A server that lacks only one of the two fields names only that one. It gets
// the reduced read too, so both counts are unknown (cli#4033).
func TestReviewStatsOneFieldMissing4033(t *testing.T) {
	for name, refusal := range map[string]string{"negativeReviews": noNegative4009, "withdrawnNegativeReviews": noWithdrawn4009} {
		t.Run(name, func(t *testing.T) {
			calls, out, err := reviewStats4009(t, `{"errors":[`+refusal+`]}`, "--json")
			if err != nil {
				t.Fatal(err)
			}
			if n := len(callsFor(calls, "TeamReviewQualityReportBasic")); n != 1 {
				t.Errorf("%d reduced reads, want 1", n)
			}
			var d struct{ Rows []map[string]any }
			if err := json.Unmarshal([]byte(out), &d); err != nil || len(d.Rows) != 3 {
				t.Fatalf("%v %s", err, out)
			}
			for _, row := range d.Rows {
				for _, k := range []string{"negativeReviews", "withdrawnNegativeReviews"} {
					if v, ok := row[k]; !ok || v != nil {
						t.Errorf("%s must be present and null: %v", k, row)
					}
				}
			}
		})
	}
}

// The reduced read's own refusal surfaces with its own exit, and nothing is
// printed or read a third time (cli#4033).
func TestReviewStatsReducedReadFails4033(t *testing.T) {
	calls, out, err := reviewStatsReads4009(t, `{"errors":[`+noNegative4009+`,`+noWithdrawn4009+`]}`,
		`{"errors":[{"message":"no such App","extensions":{"code":"APP_NOT_FOUND"}}]}`)
	if err == nil || exitOf(err) != exitcode.NotFound || !strings.Contains(err.Error(), "no such App") {
		t.Errorf("exit %d (%v), want %d and the server's message", exitOf(err), err, exitcode.NotFound)
	}
	if out != "" {
		t.Errorf("a failed read prints no report: %q", out)
	}
	full, reduced := len(callsFor(calls, "TeamReviewQualityReport")), len(callsFor(calls, "TeamReviewQualityReportBasic"))
	if full != 1 || reduced != 1 {
		t.Errorf("%d full and %d reduced reads, want one of each", full, reduced)
	}
}

// A null report, on either read, is an error and never an empty month (cli#4033).
func TestReviewStatsNoReport4033(t *testing.T) {
	const null = `{"data":{"reviewQualityReport":null}}`
	for name, c := range map[string]struct {
		full, reduced string
		reads         int
	}{
		"full read":    {null, reviewStatsOlder4009, 0},
		"reduced read": {`{"errors":[` + noNegative4009 + `,` + noWithdrawn4009 + `]}`, null, 1},
	} {
		t.Run(name, func(t *testing.T) {
			calls, out, err := reviewStatsReads4009(t, c.full, c.reduced, "--json")
			if err == nil || exitOf(err) != exitcode.Error || !strings.Contains(err.Error(), "server returned no review-quality report") {
				t.Errorf("exit %d (%v), want %d and the no-report message", exitOf(err), err, exitcode.Error)
			}
			if out != "" {
				t.Errorf("no report, no output: %q", out)
			}
			if n := len(callsFor(calls, "TeamReviewQualityReportBasic")); n != c.reads {
				t.Errorf("%d reduced reads, want %d", n, c.reads)
			}
		})
	}
}

// Only that refusal, alone, falls back: any other answer surfaces.
func TestReviewStatsOtherRefusalsSurface4009(t *testing.T) {
	for name, c := range map[string]struct {
		errs string
		exit int
	}{
		"not a reader": {`{"message":"x","extensions":{"code":"APP_NOT_FOUND"}}`, exitcode.NotFound},
		// Usage, not Forbidden: mapError checks for a schema mismatch before the
		// general code mapping that handles FORBIDDEN (cli#4033).
		"mixed with another": {noNegative4009 + `,{"message":"x","extensions":{"code":"FORBIDDEN"}}`, exitcode.Usage},
		"another field":      {`{"message":"Cannot query field \"asOf\" on type \"ReviewQualityReport\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`, exitcode.Usage},
	} {
		calls, _, err := reviewStats4009(t, `{"errors":[`+c.errs+`]}`)
		if n := len(callsFor(calls, "TeamReviewQualityReportBasic")); err == nil || n != 0 {
			t.Errorf("%s: err %v, %d fallback reads", name, err, n)
		}
		if exitOf(err) != c.exit {
			t.Errorf("%s: exit %d, want %d (%v)", name, exitOf(err), c.exit, err)
		}
	}
}

func TestReviewStatsNegativesDocumented4009(t *testing.T) {
	_, help, err := runTeamTask(t, map[string]string{}, "team", "review-stats", "--help")
	if err != nil {
		t.Fatal(err)
	}
	_, usage, err := runTeamTask(t, map[string]string{}, "agentic-usage")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ text, want string }{
		"help":          {help, "A server that does not report both gives null for both in --json and — in the table, never 0."},
		"agentic-usage": {usage, "both are null in `--json` and print `—` in the table, never 0, when the server does not report both"},
	} {
		if !strings.Contains(strings.Join(strings.Fields(c.text), " "), c.want) {
			t.Errorf("%s does not say %q", name, c.want)
		}
	}
	for name, text := range map[string]string{"help": help, "agentic-usage": usage} {
		for _, want := range []string{"negativeReviews", "withdrawnNegativeReviews"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not name %s", name, want)
			}
		}
	}
}
