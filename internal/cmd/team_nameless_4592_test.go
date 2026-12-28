package cmd

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4592: nameless workers (amalit-server#8876) and the freed-name rule
// (amalit-server#8884). A nameless worker's displayName is its URN; a retired
// worker's name, and a name given up in a rename, are free for another worker.

const namelessURN4592 = "ama:worker:acme.com:eng-team:iris"

// namelessIris4592 is irisWorkerJSON as the server answers a worker with no
// name: `name` null, `displayName` its URN. The replace is checked, so a
// fixture whose adjacency changes fails loudly instead of testing nothing.
func namelessIris4592(t *testing.T) string {
	t.Helper()
	out := strings.Replace(irisWorkerJSON, `"name":"Iris","displayName":"Iris"`, `"name":null,"displayName":"`+namelessURN4592+`"`, 1)
	if out == irisWorkerJSON {
		t.Fatal("the nameless fixture edit matched nothing: irisWorkerJSON changed shape")
	}
	return out
}

func namelessRenameResponses4592(t *testing.T) map[string]string {
	t.Helper()
	r := responses3920()
	// Whichever read resolves the worker (by URN, id or name) answers nameless.
	one := `{"data":{"worker":` + namelessIris4592(t) + `}}`
	r["GetWorkerInApp"], r["GetWorker"] = one, one
	r["Workers"] = `{"data":{"workers":{"total":1,"items":[` + namelessIris4592(t) + `]}}}`
	r["WorkersRoster"] = r["Workers"]
	r[renameOp3920] = renamedWorker3920("Dara")
	return r
}

// Item 4: the server says a nameless worker "gets its first name here"; the
// CLI must not print its URN as the old name.
func TestWorkerRenameOfANamelessWorkerGetsItsFirstName4592(t *testing.T) {
	calls, out, errOut, err := onTTY3920(t, namelessRenameResponses4592(t), "y\n", renameArgs3920())
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if got := writes1592(calls, renameOp3920); len(got) != 1 || got[0].Vars["name"] != "Dara" {
		t.Fatalf("rename calls = %+v", got)
	}
	both := errOut + out
	for _, want := range []string{"no name yet", "its first name", "Dara"} {
		if !strings.Contains(both, want) {
			t.Errorf("the nameless rename does not say %q:\nstderr: %s\nstdout: %s", want, errOut, out)
		}
	}
	for _, bad := range []string{"renamed worker " + namelessURN4592, "to Dara", "keep the old name", "keeps the old name"} {
		if strings.Contains(both, bad) {
			t.Errorf("the nameless rename names its URN as an old name (%q):\nstderr: %s\nstdout: %s", bad, errOut, out)
		}
	}
}

// --json is unchanged here (item 3 is not built): previousName is what the
// server's displayName was.
func TestWorkerRenameOfANamelessWorkerJSONIsUnchanged4592(t *testing.T) {
	_, run := run1592{response: namelessRenameResponses4592(t)}.exec(t, renameArgs3920("--yes", "--json")...)
	if run.err != nil {
		t.Fatal(run.all())
	}
	var got struct{ ID, Name, PreviousName, Status string }
	if err := json.Unmarshal([]byte(run.out), &got); err != nil {
		t.Fatalf("%v: %q", err, run.out)
	}
	if got.ID != "wkr1" || got.Name != "Dara" || got.PreviousName != namelessURN4592 || got.Status != "renamed" {
		t.Fatalf("json = %s", run.out)
	}
}

// Item 1: the success line of a rename of a named worker states the server's
// rule, not "reserved forever".
func TestWorkerRenameReceiptStatesTheFreedNameRule4592(t *testing.T) {
	_, out, _, err := onTTY3920(t, responses3920(), "y\n", renameArgs3920())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "reserved") {
		t.Errorf("the receipt still says the old name is reserved: %q", out)
	}
	for _, want := range []string{`"Iris" is free for another worker`, "still reaches this worker"} {
		if !strings.Contains(out, want) {
			t.Errorf("the receipt does not say %q: %q", want, out)
		}
	}
}

