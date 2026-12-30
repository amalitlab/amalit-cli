package cmd

import (
	"strings"
	"testing"
)

// cli#4691 item 3: the workers:<id>: prefix is read from Worker.stateNoteUrn, and the memory that address names must be the
// memory Worker.memoryId names. Two server fields that disagree leave the CLI unable to tell which memory is right, so the
// shed writes nothing and says why (a guess would write into the wrong memory). Each pin below has a mutant that turns it red.

// shedSharedMemory4691 is the memory the shared state note's address names (acme.com:eng-team-shared), as the server reads it.
func shedSharedMemory4691(id string) map[string]string {
	o := shedWithNote4532("mshared", sharedNoteURN4532)
	o["GetMemory"] = `{"data":{"memory":{"id":"` + id + `","urn":"hrn:mem:acme.com:eng-team-shared"}}}`
	return o
}

func TestShedRefusesWhenTheNoteAddressNamesAnotherMemory4691(t *testing.T) {
	bindWorktree(t)
	url, rig := shedServer(t, shedSharedMemory4691("mother"))
	_, errOut, err := runShed(t, url) // a shed that cannot write exits 0 with one sanitized line (its contract)
	if err != nil {
		t.Fatalf("shed must exit 0, got %v", err)
	}
	if rig.count("CreateNode") != 0 || rig.count("CreateResumeClaim") != 0 {
		t.Errorf("a mismatch writes nothing, got calls %v", rig.calls)
	}
	// The same refusal path as the other prefix refusals: one stderr line, with the shed's own prefix.
	if !strings.Contains(errOut, "team session shed:") {
		t.Errorf("the refusal is one stderr line: %q", errOut)
	}
	for _, want := range []string{"mshared", "acme.com:eng-team-shared", "mother"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("the refusal must name both memories; %q is missing from %q", want, errOut)
		}
	}
}

// A matching pair still writes, under the Worker's prefix in the shared memory.
func TestShedWritesWhenTheNoteAddressNamesTheWorkersMemory4691(t *testing.T) {
	bindWorktree(t)
	url, rig := shedServer(t, shedSharedMemory4691("mshared"))
	if _, errOut, err := runShed(t, url, "--json"); err != nil {
		t.Fatalf("shed: %v (%s)", err, errOut)
	}
	if rig.count("CreateNode") != 1 {
		t.Errorf("a matching pair writes once, got calls %v", rig.calls)
	}
}

// The memory the address names is the one read (its flat v2 URN), never memoryId's.
func TestShedReadsTheMemoryTheNoteAddressNames4691(t *testing.T) {
	bindWorktree(t)
	url, rig := shedServer(t, shedSharedMemory4691("mshared"))
	if _, _, err := runShed(t, url, "--json"); err != nil {
		t.Fatal(err)
	}
	if got := string(rig.captured["GetMemory"]); !strings.Contains(got, "hrn:mem:acme.com:eng-team-shared") {
		t.Errorf("GetMemory asked for %s, want the memory the address names", got)
	}
}

// A Worker with a memory of its own (empty prefix) is unchanged: no memory is read, the write happens.
func TestShedOfAWorkerWithItsOwnMemoryReadsNoMemory4691(t *testing.T) {
	bindWorktree(t)
	url, rig := shedServer(t, shedWithNote4532("mw1", ownNoteURN4532))
	if _, _, err := runShed(t, url, "--json"); err != nil {
		t.Fatal(err)
	}
	if rig.count("GetMemory") != 0 || rig.count("CreateNode") != 1 {
		t.Errorf("own-memory Worker: want no GetMemory and one write, got %v", rig.calls)
	}
}

// A memory the address names that cannot be read is no answer either: nothing is written.
func TestShedRefusesWhenTheNamedMemoryCannotBeRead4691(t *testing.T) {
	bindWorktree(t)
	o := shedWithNote4532("mshared", sharedNoteURN4532)
	o["GetMemory"] = `{"data":{"memory":null}}`
	url, rig := shedServer(t, o)
	_, errOut, err := runShed(t, url)
	if err != nil {
		t.Fatal(err)
	}
	if rig.count("CreateNode") != 0 || !strings.Contains(errOut, "could not be read") || !strings.Contains(errOut, "nothing was written") {
		t.Errorf("an unreadable memory writes nothing and says so: calls %v, err %q", rig.calls, errOut)
	}
}

// A failed read of the named memory (a GraphQL error, not a null) is worded for the memory, not the Worker lookup, and
// writes nothing.
func TestShedRefusesWhenReadingTheNamedMemoryFails4691(t *testing.T) {
	bindWorktree(t)
	o := shedWithNote4532("mshared", sharedNoteURN4532)
	o["GetMemory"] = `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`
	url, rig := shedServer(t, o)
	_, errOut, err := runShed(t, url)
	if err != nil {
		t.Fatal(err)
	}
	if rig.count("CreateNode") != 0 || rig.count("CreateResumeClaim") != 0 {
		t.Errorf("nothing may be written: %v", rig.calls)
	}
	if !strings.Contains(errOut, "the memory the worker's state note address names could not be read") || strings.Contains(errOut, "worker lookup failed") || !strings.Contains(errOut, "nothing was written") {
		t.Errorf("the line must be about the memory read: %q", errOut)
	}
}

// A control character in a server-supplied id is escaped in the one stderr line.
func TestShedEscapesServerIDsInItsRefusal4691(t *testing.T) {
	bindWorktree(t)
	url, _ := shedServer(t, shedSharedMemory4691("m\\u001b[31mred"))
	_, errOut, err := runShed(t, url)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut, "refused") && !strings.Contains(errOut, "other than the worker") {
		t.Fatalf("the mismatch line was not reached: %q", errOut)
	}
	if strings.Contains(errOut, "\x1b") {
		t.Errorf("a raw ESC reached stderr: %q", errOut)
	}
}
