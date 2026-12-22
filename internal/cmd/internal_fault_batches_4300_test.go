package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4300, review of #4326 (local P2, blind P2-3, P3): the two worker batches
// treat a sent write that ended in an internal fault as an UNKNOWN outcome (one
// status read, never resent, exit 1 kept); a gateway 5xx stays exit 7 with no
// sentence; and `amalit api` judges the fault by the FIRST error, as its exit
// code does.

func TestTeamWorkerApproveBatchInternalFaultIsUnknownOutcome4300(t *testing.T) {
	team := []approveWorker{{id: "w-ann", name: "Ann", pointer: cptr("w-ann"), revision: 3, state: "NOT_APPROVED", approve: "INTERNAL_SERVER_ERROR", after: "same"}}
	fake, out, err := runApprove(t, team, "--apply", "--json")
	if got := exitCodeFor(err); got != exitcode.Error {
		t.Fatalf("want exit %d kept, got %d (%v)", exitcode.Error, got, err)
	}
	if n := len(fake.ops("ApproveNode")); n != 1 {
		t.Fatalf("a faulted approval was sent %d times", n)
	}
	d := decodeApprove(t, out)
	if len(d.Unknown) != 1 || len(d.Failed) != 0 || d.Unknown[0]["outcome"] != "not-landed" {
		t.Fatalf("an internal fault after a sent approve is unknown, not failed: %s", out)
	}
	// cli#4331: the response was not lost; the cause says what happened.
	reason, _ := d.Unknown[0]["reason"].(string)
	if strings.Contains(reason, "response was lost") || !strings.HasPrefix(reason, "the approval ended in an internal server error; it was not sent again") {
		t.Errorf("an internal fault is not a lost response: %q", reason)
	}
}

func TestBatchCompileInternalFaultIsUnknownOutcome4300(t *testing.T) {
	team := []batchWorker{
		{id: "w-ann", name: "Ann", pointer: cptr("w-ann"), revision: 3, lint: "recompile", compile: "INTERNAL_SERVER_ERROR", after: "landed"},
		{id: "w-cal", name: "Cal", compile: "ok"},
	}
	fake, out, _, err := runBatch(t, team, "--apply", "--json")
	if got := exitCodeFor(err); got != exitcode.Error {
		t.Fatalf("want exit %d (the fault's code, not 7), got %d (%v)", exitcode.Error, got, err)
	}
	ann := 0
	for _, c := range fake.ops("CompileWorkerBootPrompt") {
		if c.Vars["workerRef"] == "w-ann" {
			ann++
		}
	}
	if ann != 1 {
		t.Fatalf("a faulted compile was sent %d times", ann)
	}
	d := decodeBatch(t, out)
	if batchNames(d.Unknown) != "Ann" || d.Unknown[0]["outcome"] != "landed" || len(d.Failed) != 0 {
		t.Fatalf("the read after the fault decides, and the fault is not masked as failed: %s", out)
	}
	if batchNames(d.Compiled) != "Cal" {
		t.Fatalf("the batch must continue: %s", out)
	}
}

// Control: a gateway 5xx on a sent mutation stays exit 7 and says nothing of the kind.
func TestGatewayFaultOnWriteStaysExit7WithoutTheSentence4300(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		if op == "DeleteNode" {
			return 502, "bad gateway"
		}
		if body, ok := nodeRmReads4300[op]; ok {
			return 200, body
		}
		return 0, ""
	})
	f, _ := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "rm", nodeURN, "--yes", "--server", s.url})
	err := root.Execute()
	if err == nil || exitCodeFor(err) != exitcode.Unavailable {
		t.Fatalf("a gateway 5xx must stay exit 7, got %v", err)
	}
	if text := err.Error() + errOut.String(); strings.Contains(text, api.OutcomeUnknownSentence) || strings.Contains(text, api.OutcomeUnknownNote) {
		t.Errorf("the internal-fault sentence belongs to INTERNAL_SERVER_ERROR only: %q", err)
	}
}

// Control: the exit code comes from the FIRST error, so a refusal followed by a
// secondary internal error neither exits 1 nor claims an unknown write.
func TestAPIRefusalThenInternalErrorSaysNothingOfAnUnknownWrite4300(t *testing.T) {
	s := newOpServer(t, func(string) (int, string) {
		return 200, `{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}},{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}],"data":null}`
	})
	f, _ := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs([]string{"api", `mutation { deleteNode(id: "n1") }`, "--server", s.url})
	err := root.Execute()
	if err == nil || exitCodeFor(err) != exitcode.Forbidden {
		t.Fatalf("want the first error's exit code, got %v", err)
	}
	if strings.Contains(errOut.String(), "may have been applied") {
		t.Errorf("the first error is a refusal; no unknown-outcome claim: %q", errOut.String())
	}
}
