package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4532 (lines 1 and 2, and the W8 stateNoteUrn addition), checked against the served server's shapes:
// amalit-server#8876 (nullable Worker.name), #9011 (the main Agent is never uninstalled) and #8882 (Worker.stateNoteUrn).

const (
	sharedNoteURN4532 = "ama:node:acme.com:eng-team-shared:workers:wkr1:state"
	ownNoteURN4532    = "ama:node:acme.com:iris-work:state"
)

func countOp4532(calls *[]attnCall, op string) int {
	n := 0
	for _, c := range *calls {
		if c.Op == op {
			n++
		}
	}
	return n
}

// W8: recover reads the state note where the server says it is, never at `state` in memoryId. For a Worker of the main
// Agent that is workers:<id>:state in the App's shared memory.
func TestRecoverReadsTheStateNoteAtStateNoteURN4532(t *testing.T) {
	r := recoverResponses2062()
	r["RecoverWorker"] = `{"data":{"worker":{"id":"wkr1","urn":"ama:worker:acme.com:eng-team:iris","displayName":"Iris","role":"backend-engineer","appId":"capp100000000000000000000","memoryId":"mshared","stateNoteUrn":"` + sharedNoteURN4532 + `"}}}`
	r["GetNode"] = `{"data":{"node":{"id":"n1","urn":"` + sharedNoteURN4532 + `","memoryId":"mshared","loc":"workers:wkr1:state","name":"State","nodeType":"note","tags":[],"content":` + jsonStr1525(recoverNote2062) + `,"updatedAt":"2026-11-15T09:00:00Z"}}}`
	out, calls, err := runRecover2062(t, r, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if n := countOp4532(calls, "GetMemory"); n != 0 {
		t.Errorf("the memory was read %d times: the note's address is stateNoteUrn, nothing is composed from memoryId", n)
	}
	found := false
	for _, c := range *calls {
		if c.Op == "GetNode" && strings.Contains(string(c.RawVars), sharedNoteURN4532) {
			found = true
		}
	}
	if !found {
		t.Errorf("no GetNode asked for %s", sharedNoteURN4532)
	}
	var dto struct {
		StateNote *struct{ URN string } `json:"stateNote"`
	}
	if e := json.Unmarshal([]byte(out), &dto); e != nil || dto.StateNote == nil || dto.StateNote.URN != sharedNoteURN4532 {
		t.Errorf("stateNote = %+v (%v)\n%s", dto.StateNote, e, out)
	}
}

// A null stateNoteUrn (no working memory yet, or masked) is no note, not an error, and nothing is read in its place.
func TestRecoverWithANullStateNoteURNHasNoNote4532(t *testing.T) {
	r := recoverResponses2062()
	r["RecoverWorker"] = `{"data":{"worker":{"id":"wkr1","urn":"ama:worker:acme.com:eng-team:iris","displayName":"Iris","role":"backend-engineer","appId":"capp100000000000000000000","memoryId":"mw1","stateNoteUrn":null}}}`
	out, calls, err := runRecover2062(t, r, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if countOp4532(calls, "GetNode")+countOp4532(calls, "GetMemory") != 0 {
		t.Errorf("a null stateNoteUrn must read nothing: %+v", *calls)
	}
	var dto map[string]any
	if e := json.Unmarshal([]byte(out), &dto); e != nil || dto["stateNote"] != nil {
		t.Errorf("stateNote must be null: %v %s", e, out)
	}
}

// shedWithNote4532 is the shed's two Worker reads: the ordinary lookup (memoryId) and the state note's own operation
// (stateNoteUrn, a separate one so an older server still binds the ordinary lookup).
func shedWithNote4532(memoryID, note string) map[string]string {
	n := "null"
	if note != "" {
		n = `"` + note + `"`
	}
	worker := strings.Replace(irisWorkerJSON, `"memoryId":"mw1"`, `"memoryId":"`+memoryID+`"`, 1)
	return map[string]string{
		"GetWorker":          `{"data":{"worker":` + worker + `}}`,
		"GetWorkerStateNote": `{"data":{"worker":{"id":"wkr1","stateNoteUrn":` + n + `}}}`,
	}
}

// W8 (Lucas, Gabriel F3): a Worker of the main Agent has the App's SHARED memory as memoryId, so a checkpoint written at the
// memory's root would sit among every Worker's notes. The CLI scopes it to workers:<id>: (the prefix its state note has).
func TestShedScopesItsNodeToTheWorkersPrefixInTheSharedMemory4532(t *testing.T) {
	bindWorktree(t)
	url, rig := shedServer(t, shedSharedMemory4691("mshared"))
	if _, _, err := runShed(t, url, "--json"); err != nil {
		t.Fatalf("shed: %v", err)
	}
	var in struct {
		Input struct{ MemoryRef, Loc string } `json:"input"`
	}
	_ = json.Unmarshal(rig.captured["CreateNode"], &in)
	if in.Input.MemoryRef != "mshared" || !strings.HasPrefix(in.Input.Loc, "workers:wkr1:sheds:") {
		t.Errorf("the node goes under workers:wkr1: in the shared memory, got %+v", in.Input)
	}
}

func TestShedKeepsItsLocInTheWorkersOwnMemory4532(t *testing.T) {
	bindWorktree(t)
	url, rig := shedServer(t, shedWithNote4532("mw1", ownNoteURN4532))
	if _, _, err := runShed(t, url, "--json"); err != nil {
		t.Fatalf("shed: %v", err)
	}
	var in struct {
		Input struct{ MemoryRef, Loc string } `json:"input"`
	}
	_ = json.Unmarshal(rig.captured["CreateNode"], &in)
	if in.Input.MemoryRef != "mw1" || !strings.HasPrefix(in.Input.Loc, "sheds:") {
		t.Errorf("a Worker with its own memory keeps sheds: at its root, got %+v", in.Input)
	}
}

// A memory with no answer for where the Worker's notes go is not guessed at: nothing is written.
func TestShedRefusesWhenTheNoteAddressIsNotServed4532(t *testing.T) {
	bindWorktree(t)
	url, rig := shedServer(t, shedWithNote4532("mshared", ""))
	_, errOut, err := runShed(t, url) // a shed that cannot write exits 0 with one sanitized line (its contract)
	if err != nil {
		t.Fatalf("shed must exit 0, got %v", err)
	}
	if rig.count("CreateNode") != 0 || rig.count("CreateResumeClaim") != 0 {
		t.Errorf("nothing may be written: %v", rig.calls)
	}
	if !strings.Contains(errOut, "team session shed:") {
		t.Errorf("the refusal is one stderr line: %q", errOut)
	}
}

// Line 2: uninstalling the main Agent is refused (#9011). The server's own sentence is shown, as it words it; when that
// sentence names setAppMainAgent the CLI adds its own command for it. Exit 5: a state the caller changes first.
func TestAppAgentRemoveShowsTheMainAgentRefusal4532(t *testing.T) {
	const msg = "The App's main Agent cannot be uninstalled: name another Agent with setAppMainAgent first."
	run := func(message string) error {
		gql, _ := captureGraphQL(t, map[string]string{
			"UninstallAgentFromApp": `{"data":null,"errors":[{"message":` + jsonStr1525(message) + `,"extensions":{"code":"MAIN_AGENT_UNINSTALL_REFUSED"}}]}`,
		})
		f, _ := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"app", "agent", "remove", "hrn:app:acme.com:eng-team", "hrn:agent:acme.com:iris", "--yes", "--server", gql.URL})
		return root.Execute()
	}
	err := run(msg)
	if err == nil {
		t.Fatal("no error")
	}
	if got := exitCodeFor(err); got != exitcode.Conflict {
		t.Errorf("exit %d (%v), want %d", got, err, exitcode.Conflict)
	}
	if !strings.Contains(err.Error(), msg) {
		t.Errorf("the server's sentence is shown as worded: %v", err)
	}
	if !strings.Contains(err.Error(), "amalit app agent set-main") {
		t.Errorf("the refusal names the CLI command for the way out: %v", err)
	}
	// On an uninstalled App the server's sentence does not name setAppMainAgent: no way out is invented.
	const gone = "The App is uninstalled."
	err = run(gone)
	if err == nil || !strings.Contains(err.Error(), gone) || strings.Contains(err.Error(), "set-main") {
		t.Errorf("a refusal that names no way out gets none added: %v", err)
	}
}

