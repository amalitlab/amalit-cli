package hostpoller

import "testing"

// cli#4554 (epic #6382 W10) acceptance, for the host poller: after a rename each configured
// reference still reaches the same Worker when it is the id, and an old URN or name never
// attaches a Worker it does not name. refFor decides which configured ref a registered
// Worker answers to, so a wrong match would run one Worker's operations under another's file entry.
func TestRefForAfterARename4554(t *testing.T) {
	const id = "01a13b5bc067750b884761f25cf41611"
	renamed := RegisteredHostWorker{WorkerID: id, Name: "Ira", URN: "hrn:worker:acme.com:eng-team:ira"}
	sent := func(refs ...string) []RegisteredWorker {
		var out []RegisteredWorker
		for _, r := range refs {
			out = append(out, RegisteredWorker{Worker: r})
		}
		return out
	}
	for _, tc := range []struct {
		name string
		ref  string
		want string
	}{
		{"the id still reaches the renamed Worker", id, id},
		{"the new name reaches it", "Ira", "Ira"},
		{"the new URN reaches it", "hrn:worker:acme.com:eng-team:ira", "hrn:worker:acme.com:eng-team:ira"},
		{"the old URN text does not attach it", "hrn:worker:acme.com:eng-team:iris", ""},
		{"the old name does not attach it", "Iris", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := refFor(renamed, sent(tc.ref)); got != tc.want {
				t.Errorf("refFor(%q) = %q, want %q", tc.ref, got, tc.want)
			}
		})
	}
	// A different Worker that took the freed slug is not the renamed one.
	other := RegisteredHostWorker{WorkerID: "01a13b5bc067750b884761f25cf4aaaa", Name: "Iris", URN: "hrn:worker:acme.com:eng-team:iris"}
	if got := refFor(renamed, sent(other.URN)); got != "" {
		t.Errorf("a ref naming the Worker that took the slug must not attach the renamed one, got %q", got)
	}
	if got := refFor(other, sent(other.URN)); got != other.URN {
		t.Errorf("the Worker that took the slug answers to its own URN, got %q", got)
	}
}
