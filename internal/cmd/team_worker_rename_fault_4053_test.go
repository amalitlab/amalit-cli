package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#4053: an internal fault from `worker rename` keeps requestId in the --json
// envelope, as other commands emit it. Both of the command's error paths are
// covered: the history-counts read and the rename itself.
func TestWorkerRenameInternalFaultKeepsRequestID4053(t *testing.T) {
	const fault = `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR","requestId":"req_4053"}}],"data":null}`
	for name, tc := range map[string]struct{ op, says string }{
		"rename":      {renameOp3920, "outcome is unknown"},
		"counts read": {countsOp3920, "nothing was renamed"},
	} {
		t.Run(name, func(t *testing.T) {
			r := responses3920()
			r[tc.op] = fault
			_, run := run1592{response: r}.exec(t, renameArgs3920("--yes", "--json")...)
			if run.err == nil || exitCodeFor(run.err) != exitcode.Error {
				t.Fatalf("an internal fault is exit 1: %v", run.err)
			}
			f, out := testFactory(t)
			f.JSON = true
			renderError(f, run.err)
			var env struct {
				Error map[string]any `json:"error"`
			}
			if err := json.Unmarshal([]byte(out.String()), &env); err != nil {
				t.Fatalf("%v: %q", err, out.String())
			}
			if env.Error["serverCode"] != "INTERNAL_SERVER_ERROR" || env.Error["requestId"] != "req_4053" {
				t.Errorf("the server's code and request id must be carried: %v", env.Error)
			}
			if message, _ := env.Error["message"].(string); !strings.Contains(message, tc.says) || strings.Contains(message, "boom") {
				t.Errorf("message must keep %q and never the server's text: %q", tc.says, message)
			}
		})
	}
}
