package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// cli#3557: `amalit admin purge-tombstones`, a client of hadron-server's
// purgeDeletedAgents (#5839). Dry run is the default; --apply is the only delete
// path; the CLI adds no rule and prints only the server's report.

// clean3557 is a report in which every named Agent is purgeable.
func clean3557(applied bool, audit string) string {
	return strings.NewReplacer("%APPLIED%", fmt.Sprint(applied), "%AUDIT%", audit).Replace(`{"data":{"purgeDeletedAgents":{
  "applied":%APPLIED%,"auditId":%AUDIT%,"leftInPlace":[],"notes":[],
  "targets":[{"ref":"hrn:agent:acme.com:gone","agentId":"a1","agentUrn":"hrn:agent:acme.com:gone","systemMemoryId":"m1","systemMemoryUrn":"hrn:mem:acme.com:gone-sys","purgeable":true,"blockers":[],"removes":[{"kind":"AGENT","count":1}]}]}}}`)
}

const firstTarget3557 = `{"ref":"hrn:agent:acme.com:gone","agentId":null,"agentUrn":null,"systemMemoryId":null,"systemMemoryUrn":null,"purgeable":true,"blockers":[],"removes":[{"kind":"AGENT","count":1}]}`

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
	out, errOut string
	err         error
	vars        map[string]any
}

