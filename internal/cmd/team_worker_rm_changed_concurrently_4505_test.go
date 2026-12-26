package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4505 (amalit-server#8655, #8667): WORKER_CHANGED_CONCURRENTLY is the server's refusal when the worker changed
// while `deleteWorker` was judging it. It ANSWERED and nothing was deleted, so the outcome is known: exit 5, the class
// of WORKER_IN_USE and WORKER_CENSUS_INCOMPLETE, never 7 (which is only for an answer that never arrived). Exit 5 is
// shared, so the --json envelope's serverCode carries the exact code. Only the real delete returns it
// (deleteWorkerPreview never does), so --dry-run neither maps nor documents it. The help and the agent contract say
// what happened (nothing deleted, cause not named), that a retry is safe and re-checks everything, and that it may
// succeed or be refused; they never offer retiring as its remedy (unlike the census code), and the CLI never retries.

const changedConcurrently4505 = "WORKER_CHANGED_CONCURRENTLY"

// changedFacts4505 are the claims both texts carry about this code.
var changedFacts4505 = []string{
	"nothing was deleted",
	"the cause is not named",
	"a retry is safe and re-checks everything",
	"may succeed or be refused",
	"WORKER_IN_USE",
	"FORBIDDEN",
}

// section4505 is the text of the changed-concurrently paragraph: from the code to the marker that ends it.
func section4505(t *testing.T, text, end string) string {
	t.Helper()
	i := strings.Index(text, changedConcurrently4505)
	if i < 0 {
		t.Fatalf("the text must name %s", changedConcurrently4505)
	}
	j := strings.Index(text[i:], end)
	if j < 0 {
		t.Fatalf("the paragraph on %s must end before %q", changedConcurrently4505, end)
	}
	return text[i : i+j]
}

func TestWorkerRmChangedConcurrentlyIsExit5WithServerCode4505(t *testing.T) {
	refusal := fmt.Sprintf(`{"errors":[{"message":"changed while judging","extensions":{"code":%q,"retryable":true}}]}`, changedConcurrently4505)
	var ops []string
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		ops = append(ops, op)
		switch op {
		case "Workers", "WorkersRoster":
			return staffJSON
		case "GetWorkerInApp":
			return `{"data":{"worker":` + irisWorkerJSON + `}}`
		case "DeleteWorker":
			return refusal
		}
		return ""
	})
	f, out := testFactory(t)
	f.JSON = true
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "worker", "rm", "Iris", "--json", "--app", "acme.com:eng-team", "--server", gql.URL, "--yes", "--confirm-no-external-attribution"})
	err := root.Execute()
	if got := exitCodeFor(err); got != exitcode.Conflict {
		t.Fatalf("exit %d want %d (the server answered; nothing was deleted): %v", got, exitcode.Conflict, err)
	}
	renderError(f, err)
	var env struct {
		Error map[string]any `json:"error"`
	}
	if e := json.Unmarshal([]byte(out.String()), &env); e != nil || env.Error["serverCode"] != changedConcurrently4505 {
		t.Fatalf("envelope must carry serverCode %s: %v %v\n%q", changedConcurrently4505, e, env.Error, out.String())
	}
	n := 0
	for _, o := range ops {
		if o == "DeleteWorker" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("DeleteWorker sent %d times (want one, no automatic retry): %v", n, ops)
	}
}

func TestWorkerRmHelpNamesChangedConcurrently4505(t *testing.T) {
	help := rmCensusHelp2959(t)
	para := section4505(t, help, "A refusal from an older server")
	for _, want := range append([]string{"exit 5"}, changedFacts4505...) {
		if !strings.Contains(para, want) {
			t.Errorf("worker rm --help must say %q about %s: %s", want, changedConcurrently4505, para)
		}
	}
	if strings.Contains(strings.ToLower(para), "retire") {
		t.Errorf("this code is never a reason to retire; the help must not offer it: %s", para)
	}
	// deleteWorkerPreview never returns it: the --dry-run text does not list it.
	dry := help[strings.Index(help, "--dry-run (deleteWorkerPreview)"):]
	if k := strings.Index(dry, "A passing --dry-run is not a promise"); k >= 0 {
		dry = dry[:k]
	}
	if strings.Contains(dry, changedConcurrently4505) {
		t.Errorf("the --dry-run text must not list %s: %s", changedConcurrently4505, dry)
	}
}

func TestAgenticUsageNamesChangedConcurrently4505(t *testing.T) {
	contract := flat(string(readContract(t)))
	para := section4505(t, contract, "Before removing one")
	for _, want := range append([]string{"`" + changedConcurrently4505 + "` (exit 5)"}, changedFacts4505...) {
		if !strings.Contains(para+" ", want) && !strings.Contains(contract, want) {
			t.Errorf("agentic-usage must say %q about %s", want, changedConcurrently4505)
		}
	}
	if strings.Contains(strings.ToLower(para), "retire") {
		t.Errorf("agentic-usage must not offer retiring for %s: %s", changedConcurrently4505, para)
	}
	// The preview's refusal list (the --dry-run entry) does not carry it either.
	i := strings.Index(contract, "`worker rm --dry-run`")
	if i < 0 {
		t.Fatal("the --dry-run entry is missing")
	}
	if strings.Contains(contract[i:min(i+1800, len(contract))], changedConcurrently4505) {
		t.Errorf("the --dry-run entry must not list %s", changedConcurrently4505)
	}
}
