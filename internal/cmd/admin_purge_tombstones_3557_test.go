package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// cli#3557: `hadron admin purge-tombstones`, a client of hadron-server's
// purgeDeletedAgents (#5839). Dry run is the default; --apply is the only delete
// path; the CLI adds no rule and prints only the server's report.

const purgeReport3557 = `{"data":{"purgeDeletedAgents":{
  "applied":%APPLIED%,"auditId":%AUDIT%,
  "leftInPlace":["worker_sessions.agent_id"],"notes":["an App's install memory is never removed"],
  "targets":[
   {"ref":"hrn:agent:acme.com:gone","agentId":"a1","agentUrn":"hrn:agent:acme.com:gone","systemMemoryId":"m1","systemMemoryUrn":"hrn:mem:acme.com:gone-sys","purgeable":true,"blockers":[],"removes":[{"kind":"AGENT","count":1},{"kind":"SYSTEM_MEMORY","count":1},{"kind":"NODE","count":4}]},
   {"ref":"hrn:agent:acme.com:busy","agentId":"a2","agentUrn":"hrn:agent:acme.com:busy","systemMemoryId":null,"systemMemoryUrn":null,"purgeable":false,"blockers":[{"kind":"WORKER","count":2}],"removes":[{"kind":"AGENT","count":1}]}
  ]}}}`

func report3557(applied bool, audit string) string {
	r := strings.NewReplacer("%APPLIED%", map[bool]string{true: "true", false: "false"}[applied], "%AUDIT%", audit)
	return r.Replace(purgeReport3557)
}

type run3557 struct {
	out  string
	err  error
	vars map[string]any
}

func exec3557(t *testing.T, resp string, args ...string) run3557 {
	t.Helper()
	gql, calls := captureGraphQL(t, map[string]string{"PurgeDeletedAgents": resp})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"admin", "purge-tombstones"}, args...), "--server", gql.URL))
	err := root.Execute()
	r := run3557{out: out.String(), err: err}
	if raw, ok := calls["PurgeDeletedAgents"]; ok {
		var v struct {
			Input map[string]any `json:"input"`
		}
		_ = json.Unmarshal(raw, &v)
		r.vars = v.Input
		if r.vars == nil {
			r.vars = map[string]any{}
		}
	}
	return r
}

func TestPurgeTombstonesDryRunIsTheDefault3557(t *testing.T) {
	r := exec3557(t, strings.Replace(report3557(false, "null"), "\"purgeable\":false", "\"purgeable\":true", 1), "hrn:agent:acme.com:gone", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.vars == nil {
		t.Fatal("purgeDeletedAgents was never sent")
	}
	if v, ok := r.vars["apply"]; ok && v != false {
		t.Errorf("no --apply but apply=%v was sent: a dry run must never send true", v)
	}
	refs, _ := r.vars["refs"].([]any)
	if len(refs) != 1 || refs[0] != "hrn:agent:acme.com:gone" {
		t.Errorf("refs = %v", r.vars["refs"])
	}
}

func TestPurgeTombstonesApplySendsApplyTrue3557(t *testing.T) {
	r := exec3557(t, strings.Replace(report3557(true, `"aud1"`), "\"purgeable\":false", "\"purgeable\":true", 1), "hrn:agent:acme.com:gone", "--apply")
	if r.vars["apply"] != true {
		t.Fatalf("--apply sent apply=%v", r.vars["apply"])
	}
	if !strings.Contains(r.out, "aud1") {
		t.Errorf("the audit id of the apply is not printed:\n%s", r.out)
	}
}

func TestPurgeTombstonesJSONPin3557(t *testing.T) {
	r := exec3557(t, report3557(false, "null"), "hrn:agent:acme.com:gone", "hrn:agent:acme.com:busy", "--json")
	if exitCodeFor(r.err) != 5 {
		t.Fatalf("a refused entity must exit 5, got %d (%v)", exitCodeFor(r.err), r.err)
	}
	var got, want any
	if err := json.Unmarshal([]byte(r.out), &got); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, r.out)
	}
	_ = json.Unmarshal([]byte(`{"applied":false,"auditId":null,
	 "leftInPlace":["worker_sessions.agent_id"],"notes":["an App's install memory is never removed"],
	 "targets":[
	  {"ref":"hrn:agent:acme.com:gone","agentId":"a1","agentUrn":"hrn:agent:acme.com:gone","systemMemoryId":"m1","systemMemoryUrn":"hrn:mem:acme.com:gone-sys","purgeable":true,"blockers":[],"removes":[{"kind":"AGENT","count":1},{"kind":"SYSTEM_MEMORY","count":1},{"kind":"NODE","count":4}]},
	  {"ref":"hrn:agent:acme.com:busy","agentId":"a2","agentUrn":"hrn:agent:acme.com:busy","systemMemoryId":null,"systemMemoryUrn":null,"purgeable":false,"blockers":[{"kind":"WORKER","count":2}],"removes":[{"kind":"AGENT","count":1}]}]}`), &want)
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(want)
	if string(gb) != string(wb) {
		t.Errorf("--json is not the server's report unchanged:\n got %s\nwant %s", gb, wb)
	}
}

