package cmd

import (
	"errors"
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
	for _, want := range []string{"renamed", "the Worker's id"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal must mention %q so a stale URN is recognised: %s", want, msg)
		}
	}
	if strings.Contains(msg, "acme.com:eng-team:iris") {
		t.Errorf("the ref given is deliberately not echoed: %s", msg)
	}
}

// Every read that takes a worker URN answers a stale one the same way, whether the server
// errors WORKER_NOT_FOUND or answers null (cli#4554); a bare id that names nothing is not a
// stale URN and gets no renamed hint.
func TestStaleWorkerURNEveryDirectReadSaysRenamed4554(t *testing.T) {
	const notFound = `{"errors":[{"message":"Worker not found.","extensions":{"code":"WORKER_NOT_FOUND"}}]}`
	const null = `{"data":{"worker":null}}`
	urn := "hrn:worker:acme.com:eng-team:iris"
	for _, tc := range []struct {
		name   string
		answer string
		argv   []string
		hint   bool
	}{
		{"worker get/error", notFound, []string{"team", "worker", "get", urn}, true},
		{"worker get/null", null, []string{"team", "worker", "get", urn}, true},
		{"change-agent/error", notFound, []string{"team", "worker", "change-agent", urn, "--agent", "hrn:agent:acme.com:a", "--yes"}, true},
		{"change-agent/null", null, []string{"team", "worker", "change-agent", urn, "--agent", "hrn:agent:acme.com:a", "--yes"}, true},
		{"change-agent/id/error", notFound, []string{"team", "worker", "change-agent", "01a13b5bc067750b884761f25cf41611", "--agent", "hrn:agent:acme.com:a", "--yes"}, false},
		{"change-agent/id/null", null, []string{"team", "worker", "change-agent", "01a13b5bc067750b884761f25cf41611", "--agent", "hrn:agent:acme.com:a", "--yes"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeGraphQL(t, map[string]string{"GetWorker": tc.answer})
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(tc.argv, "--server", srv.URL))
			err := root.Execute()
			if err == nil {
				t.Fatal("must be refused")
			}
			if got := exitcode.FromError(err); got != exitcode.NotFound {
				t.Fatalf("want NotFound, got %d: %v", got, err)
			}
			if got := strings.Contains(err.Error(), "renamed"); got != tc.hint {
				t.Errorf("renamed hint = %v, want %v: %s", got, tc.hint, err)
			}
		})
	}
}

// The refusal still carries the server's code to the --json error envelope: a script tells a
// stale URN (WORKER_NOT_FOUND) from any other not-found behind the same exit code.
func TestStaleWorkerURNKeepsTheServerCode4554(t *testing.T) {
	srv := fakeGraphQL(t, map[string]string{
		"GetWorker": `{"errors":[{"message":"Worker not found.","extensions":{"code":"WORKER_NOT_FOUND"}}]}`,
	})
	for _, argv := range [][]string{
		{"team", "worker", "get", "hrn:worker:acme.com:eng-team:iris"},
		{"team", "worker", "change-agent", "hrn:worker:acme.com:eng-team:iris", "--agent", "hrn:agent:acme.com:a", "--yes"},
	} {
		t.Run(argv[2], func(t *testing.T) {
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(argv, "--server", srv.URL))
			err := root.Execute()
			var coded interface{ ServerCode() string }
			if !errors.As(err, &coded) || coded.ServerCode() != "WORKER_NOT_FOUND" {
				t.Fatalf("the refusal must carry WORKER_NOT_FOUND, got %v", err)
			}
		})
	}
}
