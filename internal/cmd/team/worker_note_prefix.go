package team

import (
	"fmt"
	"regexp"
	"strings"
)

// workerNoteIDRE is the Worker id segment of workers:<id>: (letters, digits, "_" and "-", 1 to 64). The server mints Worker
// ids itself and its schema types them ID! with no stated bound (schema/schema.graphql, Worker.id, Worker.stateNoteUrn), so
// this bound is the CLI's own generous one, not a copy of a server rule (cli#4707). It fails safe: an id outside it is
// refused loudly and nothing is written, never mis-scoped.
var workerNoteIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// noteAddress is a state note address split once: the memory it names and the loc inside it.
type noteAddress struct {
	root, slug string
	loc        []string
}

// parseNoteAddress is the one reading of Worker.stateNoteUrn that workerNotePrefix and workerNoteMemoryRef both derive from
// (cli#4717), so they cannot disagree about the scheme list or the split. ok is false for an address that is not a node URN
// of the shape <scheme><root>:<memory-slug>:<loc...>. Empty root or slug segments are NOT refused here: the prefix has always
// accepted them and the memory reference refuses them (see workerNoteMemoryRef).
func parseNoteAddress(stateNoteURN *string) (noteAddress, bool) {
	if stateNoteURN == nil {
		return noteAddress{}, false
	}
	for _, scheme := range []string{"ama:node:", "hrn:node:", "urn:node:"} {
		if rest, ok := strings.CutPrefix(*stateNoteURN, scheme); ok {
			parts := strings.Split(rest, ":")
			if len(parts) < 3 {
				return noteAddress{}, false
			}
			return noteAddress{root: parts[0], slug: parts[1], loc: parts[2:]}, true
		}
	}
	return noteAddress{}, false
}

// workerNotePrefix is the prefix a Worker's own notes live under in the memory its memoryId names (cli#4532, W8,
// amalit-server#8882, cor:dmo:050:11). The server says where the state note is (Worker.stateNoteUrn) and the CLI derives
// the prefix from that address, never from memoryId alone: "" for a Worker with a memory of its own (the note is
// `state`), `workers:<id>:` for a Worker of the App's main Agent, which works in the App's SHARED memory and whose notes
// sit among every Worker's. An address of any other shape, or none, is refused: a guess would write into the wrong place.
func workerNotePrefix(stateNoteURN *string, workerID string) (string, error) {
	if stateNoteURN == nil || strings.TrimSpace(*stateNoteURN) == "" {
		return "", fmt.Errorf("the server did not say where the worker's notes live (no state note address)")
	}
	addr, ok := parseNoteAddress(stateNoteURN)
	if !ok {
		return "", fmt.Errorf("the worker's state note address is not a node URN")
	}
	loc := addr.loc
	switch {
	case len(loc) == 1 && loc[0] == "state":
		return "", nil
	case len(loc) == 3 && loc[0] == "workers" && workerNoteIDRE.MatchString(loc[1]) && loc[2] == "state":
		// The notes are this Worker's own: an address naming another Worker's prefix would write into theirs.
		if loc[1] != workerID {
			return "", fmt.Errorf("the worker's state note address names another worker's notes")
		}
		return "workers:" + loc[1] + ":", nil
	}
	return "", fmt.Errorf("the worker's state note is at an address this CLI does not know how to scope to")
}

// workerNoteMemoryRef is the memory a state note address names, as the flat v2 memory URN (hrn:mem:<root>:<slug>), read from
// the same parse workerNotePrefix used. It is "" for an address of no known shape, or one with an empty root or slug: the
// prefix accepts such an address (an empty segment is not its concern), so this branch of the shed IS reachable and is pinned
// (TestShedRefusesAnAddressNamingNoMemory4717). The shed compares that memory with Worker.memoryId before it writes under a
// workers:<id>: prefix (cli#4691): two server fields that disagree leave the CLI unable to tell which memory is right, and a
// guess would write into the wrong one.
func workerNoteMemoryRef(stateNoteURN *string) string {
	addr, ok := parseNoteAddress(stateNoteURN)
	if !ok || addr.root == "" || addr.slug == "" {
		return ""
	}
	return "hrn:mem:" + addr.root + ":" + addr.slug
}