func exec3557(t *testing.T, resp string, args ...string) run3557 {
	t.Helper()
	gql, calls := captureGraphQL(t, map[string]string{"PurgeDeletedAgents": resp})
	f, out := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"admin", "purge-tombstones"}, args...), "--server", gql.URL))
	err := root.Execute()
	r := run3557{out: out.String(), errOut: errOut.String(), err: err}
	if raw, ok := calls["PurgeDeletedAgents"]; ok {
		var v struct {
			Input map[string]any `json:"input"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("request variables are not JSON: %v", err)
		}
		r.vars = v.Input
		if r.vars == nil {
			r.vars = map[string]any{}
		}
	}
	return r
}

func TestPurgeTombstonesDryRunIsTheDefault3557(t *testing.T) {
	r := exec3557(t, clean3557(false, "null"), "hrn:agent:acme.com:gone", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.vars == nil {
		t.Fatal("purgeDeletedAgents was never sent")
	}
	if v, ok := r.vars["apply"]; !ok || v != false {
		t.Errorf("no --apply: apply must be sent as false, got %v (present=%v)", v, ok)
	}
	refs, _ := r.vars["refs"].([]any)
	if len(refs) != 1 || refs[0] != "hrn:agent:acme.com:gone" {
		t.Errorf("refs = %v", r.vars["refs"])
	}
}

func TestPurgeTombstonesApplySendsApplyTrue3557(t *testing.T) {
	r := exec3557(t, clean3557(true, `"aud1"`), "hrn:agent:acme.com:gone", "--apply")
	if r.vars["apply"] != true {
		t.Fatalf("--apply sent apply=%v", r.vars["apply"])
	}
	if r.err != nil {
		t.Fatal(r.err)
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
	if err := json.Unmarshal([]byte(`{"applied":false,"auditId":null,
	 "leftInPlace":["worker_sessions.agent_id"],"notes":["an App's install memory is never removed"],
	 "targets":[
	  {"ref":"hrn:agent:acme.com:gone","agentId":"a1","agentUrn":"hrn:agent:acme.com:gone","systemMemoryId":"m1","systemMemoryUrn":"hrn:mem:acme.com:gone-sys","purgeable":true,"blockers":[],"removes":[{"kind":"AGENT","count":1},{"kind":"SYSTEM_MEMORY","count":1},{"kind":"NODE","count":4}]},
	  {"ref":"hrn:agent:acme.com:busy","agentId":"a2","agentUrn":"hrn:agent:acme.com:busy","systemMemoryId":null,"systemMemoryUrn":null,"purgeable":false,"blockers":[{"kind":"WORKER","count":2}],"removes":[{"kind":"AGENT","count":1}]}]}`), &want); err != nil {
		t.Fatal(err)
	}
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wb, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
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

func TestPurgeTombstonesFiftyRefsAreAccepted3557(t *testing.T) {
	refs := manyRefs3557(50)
	var targets []string
	for _, ref := range refs {
		targets = append(targets, `{"ref":"`+ref+`","agentId":null,"agentUrn":null,"systemMemoryId":null,"systemMemoryUrn":null,"purgeable":true,"blockers":[],"removes":[{"kind":"AGENT","count":1}]}`)
	}
	resp := `{"data":{"purgeDeletedAgents":{"applied":false,"auditId":null,"leftInPlace":[],"notes":[],"targets":[` + strings.Join(targets, ",") + `]}}}`
	r := exec3557(t, resp, refs...)
	if r.err != nil {
		t.Fatalf("50 refs: %v", r.err)
	}
	sent, _ := r.vars["refs"].([]any)
	if len(sent) != len(refs) {
		t.Fatalf("sent %d refs, want %d", len(sent), len(refs))
	}
	for i, ref := range refs {
		if sent[i] != ref {
			t.Errorf("ref %d sent as %v, want %s", i, sent[i], ref)
		}
	}
}

// The server identity-deduplicates two names for one Agent and reports the first:
// a one-target report for two refs is valid, dry run and apply alike (local F1).
func TestPurgeTombstonesIdAndURNOfOneAgentReportOnce3557(t *testing.T) {
	for _, apply := range []bool{false, true} {
		resp, args := clean3557(false, "null"), []string{"hrn:agent:acme.com:gone", "01a2786662057790be9c520786aec4d6"}
		if apply {
			resp, args = clean3557(true, `"aud1"`), append(args, "--apply")
		}
		r := exec3557(t, resp, args...)
		if r.err != nil || r.out == "" {
			t.Errorf("apply=%v: a valid one-target report for two names was refused: %v", apply, r.err)
		}
		if !strings.Contains(r.errOut, "targets reported: 1 (distinct refs supplied: 2)") || !strings.Contains(r.errOut, "same Agent") {
			t.Errorf("apply=%v: no note on stderr about the merged refs: %q", apply, r.errOut)
		}
	}
}

func TestPurgeTombstonesExplicitApplyFalseIsADryRun3557(t *testing.T) {
	r := exec3557(t, clean3557(false, "null"), "hrn:agent:acme.com:gone", "--apply=false")
	if r.err != nil || r.vars["apply"] != false {
		t.Fatalf("err=%v apply=%v", r.err, r.vars["apply"])
	}
}

func TestPurgeTombstonesInconsistentReportIsNotSuccess3557(t *testing.T) {
	cases := map[string]struct {
		resp string
		args []string
		want string
	}{
		"apply answered as dry run":                                {`{"data":{"purgeDeletedAgents":{"applied":false,"auditId":null,"leftInPlace":[],"notes":[],"targets":[]}}}`, []string{"--apply"}, "verify before retrying"},
		"dry run answered as applied":                              {clean3557(true, `"aud1"`), nil, "applied=true"},
		"no targets":                                               {`{"data":{"purgeDeletedAgents":{"applied":false,"auditId":null,"leftInPlace":[],"notes":[],"targets":[]}}}`, nil, "no targets"},
		"applied but contradicted keeps the audit id":              {strings.Replace(clean3557(true, `"aud-keep\u001b[31m"`), `"purgeable":true,"blockers":[]`, `"purgeable":true,"blockers":[{"kind":"WORKER","count":1}]`, 1), []string{"--apply"}, "reported audit id: aud-keep"},
		"applied=false with an audit id keeps it, claims no write": {strings.Replace(clean3557(false, `"aud-claim"`), `"purgeable":true,"blockers":[]`, `"purgeable":true,"blockers":[{"kind":"WORKER","count":1}]`, 1), []string{"--apply"}, "reported audit id: aud-claim"},
		"applied with a blank audit id":                            {clean3557(true, `"  "`), []string{"--apply"}, "audit id"},
		"applied without an audit id":                              {clean3557(true, "null"), []string{"--apply"}, "audit id"},
		"null removal count":                                       {strings.Replace(clean3557(false, "null"), `"removes":[{"kind":"AGENT","count":1}]`, `"removes":[null]`, 1), nil, "null removal count"},
		"applied with a refused target":                            {strings.Replace(clean3557(true, `"aud1"`), `"purgeable":true,"blockers":[]`, `"purgeable":false,"blockers":[{"kind":"WORKER","count":1}]`, 1), []string{"--apply"}, "refused target"},
		"an unrelated target":                                      {strings.Replace(clean3557(false, "null"), `"ref":"hrn:agent:acme.com:gone"`, `"ref":"hrn:agent:acme.com:other"`, 1), nil, "not asked for"},
		"a target reported twice":                                  {strings.Replace(clean3557(false, "null"), `"targets":[`, `"targets":[`+firstTarget3557+`,`, 1), nil, "twice"},
		"purgeable with blockers":                                  {strings.Replace(clean3557(false, "null"), `"blockers":[]`, `"blockers":[{"kind":"WORKER","count":1}]`, 1), nil, "contradicts"},
		"blocked with no blockers":                                 {strings.Replace(clean3557(false, "null"), `"purgeable":true`, `"purgeable":false`, 1), nil, "contradicts"},
		"empty removal kind":                                       {strings.Replace(clean3557(false, "null"), `"kind":"AGENT"`, `"kind":" "`, 1), nil, "no kind"},
		"negative removal count":                                   {strings.Replace(clean3557(false, "null"), `"count":1`, `"count":-1`, 1), nil, "negative"},
	}
	for name, c := range cases {
		refs := []string{"hrn:agent:acme.com:gone"}
		if len(c.args) > 0 && !strings.HasPrefix(c.args[0], "--") {
			refs = c.args
			c.args = nil
		}
		r := exec3557(t, c.resp, append(refs, c.args...)...)
		if r.err == nil || exitCodeFor(r.err) != 1 || !strings.Contains(r.err.Error(), c.want) || strings.Contains(r.err.Error(), "\x1b") || strings.Contains(r.err.Error(), "the apply wrote audit") || r.out != "" {
			t.Errorf("%s: exit=%d err=%v out=%q", name, exitCodeFor(r.err), r.err, r.out)
		}
	}
}

func TestPurgeTombstonesApplyRefusedJSONEnvelope3557(t *testing.T) {
	cases := map[string]struct{ ext, want string }{
		"two refs": {`{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"a","blockers":[{"kind":"WORKER","count":2},{"kind":"QUESTION","count":1}]},{"ref":"b","blockers":[{"kind":"APP_RUN","count":3}]}]}`,
			`{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"a","blockers":[{"kind":"WORKER","count":2},{"kind":"QUESTION","count":1}]},{"ref":"b","blockers":[{"kind":"APP_RUN","count":3}]}]}`},
		"empty list (a system memory could not be purged)": {`{"code":"AGENT_PURGE_REFUSED","refused":[]}`, `{"code":"AGENT_PURGE_REFUSED","refused":[]}`},
		"malformed list": {`{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"a","blockers":[{"kind":"WORKER","count":"x"}]}]}`,
			`{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"a","blockers":[{"kind":"WORKER","count":"x"}]}]}`},
		"not a list": {`{"code":"AGENT_PURGE_REFUSED","refused":"x"}`, `{"code":"AGENT_PURGE_REFUSED","refused":"x"}`},
		"missing":    {`{"code":"AGENT_PURGE_REFUSED"}`, `{"code":"AGENT_PURGE_REFUSED","refused":null}`},
	}
	for name, c := range cases {
		gql, _ := captureGraphQL(t, map[string]string{"PurgeDeletedAgents": `{"data":null,"errors":[{"message":"refused","extensions":` + c.ext + `}]}`})
		f, out := testFactory(t)
		errOut := &strings.Builder{}
		f.IOStreams.ErrOut = errOut
		root := NewRootCmd(f)
		root.SetArgs([]string{"admin", "purge-tombstones", "a", "b", "--apply", "--json", "--server", gql.URL})
		err := root.Execute()
		if exitCodeFor(err) != 5 {
			t.Errorf("%s: exit = %d (%v)", name, exitCodeFor(err), err)
			continue
		}
		_ = renderError(f, err)
		if errOut.String() != "" {
			t.Errorf("%s: the envelope belongs on stdout, stderr has %q", name, errOut.String())
		}
		var env struct {
			Code       int             `json:"code"`
			Extensions json.RawMessage `json:"extensions"`
		}
		var wrap struct {
			Error json.RawMessage `json:"error"`
		}
		doc := out.String()
		if e := json.Unmarshal([]byte(doc), &wrap); e != nil {
			t.Errorf("%s: stdout is not JSON: %v\n%s", name, e, doc)
			continue
		}
		if e := json.Unmarshal(wrap.Error, &env); e != nil {
			t.Errorf("%s: %v\n%s", name, e, doc)
			continue
		}
		var got, want any
		if e := json.Unmarshal(env.Extensions, &got); e != nil {
			t.Errorf("%s: no extensions in %s", name, doc)
			continue
		}
		if e := json.Unmarshal([]byte(c.want), &want); e != nil {
			t.Fatal(e)
		}
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(want)
		if env.Code != 5 || string(gb) != string(wb) {
			t.Errorf("%s: extensions not preserved unchanged:\n got %s\nwant %s", name, gb, wb)
		}
	}
}

func TestPurgeTombstonesRefusalDetailsMalformed3557(t *testing.T) {
	for name, ext := range map[string]string{
		"missing":      `{"code":"AGENT_PURGE_REFUSED"}`,
		"not a list":   `{"code":"AGENT_PURGE_REFUSED","refused":"x"}`,
		"no ref":       `{"code":"AGENT_PURGE_REFUSED","refused":[{"blockers":[{"kind":"WORKER","count":1}]}]}`,
		"fractional":   `{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"a","blockers":[{"kind":"WORKER","count":1.5}]}]}`,
		"no blockers":  `{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"a"}]}`,
		"empty kind":   `{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"a","blockers":[{"kind":" ","count":1}]}]}`,
		"blank ref":    `{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"  ","blockers":[{"kind":"WORKER","count":1}]}]}`,
		"string count": `{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"a","blockers":[{"kind":"WORKER","count":"2"}]}]}`,
	} {
		r := exec3557(t, `{"data":null,"errors":[{"message":"m","extensions":`+ext+`}]}`, "a", "--apply")
		if exitCodeFor(r.err) != 5 || !strings.Contains(r.err.Error(), "could not be read") || strings.Contains(r.err.Error(), "system memory") || strings.Contains(r.err.Error(), "\n  ") {
			t.Errorf("%s: exit=%d err=%v", name, exitCodeFor(r.err), r.err)
		}
	}
}

func TestPurgeTombstonesWriteFailureAfterApplyIsReported3557(t *testing.T) {
	gql, _ := captureGraphQL(t, map[string]string{"PurgeDeletedAgents": clean3557(true, `"aud1\u001b[31m"`)})
	f, _ := testFactory(t)
	f.IOStreams.Out = failingWriter3557{}
	root := NewRootCmd(f)
	root.SetArgs([]string{"admin", "purge-tombstones", "hrn:agent:acme.com:gone", "--apply", "--server", gql.URL})
	err := root.Execute()
	if err == nil || exitCodeFor(err) == 0 || !strings.Contains(err.Error(), "WAS applied") || !strings.Contains(err.Error(), "aud1") || strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("a failed write after an apply must be reported with the audit id: %v", err)
	}
}

type failingWriter3557 struct{}

func (failingWriter3557) Write([]byte) (int, error) { return 0, fmt.Errorf("disk full") }

// lateFailingWriter3557 takes everything up to and including the table, then fails
// on the trailing lines: the failure comes after the table's own flush.
type lateFailingWriter3557 struct{}

func (lateFailingWriter3557) Write(p []byte) (int, error) {
	if strings.HasPrefix(string(p), "note:") {
		return 0, fmt.Errorf("disk full")
	}
	return len(p), nil
}

func TestPurgeTombstonesLateWriteFailureIsReported3557(t *testing.T) {
	resp := strings.Replace(clean3557(true, `"aud1"`), `"notes":[]`, `"notes":["a note"]`, 1)
	gql, _ := captureGraphQL(t, map[string]string{"PurgeDeletedAgents": resp})
	f, _ := testFactory(t)
	f.IOStreams.Out = lateFailingWriter3557{}
	root := NewRootCmd(f)
	root.SetArgs([]string{"admin", "purge-tombstones", "hrn:agent:acme.com:gone", "--apply", "--server", gql.URL})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "WAS applied") {
		t.Fatalf("a write that fails after the table must be reported: %v", err)
	}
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

// A server string (a ref echoed back) reaches a terminal: control characters are
// neutralised in the text rendering and in the refusal text, never printed raw.
func TestPurgeTombstonesTerminalSafeText3557(t *testing.T) {
	evil := `hrn:agent:acme.com:x\u001b[31mRED`
	dry := strings.Replace(clean3557(false, "null"), `"ref":"hrn:agent:acme.com:gone"`, `"ref":"`+evil+`"`, 1)
	dry = strings.Replace(dry, `"purgeable":true,"blockers":[]`, `"purgeable":false,"blockers":[{"kind":"WORKER","count":1}]`, 1)
	r := exec3557(t, dry, "hrn:agent:acme.com:x\x1b[31mRED")
	if exitCodeFor(r.err) != 5 || !strings.Contains(r.out, "RED") || !strings.Contains(r.out, "WORKER") {
		t.Fatalf("the report was not rendered: exit=%d out=%q err=%v", exitCodeFor(r.err), r.out, r.err)
	}
	if strings.Contains(r.out, "\x1b") || (r.err != nil && strings.Contains(r.err.Error(), "\x1b")) {
		t.Errorf("a control character reached the terminal text: %q / %v", r.out, r.err)
	}
	resp := `{"data":null,"errors":[{"message":"m","extensions":{"code":"AGENT_PURGE_REFUSED","refused":[{"ref":"` + evil + `","blockers":[{"kind":"WO\u001b[0mRKER","count":1}]}]}}]}`
	r = exec3557(t, resp, "a", "--apply")
	if r.err == nil || strings.Contains(r.err.Error(), "\x1b") || !strings.Contains(r.err.Error(), "AGENT_PURGE_REFUSED") {
		t.Errorf("refusal text: %v", r.err)
	}
}

// Every server string in the text report is neutralised, not only the ref: notes,
// leftInPlace lines, the audit id and the kinds (security F1).
func TestPurgeTombstonesEveryFieldTerminalSafe3557(t *testing.T) {
	bad := func(m string) string { return `\u001b[31m` + m + `\r\nforged: line\u202e` }
	ref := "hrn:agent:acme.com:a"
	resp := `{"data":{"purgeDeletedAgents":{"applied":true,"auditId":"` + bad("AUDITMARK") + `","leftInPlace":["` + bad("LEFTMARK") + `"],"notes":["` + bad("NOTEMARK") + `"],
	 "targets":[{"ref":"` + ref + `","agentId":"a1","agentUrn":null,"systemMemoryId":null,"systemMemoryUrn":null,"purgeable":true,"blockers":[],"removes":[{"kind":"` + bad("KINDMARK") + `","count":1}]}]}}}`
	r := exec3557(t, resp, ref, "--apply")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !strings.Contains(r.out, "Applied") || !strings.Contains(r.out, "note:") || !strings.Contains(r.out, "left in place:") {
		t.Fatalf("the report was not rendered:\n%q", r.out)
	}
	for _, m := range []string{"AUDITMARK", "LEFTMARK", "NOTEMARK", "KINDMARK"} {
		if !strings.Contains(r.out, m) {
			t.Errorf("the %s value was not rendered:\n%q", m, r.out)
		}
	}
	for _, c := range []string{"\x1b", "\r", "\u202e"} {
		if strings.Contains(r.out, c) {
			t.Errorf("raw %q reached the terminal:\n%q", c, r.out)
		}
	}
	for _, line := range strings.Split(r.out, "\n") {
		if strings.HasPrefix(line, "forged:") {
			t.Errorf("a server string forged a line: %q", line)
		}
	}
}