func helpText4532(t *testing.T, args ...string) string {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--help"))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func TestAppAgentHelpStatesTheMainAgentIsNeverUninstalled4532(t *testing.T) {
	setMain := helpText4532(t, "app", "agent", "set-main")
	if strings.Contains(setMain, "leaves the App with none while other Agents stay installed") {
		t.Errorf("set-main help still says an uninstall leaves the App without a main Agent:\n%s", setMain)
	}
	for _, s := range []string{"cannot be uninstalled", "name another", "then uninstall"} {
		if !strings.Contains(setMain, s) {
			t.Errorf("set-main help lacks %q:\n%s", s, setMain)
		}
	}
	remove := helpText4532(t, "app", "agent", "remove")
	for _, s := range []string{"main Agent", "refused", "app agent set-main", "(exit 5)"} {
		if !strings.Contains(remove, s) {
			t.Errorf("remove help lacks %q:\n%s", s, remove)
		}
	}
	if strings.Contains(remove, "it succeeds whether or not the row exists, so") && !strings.Contains(remove, "with one exception") {
		t.Errorf("remove help claims unconditional idempotence:\n%s", remove)
	}
}

// Local F2: when the handover of the checkpoint fails, the recovery prompt names the node itself (`node get -m <memory>
// <loc>`), so for a main-Agent Worker the loc carries the workers:<id>: prefix it was written under. A prompt without it
// would send the next context to a node that is not there.
func TestShedPromptNamesTheCheckpointUnderTheWorkersPrefix4532(t *testing.T) {
	bindWorktree(t)
	f := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(f, []byte("in flight: x"), 0o600); err != nil {
		t.Fatal(err)
	}
	failHandover := `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`
	for name, c := range map[string]struct{ memory, note, want string }{
		"shared memory":     {"mshared", sharedNoteURN4532, "node get -m mshared workers:wkr1:sheds:"},
		"own memory (bare)": {"mw1", ownNoteURN4532, "node get -m mw1 sheds:"},
	} {
		over := shedWithNote4532(c.memory, c.note)
		over["GetMemory"] = `{"data":{"memory":{"id":"mshared","urn":"hrn:mem:acme.com:eng-team-shared"}}}` // cli#4691: read only under a prefix
		over["RegisterSessionCheckpoint"] = failHandover
		url, _ := shedServer(t, over)
		out, _, err := runShed(t, url, "--note-file", f)
		if err != nil {
			t.Fatalf("%s: shed: %v", name, err)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("%s: the prompt should say %q, got: %s", name, c.want, out)
		}
	}
}

