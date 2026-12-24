package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4300, the command table: a fake server answers the named mutation with
// HTTP 500, INTERNAL_SERVER_ERROR and a requestId. Each row asserts exit 1, the
// request id, serverCode in --json, and the command's own unknown-outcome text.

type faultRow4300 struct {
	name string
	// failing is the one mutation that fails; ok answers every other operation.
	failing string
	ok      map[string]string
	stdin   string
	args    []string
	want    []string // every one must appear in the error text plus stderr
	// partialJSON marks a command that, with --json, prints its partial-success
	// result on stdout instead of an error envelope (agent create --install-into
	// has its own pin of install.status; a USE client's signingRequest is null).
	partialJSON bool
	// shared marks a row whose text is the shared internal-fault message itself
	// (chat), so it legitimately carries the shared unknown-outcome sentence.
	shared bool
}

func runFaultRow4300(t *testing.T, row faultRow4300) {
	t.Helper()
	s := newOpServer(t, func(op string) (int, string) {
		if op == row.failing {
			return 500, fault4300Envelope
		}
		if body, found := row.ok[op]; found {
			return 200, body
		}
		return 0, ""
	})
	f, out := testFactory(t)
	f.IOStreams.In = strings.NewReader(row.stdin)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{}, row.args...), "--server", s.url))
	err := root.Execute()
	if err == nil {
		t.Fatalf("%s: want a failure, got success; out %q", row.name, out)
	}
	if got := exitCodeFor(err); got != exitcode.Error {
		t.Errorf("%s: exit %d, want 1 (#898): %v", row.name, got, err)
	}
	text := err.Error() + "\n" + errOut.String()
	if !strings.Contains(text, fault4300ID) {
		t.Errorf("%s: the request id is gone: %q", row.name, text)
	}
	for _, w := range row.want {
		if !strings.Contains(text, w) {
			t.Errorf("%s: missing %q in %q", row.name, w, text)
		}
	}
	if !row.shared {
		assertWordedOnce4331(t, row, text)
	}
	if row.partialJSON {
		// The partial-success result owns stdout, so the fault's serverCode and
		// request id are read off the returned error's chain (cli#4331).
		fault, ok := api.InternalFaultOf(err)
		if !ok || fault.ServerCode != "INTERNAL_SERVER_ERROR" || fault.RequestID != fault4300ID {
			t.Errorf("%s: the fault is gone from the error chain: %+v (found %v)", row.name, fault, ok)
		}
		return
	}
	assertFaultEnvelope4300(t, row)
}

// assertWordedOnce4331: a command that words its own unknown outcome wraps the
// UNMARKED fault message; the shared "may have been applied: verify the current
// state before retrying" sentence would double the claim and contradict the
// command's own recovery step (cli#4331).
func assertWordedOnce4331(t *testing.T, row faultRow4300, text string) {
	t.Helper()
	if n := strings.Count(text, "may have been applied"); n > 1 {
		t.Errorf("%s: the unknown outcome is claimed %d times: %q", row.name, n, text)
	}
	if strings.Contains(text, api.OutcomeUnknownSentence) {
		t.Errorf("%s: the shared sentence leaked into the command's own wording: %q", row.name, text)
	}
}

// assertFaultEnvelope4300 runs the row again with --json and reads the error
// envelope: the fault's serverCode and requestId must survive the command's
// own wording (the issue's acceptance: a rebuilt message that drops the cause
// chain loses both).
func assertFaultEnvelope4300(t *testing.T, row faultRow4300) {
	t.Helper()
	s := newOpServer(t, func(op string) (int, string) {
		if op == row.failing {
			return 500, fault4300Envelope
		}
		if body, found := row.ok[op]; found {
			return 200, body
		}
		return 0, ""
	})
	f, out := testFactory(t)
	f.IOStreams.In = strings.NewReader(row.stdin)
	f.IOStreams.ErrOut = &strings.Builder{}
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{}, row.args...), "--server", s.url, "--json"))
	err := root.Execute()
	if err == nil {
		t.Fatalf("%s --json: want a failure", row.name)
	}
	renderError(f, err)
	var env struct {
		Error map[string]any `json:"error"`
	}
	if e := json.Unmarshal([]byte(out.String()), &env); e != nil {
		t.Fatalf("%s --json: envelope: %v\n%q", row.name, e, out.String())
	}
	if env.Error["serverCode"] != "INTERNAL_SERVER_ERROR" || env.Error["requestId"] != fault4300ID {
		t.Errorf("%s --json: serverCode/requestId lost from the envelope: %v\n%s", row.name, env.Error, out.String())
	}
}

