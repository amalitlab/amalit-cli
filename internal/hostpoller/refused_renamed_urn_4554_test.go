package hostpoller

import (
	"strings"
	"sync"
	"testing"
)

// cli#4554 (epic #6382 W10): a host config may name a worker by URN text, and a rename
// reissues the URN, so the old text stops resolving. The refusal the host logs for a
// URN-shaped ref must say that, and must not say it for a plain name or an id.
func TestRefusedWorkerURNLogSaysRenamed4554(t *testing.T) {
	for _, tc := range []struct {
		ref  string
		hint bool
	}{
		{"hrn:worker:acme.com:eng-team:iris", true},
		{"ama:worker:acme.com:eng-team:iris", true},
		{"HRN:WORKER:acme.com:eng-team:iris", true},
		{"Iris", false},
		{"01a13b5bc067750b884761f25cf41611", false},
		{"hrn:app:acme.com:eng-team", false},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			p, srv, _ := testPoller(t)
			var mu sync.Mutex
			var details []string
			p.emit = func(e Event) {
				mu.Lock()
				defer mu.Unlock()
				if e.Kind == "worker-refused" {
					details = append(details, e.Detail)
				}
			}
			p.server = &refusingServer{fakeServer: srv, sets: [][]RefusedWorker{{{Worker: tc.ref, Code: "HOST_WORKER_NOT_ASSIGNED"}}}}
			step(t, p)
			mu.Lock()
			defer mu.Unlock()
			if len(details) != 1 {
				t.Fatalf("want one refusal event, got %v", details)
			}
			if got := strings.Contains(details[0], "renamed"); got != tc.hint {
				t.Errorf("renamed hint = %v, want %v: %q", got, tc.hint, details[0])
			}
			if tc.hint && !strings.Contains(details[0], "by its id") {
				t.Errorf("the hint must point at the Worker's id: %q", details[0])
			}
		})
	}
}