// Blind P2-2: Worker.stateNoteUrn is read by its own operation (shed) and by RecoverWorker, never through the shared
// WorkerFields fragment that about ten commands' lookups use: a server that predates the field rejects a document
// selecting it before execution, and the ordinary lookup must still bind there (the GetWorkerProfile precedent).
func TestStateNoteUrnIsNotInTheSharedWorkerLookup4532(t *testing.T) {
	if strings.Contains(gen.GetWorker_Operation, "stateNoteUrn") {
		t.Error("GetWorker (the shared WorkerFields lookup) selects stateNoteUrn")
	}
	if strings.Contains(gen.Workers_Operation, "stateNoteUrn") {
		t.Error("Workers (the shared WorkerFields list) selects stateNoteUrn")
	}
	if !strings.Contains(gen.GetWorkerStateNote_Operation, "stateNoteUrn") {
		t.Error("GetWorkerStateNote must select stateNoteUrn")
	}
}

// Blind delta P2 / LOCAL P3: a server that predates Worker.stateNoteUrn rejects GetWorkerStateNote before running it. The
// shed refuses with a line that says so, and writes nothing (it cannot know where a main-Agent Worker's notes go).
func TestShedNamesAServerWithoutStateNoteUrn4532(t *testing.T) {
	bindWorktree(t)
	over := shedWithNote4532("mw1", ownNoteURN4532)
	over["GetWorkerStateNote"] = `{"errors":[{"message":"Cannot query field \"stateNoteUrn\" on type \"Worker\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	url, rig := shedServer(t, over)
	_, errOut, err := runShed(t, url) // a shed that cannot write exits 0 with one sanitized line (its contract)
	if err != nil {
		t.Fatalf("shed must exit 0, got %v", err)
	}
	if rig.count("CreateNode") != 0 || rig.count("CreateResumeClaim") != 0 {
		t.Errorf("nothing may be written: %v", rig.calls)
	}
	if !strings.Contains(errOut, "does not serve Worker.stateNoteUrn") {
		t.Errorf("the refusal should say the server lacks the field, got %q", errOut)
	}
}
