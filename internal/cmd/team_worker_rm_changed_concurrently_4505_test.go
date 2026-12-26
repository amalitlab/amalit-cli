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

const changedCode = "WORKER_CHANGED_CONCURRENTLY"

// changedFacts are the claims both texts carry about this code.
var changedFacts = []string{
	"nothing was deleted",
	"the cause is not named",
	"a retry is safe and re-checks everything",
	"may succeed or be refused",
	"WORKER_IN_USE",
	"FORBIDDEN",
}

// changedParagraph is the text of the changed-concurrently paragraph: from its opening phrase to the marker that ends it.
// Anchoring on the opening phrase (not the first mention of the code) keeps a mention elsewhere from moving the start.
func changedParagraph(t *testing.T, text, open, end string) string {
	t.Helper()
	i := strings.Index(text, open)
	if i < 0 {
		t.Fatalf("the text must open the paragraph on %q", open)
	}
	j := strings.Index(text[i:], end)
	if j < 0 {
		t.Fatalf("the paragraph on %s must end before %q", changedCode, end)
	}
	return text[i : i+j]
}

// between is the text from the marker open to the marker end after it; a missing marker fails the test instead of panicking
// or running to the end of the text.
func between(t *testing.T, text, open, end string) string {
	t.Helper()
	i := strings.Index(text, open)
	if i < 0 {
		t.Fatalf("marker %q is missing", open)
	}
	j := strings.Index(text[i:], end)
	if j < 0 {
		t.Fatalf("marker %q is missing after %q", end, open)
	}
	return text[i : i+j]
}

func TestWorkerRmChangedConcurrentlyIsExit5WithServerCode4505(t *testing.T) {
	refusal := fmt.Sprintf(`{"errors":[{"message":"changed while judging","extensions":{"code":%q,"retryable":true}}]}`, changedCode)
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
	if e := json.Unmarshal([]byte(out.String()), &env); e != nil || env.Error["serverCode"] != changedCode {
		t.Fatalf("envelope must carry serverCode %s: %v %v\n%q", changedCode, e, env.Error, out.String())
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
	// rmCensusHelp2959 returns the help with its whitespace flattened, so a phrase split across lines still matches.
	para := changedParagraph(t, help, changedCode+" (also exit 5)", "A refusal from an older server")
	for _, want := range append([]string{"exit 5"}, changedFacts...) {
		if !strings.Contains(para, want) {
			t.Errorf("worker rm --help must say %q about %s: %s", want, changedCode, para)
		}
	}
	if strings.Contains(strings.ToLower(para), "retire") {
		t.Errorf("this code is never a reason to retire; the help must not offer it: %s", para)
	}
	// deleteWorkerPreview never returns it: the --dry-run text does not list it.
	dry := between(t, help, "--dry-run (deleteWorkerPreview)", "The preview's --json is")
	if strings.Contains(dry, changedCode) {
		t.Errorf("the --dry-run text must not list %s: %s", changedCode, dry)
	}
}

func TestAgenticUsageNamesChangedConcurrently4505(t *testing.T) {
	contract := flat(string(readContract(t)))
	para := changedParagraph(t, contract, "`"+changedCode+"` (exit 5)", "Before removing one")
	for _, want := range changedFacts {
		if !strings.Contains(para, want) {
			t.Errorf("agentic-usage must say %q about %s: %s", want, changedCode, para)
		}
	}
	if strings.Contains(strings.ToLower(para), "retire") {
		t.Errorf("agentic-usage must not offer retiring for %s: %s", changedCode, para)
	}
	// The preview's refusal list (the --dry-run entry) does not carry it either.
	if dry := between(t, contract, "`worker rm --dry-run`", "write-free: one claim event"); strings.Contains(dry, changedCode) {
		t.Errorf("the --dry-run entry must not list %s: %s", changedCode, dry)
	}
}
