package team

// amalit-cli#4235 item 1: a server between hostWorkerView (#6367/#6664) and workerUrn (#7227) serves
// the read but rejects the document that asks for workerUrn. `team host workers` must keep working
// there: it retries ONCE without the field (loses only the URN) and says nothing is wrong.

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

const workerUrnRejected = `{"errors":[{"message":"Cannot query field \"workerUrn\" on type \"HostWorkerViewRow\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

func opNames(cs []hostListCall) []string {
	out := []string{}
	for _, c := range cs {
		if c.op != "TeamAppIdentity" {
			out = append(out, c.op)
		}
	}
	return out
}

// Every shape retries exactly once, then keeps asking the field-less document: a two-page drain is
// HostWorkerView (rejected), then the field-less document for page one and for page two.
func TestHostWorkersRetriesWithoutWorkerUrn4235(t *testing.T) {
	rowA := workerRow("w1", "Jonas", "", []string{placedHost("h1", true, "2026-12-21T01:00:00Z", "")}, 1, false, nil, 0, false)
	rowB := workerRow("w2", "Ada", "", nil, 0, false, []string{regHost("h2", false, "2026-12-19T00:00:00Z", "")}, 1, false)
	noURN := func(s string) string { return strings.ReplaceAll(s, `"workerUrn":null,`, "") }
	t.Run("drain", func(t *testing.T) {
		server, calls := hostListPageFake(t, map[string][]string{
			"HostWorkerView":      {workerUrnRejected},
			"HostWorkerViewNoUrn": {noURN(workersPageBody([]string{rowA}, 2, true)), noURN(workersPageBody([]string{rowB}, 2, false))},
			"TeamAppIdentity":     {workersLabel},
		})
		out, err := hostWorkersRun(t, server)
		if err != nil {
			t.Fatalf("an older server that lacks workerUrn must still be read: %v\n%s", err, out)
		}
		for _, want := range []string{"worker: Jonas\n", "worker: Ada\n", "h1", "h2"} {
			if !strings.Contains(out, want) {
				t.Errorf("text must contain %q:\n%s", want, out)
			}
		}
		if got, want := strings.Join(opNames(calls()), ","), "HostWorkerView,HostWorkerViewNoUrn,HostWorkerViewNoUrn"; got != want {
			t.Errorf("requests = %s, want %s (one rejected try, then the field-less document per page)", got, want)
		}
	})
	t.Run("single page json", func(t *testing.T) {
		server, calls := hostListPageFake(t, map[string][]string{
			"HostWorkerView":      {workerUrnRejected},
			"HostWorkerViewNoUrn": {noURN(workersPageBody([]string{rowA}, 1, false))},
		})
		out, err := hostWorkersRun(t, server, "--json", "--limit", "5")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, `"workerUrn": null`) && !strings.Contains(out, `"workerUrn":null`) {
			t.Errorf("--json carries a null workerUrn when the server cannot say one:\n%s", out)
		}
		if got, want := strings.Join(opNames(calls()), ","), "HostWorkerView,HostWorkerViewNoUrn"; got != want {
			t.Errorf("requests = %s, want %s", got, want)
		}
	})
}

// A server that rejects BOTH hostWorkerView and workerUrn is the older-than-#6664 case: the
// not-available line, no retry. A rejection that names neither is not swallowed either.
func TestHostWorkersRetryDoesNotMaskOtherRejections4235(t *testing.T) {
	server, calls := hostListPageFake(t, map[string][]string{
		"HostWorkerView":  {`{"errors":[{"message":"Cannot query field \"hostWorkerView\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`},
		"TeamAppIdentity": {workersLabel},
	})
	_, err := hostWorkersRun(t, server)
	if err == nil || !strings.Contains(err.Error(), "is not available on it") || exitcode.FromError(err) != exitcode.Error {
		t.Fatalf("want the not-available line, got %v", err)
	}
	if n := len(workersCalls(calls())); n != 1 {
		t.Errorf("the missing read is not retried: %d requests", n)
	}
}
