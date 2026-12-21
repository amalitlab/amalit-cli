package cmd

// cli#4129: `amalit node update-batch` sends the authoring claim as one
// authoredWith for the whole batch, a dry run's included, built as the single
// writes build it; its help carries the fault warning and the dry-run advice.

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

func batch4129(extra ...string) []string {
	return append([]string{"node", "update-batch", ref4068a, ref4068b, "--type", "info", "--reason", "r"}, extra...)
}

func batchServer4129(t *testing.T, dryRun bool) *httptest.Server {
	status := "UPDATED"
	rest := `"reason":null,"revision":2`
	if dryRun {
		status, rest = "WOULD_UPDATE", ""
	}
	return fakeGraphQL(t, map[string]string{"UpdateNodes": results4068(dryRun,
		row4068(ref4068a, status, rest), row4068(ref4068b, status, rest))})
}

// One claim per call, not one per node, and a dry run carries it too: the
// server judges the claim once, before any node is read.
func TestNodeUpdateBatchSendsOneClaim4129(t *testing.T) {
	for _, c := range []struct {
		name, want string
		dryRun     bool
		flags      []string
	}{
		{"a named task", taskPair3749, false, named3749},
		{"none with a reason", `{"reason":"no task covers \"this\" <yet>","task":"none"}`, false, none3749},
		{"a dry run", taskPair3749, true, append([]string{"--dry-run"}, named3749...)},
		{"a dry run with none", `{"reason":"no task covers \"this\" <yet>","task":"none"}`, true, append([]string{"--dry-run"}, none3749...)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := drive3749(t, batchServer4129(t, c.dryRun), "", append(batch4129(), c.flags...)...)
			if r.code != 0 {
				t.Fatalf("exit %d: %s%s", r.code, r.out, r.errOut)
			}
			if got := r.claims["UpdateNodes"]; len(got) != 1 || got[0] != c.want {
				t.Errorf("claims = %v, want one %s", got, c.want)
			}
		})
	}
}

// With no flag and no default the batch sends no claim at all: the field is
// omitted, never null (omitted preserves, null clears).
func TestNodeUpdateBatchNoClaimOmitsTheField4129(t *testing.T) {
	gql, captured := captureGraphQL(t, map[string]string{"UpdateNodes": results4068(false, row4068(ref4068a, "UPDATED", `"reason":null,"revision":2`))})
	if _, err := run4068(t, gql.URL, ref4068a, "--type", "info", "--reason", "r"); err != nil {
		t.Fatal(err)
	}
	if v, present := input4068(t, captured)["authoredWith"]; present {
		t.Errorf("authoredWith = %#v, want it absent", v)
	}
}

// A half claim is refused before any request, as on every single write.
func TestNodeUpdateBatchHalfClaimBeforeAnyRequest4129(t *testing.T) {
	for _, flags := range [][]string{
		{"--authored-with", "task1"},
		{"--authored-revision", "9"},
		{"--authored-reason", "why"},
		{"--authored-with", "none", "--authored-revision", "3"},
	} {
		r := local3749(t, noRequests3749(t), append(batch4129(), flags...)...)
		if r.code != exitcode.Usage {
			t.Errorf("%v: exit %d, want %d: %s", flags, r.code, exitcode.Usage, r.errOut)
		}
	}
}

// The server refuses the whole call for its claim (a dry run too): the text
// says what to pass, and does not claim that some nodes were changed.
func TestNodeUpdateBatchClaimRefusal4129(t *testing.T) {
	srv := refusing4068(t, 200, `{"errors":[{"message":"This deployment refuses a write that names no task.","path":["updateNodes"],"extensions":{"code":"TASK_USED_REQUIRED"}}],"data":null}`)
	r := local3749(t, srv.URL, batch4129()...)
	if r.code != exitcode.TaskUsedRequired {
		t.Errorf("exit %d, want %d", r.code, exitcode.TaskUsedRequired)
	}
	if !strings.Contains(r.errOut, "TASK_USED_REQUIRED") || !strings.Contains(r.errOut, "--authored-with") {
		t.Errorf("refusal does not say what to pass: %q", r.errOut)
	}
	if strings.Contains(r.errOut, "some nodes may already have been changed") {
		t.Errorf("a refusal of the whole call wrote nothing: %q", r.errOut)
	}
}

// The help: the claim flags, the fault warning as its own note apart from the
// per-node refusal, and the dry-run advice.
func TestNodeUpdateBatchHelp4129(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "update-batch", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := out.String()
	for _, want := range []string{"--authored-with", "--authored-revision", "--authored-reason", "amalit task use"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
	paras := strings.Split(help, "\n\n")
	var fault, refusal string
	for _, p := range paras {
		flat := strings.Join(strings.Fields(p), " ")
		if strings.Contains(flat, "fault") {
			fault = flat
		}
		if strings.Contains(flat, "one node can be refused while the others are changed") {
			refusal = flat
		}
	}
	if fault == "" || refusal == "" {
		t.Fatalf("help lacks the fault note (%q) or the refusal note (%q)", fault, refusal)
	}
	if fault == refusal {
		t.Errorf("the fault warning shares a paragraph with the per-node refusal: %q", fault)
	}
	for _, want := range []string{"stay written", "does not list them", "--dry-run"} {
		if !strings.Contains(fault, want) {
			t.Errorf("fault note lacks %q: %q", want, fault)
		}
	}
}
