package team

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// cli#4565 / hadron-server#9059: the registration also asks each accepted worker for `ref`, in its
// own document, and asks again without it when the server refuses the field as schema skew.

const skewRef4565 = `{"errors":[{"message":"Cannot query field \"ref\" on type \"HostRegistrationWorker\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

func regWorkers4565(workers string) string {
	return strings.Replace(regAnswer2091, `"workers":[]`, `"workers":[`+workers+`]`, 1)
}

func TestRegisterCarriesTheServersRef4565(t *testing.T) {
	s, ops := regServer2091(t, map[string]string{
		"RegisterHostWithRef": `{"data":{"registerHost":{` + regWorkers4565(`{"workerId":"w1","worker":{"id":"w1","urn":"hrn:worker:acme.com:team:new","displayName":"New"},"family":"claude","worktrees":[],"ref":"Old"}`) + `,"refusedWorkers":[]}}}`,
	})
	s.noRefAt.Store(0)
	got, err := s.Register(context.Background(), hostpoller.Registration{Label: "box1", PollIntervalSeconds: 30})
	if err != nil || len(got.Workers) != 1 || got.Workers[0].Ref != "Old" || got.Workers[0].Name != "New" || !got.RefusedKnown {
		t.Fatalf("got %+v, %v", got, err)
	}
	if strings.Join(ops(), ",") != "RegisterHostWithRef" {
		t.Fatalf("calls = %v", ops())
	}
}

// A null ref (a worker the answer did not label) is "not told", never "matched nothing".
func TestRegisterNullRefIsNotTold4565(t *testing.T) {
	s, _ := regServer2091(t, map[string]string{
		"RegisterHostWithRef": `{"data":{"registerHost":{` + regWorkers4565(`{"workerId":"w1","worker":{"id":"w1","urn":null,"displayName":"Iris"},"family":"claude","worktrees":[],"ref":null}`) + `,"refusedWorkers":[]}}}`,
	})
	s.noRefAt.Store(0)
	got, err := s.Register(context.Background(), hostpoller.Registration{Label: "box1", PollIntervalSeconds: 30})
	if err != nil || len(got.Workers) != 1 || got.Workers[0].Ref != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// A server that rejects the field is asked again without it, and the registration still works
// with the refusedWorkers document; the skip is remembered.
func TestRegisterAsksAgainWithoutRefOnSchemaSkew4565(t *testing.T) {
	s, ops := regServer2091(t, map[string]string{
		"RegisterHostWithRef":     skewRef4565,
		"RegisterHostWithRefused": `{"data":{"registerHost":{` + regWorkers4565(`{"workerId":"w1","worker":{"id":"w1","urn":null,"displayName":"Iris"},"family":"claude","worktrees":[]}`) + `,"refusedWorkers":[]}}}`,
	})
	s.noRefAt.Store(0) // regServer2091 pins the server as ref-less; this test starts unpinned
	for i := 0; i < 2; i++ {
		got, err := s.Register(context.Background(), hostpoller.Registration{Label: "box1", PollIntervalSeconds: 30})
		if err != nil || len(got.Workers) != 1 || got.Workers[0].Ref != "" || !got.RefusedKnown {
			t.Fatalf("poll %d: got %+v, %v", i+1, got, err)
		}
	}
	if want := "RegisterHostWithRef,RegisterHostWithRefused,RegisterHostWithRefused"; strings.Join(ops(), ",") != want {
		t.Fatalf("calls = %v, want %s (the ref document is tried once, then skipped)", ops(), want)
	}
}

// Skew on every document proves nothing: no pin. Any other refusal is not asked again.
func TestRegisterRefPinsNothingWhenTheOlderDocumentsFailToo4565(t *testing.T) {
	s, ops := regServer2091(t, map[string]string{
		"RegisterHostWithRef": skewRef4565, "RegisterHostWithRefused": skew2091, "RegisterHost": skew2091,
	})
	s.noRefAt.Store(0)
	if _, err := s.Register(context.Background(), hostpoller.Registration{Label: "box1", PollIntervalSeconds: 30}); err == nil {
		t.Fatal("every document refused: an error")
	}
	if s.noRefAt.Load() != 0 {
		t.Fatal("nothing proved the field missing, so nothing is pinned")
	}
	if strings.Join(ops(), ",") != "RegisterHostWithRef,RegisterHostWithRefused,RegisterHost" {
		t.Fatalf("calls = %v", ops())
	}
}

func TestRegisterRefDoesNotFallBackOnAnyOtherRefusal4565(t *testing.T) {
	s, ops := regServer2091(t, map[string]string{
		"RegisterHostWithRef": `{"errors":[{"message":"bad registration","extensions":{"code":"BAD_HOST_REGISTRATION"}}]}`,
	})
	s.noRefAt.Store(0)
	if _, err := s.Register(context.Background(), hostpoller.Registration{Label: "box1", PollIntervalSeconds: 30}); err == nil {
		t.Fatal("a refused registration is an error")
	}
	if strings.Join(ops(), ",") != "RegisterHostWithRef" {
		t.Fatalf("calls = %v", ops())
	}
}

// A pinned server is asked again after the interval, so an upgrade is noticed without a restart.
func TestRegisterReprobesRefAfterTheInterval4565(t *testing.T) {
	s, ops := regServer2091(t, map[string]string{
		"RegisterHostWithRef": `{"data":{"registerHost":{` + regWorkers4565(`{"workerId":"w1","worker":{"id":"w1","urn":null,"displayName":"Iris"},"family":"claude","worktrees":[],"ref":"iris"}`) + `,"refusedWorkers":[]}}}`,
	})
	base := time.Now()
	s.now = func() time.Time { return base.Add(refusedReprobeEvery + time.Minute) }
	s.noRefAt.Store(base.UnixNano())
	got, err := s.Register(context.Background(), hostpoller.Registration{Label: "box1", PollIntervalSeconds: 30})
	if err != nil || got.Workers[0].Ref != "iris" || s.noRefAt.Load() != 0 {
		t.Fatalf("got %+v, %v, pin=%d", got, err, s.noRefAt.Load())
	}
	if strings.Join(ops(), ",") != "RegisterHostWithRef" {
		t.Fatalf("calls = %v", ops())
	}
}
