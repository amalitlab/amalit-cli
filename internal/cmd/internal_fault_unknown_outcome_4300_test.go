package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4300: after a SENT mutation that ends in INTERNAL_SERVER_ERROR the CLI
// says the outcome is unknown (exit 1 kept, requestId and serverCode kept).

const (
	fault4300ID       = "3f0c1c52-9a8d-4a6e-8a41-0d3a5a1f4300"
	fault4300Envelope = `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR","requestId":"` + fault4300ID + `"}}],"data":null}`
	unknown4300       = "The write may have been applied: verify the current state before retrying"
)

// runFault4300 runs args against a server that answers every named operation
// with HTTP status and body, and everything the command needs to get there
// (resolve, read) from ok.
func runFault4300(t *testing.T, status int, failing map[string]bool, ok map[string]string, args ...string) (string, string, error) {
	t.Helper()
	s := newOpServer(t, func(op string) (int, string) {
		if failing[op] {
			return status, fault4300Envelope
		}
		if body, found := ok[op]; found {
			return 200, body
		}
		return 0, ""
	})
	f, out := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", s.url))
	err := root.Execute()
	return out.String(), errOut.String(), err
}

var nodeRmReads4300 = map[string]string{
	"ResolveUrn": resolveNodeJSON,
	"GetNode":    `{"data":{"node":` + nodeDetailJSON + `}}`,
}

// Any other write, pinned with `node rm`: the generic sentence, exit 1, the
// request id kept. Both HTTP shapes the server uses for the envelope.
func TestWriteInternalFaultSaysOutcomeUnknown4300(t *testing.T) {
	for _, status := range []int{200, 500} {
		_, _, err := runFault4300(t, status, map[string]bool{"DeleteNode": true}, nodeRmReads4300, "node", "rm", nodeURN, "--yes")
		if err == nil || exitCodeFor(err) != exitcode.Error {
			t.Fatalf("HTTP %d: want exit 1, got %v", status, err)
		}
		if !strings.Contains(err.Error(), strings.ToLower(unknown4300[:1])+unknown4300[1:]) || !strings.Contains(err.Error(), fault4300ID) {
			t.Errorf("HTTP %d: message %q", status, err)
		}
	}
}

// Control: a QUERY that ends in an internal error keeps today's message.
func TestQueryInternalFaultKeepsItsMessage4300(t *testing.T) {
	_, _, err := runFault4300(t, 500, map[string]bool{"GetNodeLive": true}, map[string]string{"ResolveUrn": resolveNodeJSON}, "node", "get", nodeURN)
	if err == nil || exitCodeFor(err) != exitcode.Error {
		t.Fatalf("want exit 1, got %v", err)
	}
	if strings.Contains(err.Error(), "may have been applied") || !strings.Contains(err.Error(), "the server hit an internal error") {
		t.Errorf("a failed query must keep the plain internal-error message: %q", err)
	}
}

// Control: a mutation refused with another code says nothing about an unknown outcome.
func TestMutationRefusalSaysNothingAboutUnknownOutcome4300(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		if op == "DeleteNode" {
			return 200, `{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`
		}
		if body, ok := nodeRmReads4300[op]; ok {
			return 200, body
		}
		return 0, ""
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "rm", nodeURN, "--yes", "--server", s.url})
	err := root.Execute()
	if err == nil || strings.Contains(err.Error(), "may have been applied") || strings.Contains(err.Error(), "unknown") {
		t.Errorf("a definite refusal must not claim an unknown outcome: %v", err)
	}
}

// `amalit api` with a mutation document: the sentence on stderr (stdout stays the
// verbatim envelope), exit 1. A query document gets none.
func TestAPIMutationInternalFaultSaysOutcomeUnknown4300(t *testing.T) {
	const mutation = `mutation { deleteNode(id: "n1") }`
	for _, status := range []int{200, 500} {
		out, errOut, err := runFault4300(t, status, map[string]bool{"": true}, nil, "api", mutation)
		if err == nil || exitCodeFor(err) != exitcode.Error {
			t.Fatalf("HTTP %d: want exit 1, got %v", status, err)
		}
		if !strings.Contains(errOut+err.Error(), unknown4300) {
			t.Errorf("HTTP %d: no unknown-outcome sentence: err %v stderr %q", status, err, errOut)
		}
		if status == 200 && !strings.Contains(out, fault4300ID) {
			t.Errorf("stdout must stay the verbatim envelope: %q", out)
		}
	}
	_, errOut, err := runFault4300(t, 200, map[string]bool{"": true}, nil, "api", `query { me { id } }`)
	if strings.Contains(errOut, "may have been applied") || (err != nil && strings.Contains(err.Error(), "may have been applied")) {
		t.Errorf("a query document must not claim an unknown write: %q %v", errOut, err)
	}
}