func TestPurgeTombstonesRefusedEntityStillReportsTheOthers3557(t *testing.T) {
	r := exec3557(t, report3557(false, "null"), "hrn:agent:acme.com:gone", "hrn:agent:acme.com:busy")
	if exitCodeFor(r.err) != 5 {
		t.Fatalf("exit = %d, want 5 (%v)", exitCodeFor(r.err), r.err)
	}
	for _, want := range []string{"hrn:agent:acme.com:gone", "hrn:agent:acme.com:busy", "WORKER", "Dry run"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("report lacks %q:\n%s", want, r.out)
		}
	}
	if !strings.Contains(r.err.Error(), "AGENT_PURGE_REFUSED") || !strings.Contains(r.err.Error(), "hrn:agent:acme.com:busy") {
		t.Errorf("the error must name the code and the entity: %v", r.err)
	}
	if strings.Contains(r.err.Error(), "hrn:agent:acme.com:gone") {
		t.Errorf("the error names an entity that is not refused: %v", r.err)
	}
}

func TestPurgeTombstonesApplyRefusedExit5NamesCodeAndEntity3557(t *testing.T) {
	resp := `{"data":null,"errors":[{"message":"refused","extensions":{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"hrn:agent:acme.com:busy","blockers":[{"kind":"WORKER","count":2}]}]}}]}`
	r := exec3557(t, resp, "hrn:agent:acme.com:gone", "hrn:agent:acme.com:busy", "--apply")
	if exitCodeFor(r.err) != 5 {
		t.Fatalf("exit = %d, want 5 (%v)", exitCodeFor(r.err), r.err)
	}
	for _, want := range []string{"AGENT_PURGE_REFUSED", "hrn:agent:acme.com:busy", "WORKER", "nothing was removed"} {
		if !strings.Contains(r.err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, r.err)
		}
	}
}

func TestPurgeTombstonesSecondRefusalWithNoRefs3557(t *testing.T) {
	resp := `{"data":null,"errors":[{"message":"A system memory could not be purged; nothing was removed.","extensions":{"code":"AGENT_PURGE_REFUSED","refused":[]}}]}`
	r := exec3557(t, resp, "hrn:agent:acme.com:gone", "--apply")
	if exitCodeFor(r.err) != 5 || !strings.Contains(r.err.Error(), "AGENT_PURGE_REFUSED") {
		t.Fatalf("exit = %d, err = %v", exitCodeFor(r.err), r.err)
	}
}

func TestPurgeTombstonesNonAdminForbiddenExit8Verbatim3557(t *testing.T) {
	resp := `{"data":null,"errors":[{"message":"Forbidden","extensions":{"code":"FORBIDDEN"}}]}`
	r := exec3557(t, resp, "hrn:agent:acme.com:gone")
	if exitCodeFor(r.err) != 8 {
		t.Fatalf("exit = %d, want 8 (%v)", exitCodeFor(r.err), r.err)
	}
	low := strings.ToLower(r.err.Error())
	for _, leak := range []string{"not found", "exist", "acme.com", "hdr_user_test"} {
		if strings.Contains(low, leak) {
			t.Errorf("the one refusal must read the same whether or not the target exists; found %q in %v", leak, r.err)
		}
	}
	if r.out != "" {
		t.Errorf("a refused call prints nothing on stdout: %q", r.out)
	}
}

func TestPurgeTombstonesUsage3557(t *testing.T) {
	cases := map[string][]string{
		"no ref":       {},
		"empty ref":    {""},
		"blank ref":    {"  "},
		"over 50 refs": manyRefs3557(51),
	}
	for name, args := range cases {
		r := exec3557(t, report3557(false, "null"), args...)
		if exitCodeFor(r.err) != 2 || r.vars != nil {
			t.Errorf("%s: exit=%d sent=%v err=%v", name, exitCodeFor(r.err), r.vars, r.err)
		}
	}
}

func manyRefs3557(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "hrn:agent:acme.com:a" + strings.Repeat("x", i+1)
	}
	return out
}

func TestPurgeTombstonesHelp3557(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(out)
	root.SetArgs([]string{"admin", "purge-tombstones", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	h := strings.ToLower(out.String())
	for _, want := range []string{"platform admin", "dry run", "--apply", "register"} {
		if !strings.Contains(h, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