// Item 2: the router roster names a worker by its name; a nameless worker has
// none to route by, so onboarding refuses before anything is queued.
func TestWorkerOnboardRefusesANamelessWorker4592(t *testing.T) {
	r, args, log, _ := onboardFixture837(t, true)
	worker := strings.Replace(r["GetWorker"], `"name":"Iris","displayName":"Iris"`, `"name":null,"displayName":"`+namelessURN4592+`"`, 1)
	if worker == r["GetWorker"] {
		t.Fatal("the nameless fixture edit matched nothing")
	}
	r["GetWorker"] = worker
	calls, out, err := runTeamTask(t, r, args...)
	if got := exitOf(err); got != exitcode.Usage {
		t.Fatalf("exit %d (err %v, out %s), want %d", got, err, out, exitcode.Usage)
	}
	for _, want := range []string{"no name yet", "worker rename", "nothing queued"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
	for _, c := range *calls {
		if c.Op == "IssueHostOperation" || strings.Contains(c.Op, "Session") || strings.Contains(c.Op, "Cast") {
			t.Errorf("a write was sent before the refusal: %s", c.Op)
		}
	}
	if b, _ := os.ReadFile(log); len(b) != 0 && strings.Contains(string(b), "worktree") {
		t.Errorf("orca was asked to act before the refusal: %s", b)
	}
}

// Item 1: no help text or agent usage still says a name stays reserved forever.
// The rule is amalit-server#8884: a retired worker's name is free again, and
// so is a name given up in a rename.
var staleReservedName4592 = regexp.MustCompile(`(?i)(stays?|remains?|kept|keeps?|bound|binds?)\b[^.\n]{0,60}\breserved\b|reserved forever|reserved for (this|that|its) worker|keep(s)? (its|their) names? reserved|names? stay bound|keep their names|reserved-name|retired workers keep|retirement,? uninstall and a rename never free|bound to them forever|never frees? (it|a name)|NOT free a name|\bstays? bound\b|\bkeeps? its name\b|\bformer name stays`)

func TestNoHelpTextSaysAWorkerNameStaysReserved4592(t *testing.T) {
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		texts := []string{c.Short, c.Long, c.Example}
		c.Flags().VisitAll(func(fl *pflag.Flag) { texts = append(texts, fl.Usage) })
		for _, text := range texts {
			// Only the team group names workers; `org` and `spec` reserve other things.
			if !strings.HasPrefix(c.CommandPath(), "amalit team") {
				continue
			}
			if m := staleReservedName4592.FindString(text); m != "" {
				t.Errorf("`%s` help still says a name stays reserved (%q): amalit-server#8884 frees it", c.CommandPath(), m)
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	for _, line := range strings.Split(agentic.Doc(), "\n") {
		if m := staleReservedName4592.FindString(line); m != "" {
			t.Errorf("agentic-usage still says a name stays reserved (%q): %s", m, strings.TrimSpace(line))
		}
	}
}

// The cast's nameless refusal points at `worker list`, which is complete now:
// a retired worker's name no longer counts as taken.
func TestCastNamelessRemedyPointsAtTheListOfNamesInUse4592(t *testing.T) {
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "worker", "cast", "--role", "cli-engineer", "--app", "acme.com:eng-team"})
	err := root.Execute()
	if exitOf(err) != exitcode.Usage {
		t.Fatalf("a nameless cast must be Usage, got exit %d (err: %v)", exitOf(err), err)
	}
	if strings.Contains(err.Error(), "include-retired") || strings.Contains(err.Error(), "reserved") {
		t.Errorf("the remedy still sends the reader to the retired list or says reserved: %v", err)
	}
	if !strings.Contains(err.Error(), "worker list") || !strings.Contains(err.Error(), "free again") {
		t.Errorf("the remedy must name `worker list` and the freed-name rule: %v", err)
	}
}

// Item 8: a nameless worker's `name` is null and its displayName is its URN,
// so a command that labels a worker must ASK for displayName. A fake server
// answers whatever a fixture holds, so only the operation text can prove it.
func TestWorkerReadsAskForDisplayName4592(t *testing.T) {
	for name, op := range map[string]string{
		"GetWorker": gen.GetWorker_Operation, "GetWorkerInApp": gen.GetWorkerInApp_Operation, "RenameWorker": gen.RenameWorker_Operation,
		"Workers": gen.Workers_Operation, "WorkersRoster": gen.WorkersRoster_Operation,
		"TeamHostSetupWithProfile": gen.TeamHostSetupWithProfile_Operation,
	} {
		if !strings.Contains(op, "displayName") {
			t.Errorf("%s does not select displayName, so a nameless worker would read as no name", name)
		}
	}
}

// replaceOnce is strings.Replace for a fixture edit that must happen: a
// fixture whose adjacency changed fails the test loudly instead of silently
// testing the unedited text (cli#4592 item 8).
func replaceOnce(s, old, repl string) string {
	if strings.Count(s, old) != 1 {
		panic("fixture edit matched " + string(rune('0'+strings.Count(s, old))) + " times, want once: " + old)
	}
	return strings.Replace(s, old, repl, 1)
}

func TestReplaceOnceFailsLoudlyWhenTheAdjacencyChanges4592(t *testing.T) {
	if got := replaceOnce(`{"a":1}`, `"a":1`, `"a":2`); got != `{"a":2}` {
		t.Fatalf("got %s", got)
	}
	for _, text := range []string{`{"b":1}`, `{"a":1,"a":1}`} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("replaceOnce did not fail on %s", text)
				}
			}()
			replaceOnce(text, `"a":1`, `"a":2`)
		}()
	}
}
