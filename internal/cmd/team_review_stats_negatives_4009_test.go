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
	return runTeamTask(t, map[string]string{
		"TeamReviewQualityReport":      answer,
		"TeamReviewQualityReportBasic": reviewStatsOlder4009,
		"TeamAppIdentity":              teamAppIdentityJSON,
	}, append([]string{"team", "review-stats", "--month", "2026-10"}, extra...)...)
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
	found := false
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) == 15 && f[2] == "yes" {
			found = strings.Join(f[10:], " ") == "3 — — 1 0.33"
		}
	}
	if !found {
		t.Errorf("unknown counts must print —, never 0:\n%s", out)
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

// Only that refusal, alone, falls back: any other answer surfaces.
func TestReviewStatsOtherRefusalsSurface4009(t *testing.T) {
	for name, c := range map[string]struct {
		errs string
		exit int
	}{
		"not a reader":       {`{"message":"x","extensions":{"code":"APP_NOT_FOUND"}}`, exitcode.NotFound},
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
	for name, text := range map[string]string{"help": help, "agentic-usage": usage} {
		for _, want := range []string{"negativeReviews", "withdrawnNegativeReviews"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not name %s", name, want)
			}
		}
	}
}
