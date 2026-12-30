package team

import (
	"strings"
	"testing"
)

// cli#4691 item 2: the Worker id segment of workers:<id>:state is the server's own charset (letters, digits, "_" and "-",
// 1 to 64 long). An address with any other id is refused, and a valid one is accepted only for that Worker's own notes.
func TestWorkerNotePrefixIDCharset4691(t *testing.T) {
	id64 := strings.Repeat("a", 64)
	for name, c := range map[string]struct {
		id string
		ok bool
	}{
		"letters and digits":      {"Wkr01", true},
		"underscore and hyphen":   {"wkr_a-b", true},
		"the longest id, 64 long": {id64, true},
		"one past the longest":    {id64 + "a", false},
		"a dot":                   {"wkr.a", false},
		"a space":                 {"wkr a", false},
		"a slash":                 {"wkr/a", false},
		"a non-ASCII letter":      {"wkr\u00e9", false},
		"a newline at the end":    {"wkr\n", false},
		"a path step":             {"..", false},
		"an at sign":              {"wkr@a", false},
		"a percent escape":        {"wkr%3Aa", false},
	} {
		t.Run(name, func(t *testing.T) {
			addr := "ama:node:acme.com:eng-team-shared:workers:" + c.id + ":state"
			got, err := workerNotePrefix(&addr, c.id)
			if c.ok && (err != nil || got != "workers:"+c.id+":") {
				t.Errorf("id %q: prefix %q, err %v; want workers:%s:", c.id, got, err, c.id)
			}
			if !c.ok && err == nil {
				t.Errorf("id %q was accepted (prefix %q); the charset is [A-Za-z0-9_-]{1,64}", c.id, got)
			}
		})
	}
	// The id is also judged against the Worker the notes are for: even a well-formed id of another Worker is refused.
	other := "ama:node:acme.com:eng-team-shared:workers:wkr2:state"
	if _, err := workerNotePrefix(&other, "wkr1"); err == nil {
		t.Error("an address naming another Worker's prefix must be refused")
	}
	// An empty id segment is not an id.
	empty := "ama:node:acme.com:eng-team-shared:workers::state"
	if _, err := workerNotePrefix(&empty, ""); err == nil {
		t.Error("an empty id segment must be refused")
	}
}

// cli#4691 item 3: the memory an address names, as the flat v2 memory URN, in every node scheme the prefix accepts.
func TestWorkerNoteMemoryRef4691(t *testing.T) {
	for _, scheme := range []string{"ama:node:", "hrn:node:", "urn:node:"} {
		addr := scheme + "acme.com:eng-team-shared:workers:wkr1:state"
		if got := workerNoteMemoryRef(&addr); got != "hrn:mem:acme.com:eng-team-shared" {
			t.Errorf("%s: got %q", scheme, got)
		}
	}
	for _, bad := range []string{
		"acme.com:eng-team-shared:state",    // no scheme
		"ama:node:acme.com:eng-team-shared", // no loc: two segments
		"ama:node:acme.com",                 // one segment
		"ama:node::eng-team-shared:state",   // empty root
		"ama:node:acme.com::state",          // empty slug
	} {
		if got := workerNoteMemoryRef(&bad); got != "" {
			t.Errorf("%q names no memory, got %q", bad, got)
		}
	}
	if got := workerNoteMemoryRef(nil); got != "" {
		t.Errorf("nil names no memory, got %q", got)
	}
}