func TestCommandTableInternalFaultUnknownOutcome4300(t *testing.T) {
	rows := []faultRow4300{
		{name: "app update dark window", failing: "SetAppTeamDarkWindow",
			args: []string{"app", "update", appRef1058, "--team-dark-window-seconds", "900", "--yes"},
			want: []string{"app update outcome unknown", "read the App back"}},
		{name: "app update after the window", failing: "UpdateApp",
			ok:   map[string]string{"SetAppTeamDarkWindow": darkWindowOK3912},
			args: []string{"app", "update", appRef1058, "--team-dark-window-seconds", "900", "--name", "Desk", "--yes"},
			want: []string{"app update outcome unknown", "read the App back"}},
		{name: "node restore", failing: "RestoreNode",
			args: []string{"node", "restore", recNodeURN},
			want: []string{"The restore may have been applied: verify with"}},
		{name: "ha create", failing: "CreateHomeAssistantInstance", stdin: haToken231 + "\n",
			args: append(append([]string{"ha"}, haCreateArgs231...), "--token-file", "-"),
			want: []string{"outcome unknown (sent once, not retried; run `amalit ha list --org <org>` to see whether it applied before retrying): "}},
		{name: "ha update", failing: "UpdateHomeAssistantInstance",
			args: []string{"ha", "update", "ha1", "--name", "Cabin"},
			want: []string{"outcome unknown (sent once, not retried; run `amalit ha get <instance-id>` to see whether it applied before retrying): "}},
		{name: "ha rm", failing: "DeleteHomeAssistantInstance",
			args: []string{"ha", "rm", "ha1", "--yes"},
			want: []string{"outcome unknown (sent once, not retried; run `amalit ha get <instance-id>` to see whether it applied before retrying): "}},
		{name: "secret client issue", failing: "IssueSecretReadClient",
			args: []string{"secret", "client", "issue", "s1", "--reason", "r"},
			want: []string{"; a pending read client may exist: check `amalit secret client list` before issuing again"}},
		{name: "secret client issue USE, signing request", failing: "TeamRequestGrantSignature",
			ok:          map[string]string{"IssueSecretReadClient": clientIssued2631},
			args:        []string{"secret", "client", "issue", "s1", "--reason", "r", "--mode", "USE", "--binding-prefix", "https://api.example.com/", "--binding-header", "Authorization", "--app-holder"},
			partialJSON: true,
			want:        []string{"a signing request may exist"}},
		{name: "agent compile", failing: "CompileAgentBootPrompt",
			args: []string{"agent", "compile", "a1"},
			want: []string{"the outcome is unknown", "check the compiled node"}},
		{name: "app agent compile", failing: "CompileAppAgentBootPrompt",
			args: []string{"app", "agent", "compile", appRef1058, "a1"},
			want: []string{"the outcome is unknown", "check the compiled node"}},
		{name: "team worker compile", failing: "CompileWorkerBootPrompt",
			ok:   map[string]string{"GetWorkerInApp": `{"data":{"worker":` + irisWorkerJSON + `}}`},
			args: []string{"team", "worker", "compile", "w1", "--app", appRef1058},
			want: []string{"the outcome is unknown", "check the compiled node"}},
		{name: "chat turn", failing: "RunChatTurn", args: ct3671TurnArgs(),
			shared: true, want: []string{ct3688Hint}},
		{name: "chat judge", failing: "JudgeChatReply", args: ct3671JudgeArgs(),
			shared: true, want: []string{ct3688Hint}},
		{name: "agent clone", failing: "CloneAgentWithGrantReport",
			args: []string{"agent", "clone", "source-alias", "--to", "target-org"},
			want: []string{"clone outcome unknown", "check the target organization's Agents"}},
		{name: "agent create --install-into", failing: "InstallAgentIntoApp",
			ok:          map[string]string{"CreateAgent": `{"data":{"createAgent":` + agentJSON + `}}`},
			args:        []string{"agent", "create", "--org", "acme.com", "--name", "Support Bot", "--install-into", "hrn:app:acme.com:eng-team"},
			partialJSON: true,
			want:        []string{"UNKNOWN", "do not re-run `agent create`"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) { runFaultRow4300(t, row) })
	}
}

