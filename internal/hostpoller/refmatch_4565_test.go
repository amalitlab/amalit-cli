package hostpoller

import (
	"strings"
	"testing"
)

// cli#4565 (hadron-server#9059): when the registration answer says which configured ref resolved to
// a Worker, refFor uses that alone. Red first: before the change refFor compared the ref with the
// Worker's current id, URN and name, so a Worker renamed after the host file was written, whose
// old name the server still resolves, was left unmatched and got no operations.
func TestRefForUsesTheServersRefAlone4565(t *testing.T) {
	sent := []RegisteredWorker{{Worker: "Old Name"}, {Worker: "other"}}

	// Renamed since the file was written: neither its id, URN nor current name equals the sent text.
	renamed := RegisteredHostWorker{WorkerID: "w1", URN: "hrn:worker:acme.com:team:new-name", Name: "New Name", Ref: "Old Name"}
	if got := refFor(renamed, sent); got != "Old Name" {
		t.Errorf("a renamed Worker is matched through ref: got %q", got)
	}

	// With ref present nothing else is compared: a name that equals ANOTHER sent ref does not win.
	clash := RegisteredHostWorker{WorkerID: "w2", Name: "other", Ref: "Old Name"}
	if got := refFor(clash, sent); got != "Old Name" {
		t.Errorf("ref is used alone, no fallback to the name: got %q", got)
	}

	// A ref the host did not send is no match, and no name or id guess replaces it.
	foreign := RegisteredHostWorker{WorkerID: "w3", Name: "other", Ref: "something the host never sent"}
	if got := refFor(foreign, sent); got != "" {
		t.Errorf("a ref no sent entry holds gets no operations: got %q", got)
	}
}

// An answer without ref (an older server, or a read of a registration) is unchanged: id, URN, then name.
func TestRefForWithoutARefIsUnchanged4565(t *testing.T) {
	sent := []RegisteredWorker{{Worker: "iris"}, {Worker: "w9"}, {Worker: "hrn:worker:acme.com:team:x"}}
	for name, w := range map[string]RegisteredHostWorker{
		"by name": {WorkerID: "w1", Name: "Iris"},
		"by id":   {WorkerID: "w9", Name: "Zed"},
		"by urn":  {WorkerID: "w5", Name: "Zed", URN: "hrn:worker:acme.com:team:x"},
	} {
		if refFor(w, sent) == "" {
			t.Errorf("%s: an answer with no ref still matches as before", name)
		}
	}
	if got := refFor(RegisteredHostWorker{WorkerID: "w1", Name: "nobody"}, sent); got != "" {
		t.Errorf("an unmatched Worker still gets none: %q", got)
	}
}

// The rekey pass reads the same answer: a Worker the server resolved through ref is not "unmatched",
// and its file entry is the one that becomes its id.
func TestRekeyReadsTheServersRef4565(t *testing.T) {
	const id = "01a13b5bc067750b884761f25cf41611"
	sent := []RegisteredWorker{{Worker: "Old Name"}}
	ans := RegisteredHost{Workers: []RegisteredHostWorker{{WorkerID: id, Name: "New Name", Ref: "Old Name"}}}
	got := rekeyCandidates(sent, ans)
	if len(got) != 1 || got[0].ref != "Old Name" || got[0].id != id {
		t.Errorf("a renamed Worker resolved through ref is rekeyed to its id: %+v", got)
	}
	if !answersTo("Old Name", ans.Workers[0]) || answersTo("New Name", ans.Workers[0]) {
		t.Error("with ref present only that ref answers to the Worker")
	}
}

// cli#4611 item 1: the server's ref is compared exactly. Two configured refs that differ only in case are two
// different entries (the name path is case-insensitive on purpose, the ref path is not), so the one the server named
// is the one that matches. Red against strings.EqualFold: the first entry would answer for both.
func TestRefForComparesTheServersRefExactly4611(t *testing.T) {
	sent := []RegisteredWorker{{Worker: "Iris"}, {Worker: "iris"}}
	for _, ref := range []string{"Iris", "iris"} {
		w := RegisteredHostWorker{WorkerID: "w1", Name: "Zed", Ref: ref}
		if got := refFor(w, sent); got != ref {
			t.Errorf("ref %q: refFor = %q, want the exact entry", ref, got)
		}
		for _, s := range sent {
			if want := s.Worker == ref; answersTo(s.Worker, w) != want {
				t.Errorf("ref %q: answersTo(%q) = %v, want %v", ref, s.Worker, !want, want)
			}
		}
	}
	// A ref that differs from every entry only in case matches none.
	if got := refFor(RegisteredHostWorker{WorkerID: "w1", Name: "Zed", Ref: "IRIS"}, sent); got != "" {
		t.Errorf("a ref no entry holds exactly gets none: %q", got)
	}
}

// cli#4611 item 2: the 'left as written' line follows the server's ref. A renamed Worker the server resolved through
// its ref is not unmatched (the old text IS its reference), and a configured reference the ref does not name is, even
// when it equals the Worker's current name. Red against the name match: the first case would print the line, the second
// would not.
func TestRekeySayUnmatchedFollowsTheServersRef4611(t *testing.T) {
	const id = "01a13b5bc067750b884761f25cf41611"
	renamed := RegisteredHostWorker{WorkerID: id, Name: "New Name", Ref: "Old Name"}
	say := func(sent ...string) []string {
		fx := rekeyFixture(t, reloadBase, nil)
		var rs []RegisteredWorker
		for _, s := range sent {
			rs = append(rs, RegisteredWorker{Worker: s})
		}
		fx.p.rekeySayUnmatched(rs, RegisteredHost{Workers: []RegisteredHostWorker{renamed}})
		var out []string
		for _, e := range fx.kinds("worker-rekey-unmatched") {
			out = append(out, e.Detail)
		}
		return out
	}
	if got := say("Old Name"); len(got) != 0 {
		t.Errorf("the reference the server resolved through is matched, nothing is said: %v", got)
	}
	got := say("New Name")
	if len(got) != 1 || !strings.Contains(got[0], "New Name") {
		t.Errorf("a reference the ref does not name is said once, even when it equals the current name: %v", got)
	}
}
