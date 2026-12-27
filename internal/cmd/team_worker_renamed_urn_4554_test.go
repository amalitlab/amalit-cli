package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4554 (epic #6382 W10): a Worker's URN is re-minted on every rename and the
// old text stops resolving, so a URN a person or a file kept can fail. The
// refusal has to say so, and point at the one key that does not change: the id.
func TestWorkerGetOldURNSaysRenamed4554(t *testing.T) {
	srv := fakeGraphQL(t, map[string]string{
		"GetWorker": `{"errors":[{"message":"Worker not found.","extensions":{"code":"WORKER_NOT_FOUND"}}]}`,
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "worker", "get", "hrn:worker:acme.com:eng-team:iris", "--server", srv.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("an old URN that no longer resolves must be refused")
	}
	if got := exitcode.FromError(err); got != exitcode.NotFound {
		t.Fatalf("want a not-found exit, got %d: %v", got, err)
	}
	msg := err.Error()
	for _, want := range []string{"renamed", "id"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal must mention %q so a stale URN is recognised: %s", want, msg)
		}
	}
	if strings.Contains(msg, "acme.com:eng-team:iris") {
		t.Errorf("the ref given is deliberately not echoed: %s", msg)
	}
}