// agent create --install-into: --json reports install.status "unknown", not
// "failed", and the advice is to look before acting, never `app agent add`.
func TestInstallIntoInternalFaultIsUnknownInJSON4300(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		switch op {
		case "CreateAgent":
			return 200, `{"data":{"createAgent":` + agentJSON + `}}`
		case "InstallAgentIntoApp":
			return 500, fault4300Envelope
		}
		return 0, ""
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"agent", "create", "--org", "acme.com", "--name", "Support Bot", "--install-into", "hrn:app:acme.com:eng-team", "--json", "--server", s.url})
	err := root.Execute()
	if err == nil || exitCodeFor(err) != exitcode.Error {
		t.Fatalf("want exit 1, got %v", err)
	}
	var dto struct {
		Install struct{ Status string }
	}
	if e := json.Unmarshal([]byte(out.String()), &dto); e != nil || dto.Install.Status != "unknown" {
		t.Fatalf("install.status = %q (%v), want unknown: %s", dto.Install.Status, e, out)
	}
	if strings.Contains(err.Error(), "Finish with: amalit app agent add") {
		t.Errorf("must not advise installing blind after an unknown outcome: %v", err)
	}
}

// spec supersede: the successor create ends in an internal fault. Same unknown
// outcome as a lost create (the replacement may exist), exit 1 kept, the check
// steps named, and nothing written after it.
func TestSpecSupersedeInternalFaultOnCreateNamesTheReconciliation4300(t *testing.T) {
	scan := `{"data":{"nodes":[` + specNodeList("msg", `["spec","p1"]`) + `,` + specNodeList("msg:010", `["spec","p1"]`) + `,` + specNodeList("msg:010:02", `["spec","p1"]`) + `]}}`
	responses := map[string]string{
		"ResolveUrn":         resolveSpecJSON,
		"GetSpecNodeForEdit": forEditFixture(`{"data":{"node":` + cleanSpecDetail + `}}`),
		"NodeBatch":          specLintRawBodyStub(cleanSpecDetail),
		"FindNodes":          scan,
	}
	var after []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string        `json:"operationName"`
			Variables     findNodesVars `json:"variables"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		if body.OperationName == "CreateSpecNode" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(fault4300Envelope))
			return
		}
		if body.OperationName == "RetireSpec" {
			after = append(after, body.OperationName)
		}
		_, _ = w.Write([]byte(translateFindNodesAt(body.Variables.Offset, body.OperationName, responses[body.OperationName])))
	}))
	defer srv.Close()
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"spec", "supersede", "msg:010:02", "-m", specMem, "--title", "W2 v2", "--yes", "--server", srv.URL})
	err := root.Execute()
	if err == nil || exitCodeFor(err) != exitcode.Error {
		t.Fatalf("want exit 1, got %v", err)
	}
	for _, want := range []string{fault4300ID, "may have been created", "amalit spec get <replacement>", "do NOT rerun as-is", "no retirement was requested"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message must contain %q; got %v", want, err)
		}
	}
	if len(after) != 0 {
		t.Errorf("nothing may be written after the unknown create: %v", after)
	}
}
