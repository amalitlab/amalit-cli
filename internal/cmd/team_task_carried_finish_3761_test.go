package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cli#3761 (hadron-server#3672 / #6637, cor:agt:050:08, ruling 0241): a worker of the task's App that is not the
// assignee may finish a task assigned to a PERSON by quoting that person's words. `team task finish
// --carried-words` sends them; the task keeps the words and the carrying worker, and both show on the finish
// receipt and on `team task get`. The words go in their own operations (AgentTaskFinishCarried,
// AgentTaskCarried), never in the shared task fields, so an older server keeps every ordinary read and finish.

const (
	// Kept exactly as given: leading and trailing blanks and the newline are the person's, not the CLI's to trim.
	words3761 = "  Ship it, but not before the Friday freeze.\n  - Ana  "
	// An older server refuses the finish before it runs. hadron-server conceals the field on every variable-coercion
	// failure (the fixed text below, cli#3352); a plain GraphQL server names it. Both are an older server.
	oldFinish3761          = `{"data":null,"errors":[{"message":"Variable \"$result\" got invalid value { outcome: \"succeeded\", carriedWords: \"x\" }; Field \"carriedWords\" is not defined by type \"AgentTaskResultInput\".","extensions":{"code":"BAD_USER_INPUT"}}]}`
	oldFinishConcealed3761 = `{"data":null,"errors":[{"message":"Invalid GraphQL variable input.","extensions":{"code":"BAD_USER_INPUT"}}]}`
	oldRead3761            = `{"data":null,"errors":[{"message":"Cannot query field \"carriedWords\" on type \"AgentTaskResult\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
)

func refusal3761(code, message string) string {
	return `{"data":null,"errors":[{"message":` + jsonString3761(message) + `,"extensions":{"code":"` + code + `"}}]}`
}

func jsonString3761(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// carriedParty3761 is the worker the server says carried the words.
const carriedParty3761 = `{"id":"wkr9","kind":"WORKER","name":"Rufus","urn":"hrn:worker:acme.com:eng:rufus"}`

// carriedFinish3761 is the carried finish as the server answers it: the task's usual fields and, beside them, the
// words and the carrier.
func carriedFinish3761(t *testing.T) string {
	t.Helper()
	var task map[string]any
	if err := json.Unmarshal([]byte(finishedTaskFieldsJSON), &task); err != nil {
		t.Fatal(err)
	}
	var by map[string]any
	if err := json.Unmarshal([]byte(carriedParty3761), &by); err != nil {
		t.Fatal(err)
	}
	task["carried"] = map[string]any{"carriedWords": words3761, "carriedBy": by}
	b, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func carriedRead3761(words *string, by string) string {
	w := "null"
	if words != nil {
		w = jsonString3761(*words)
	}
	return `{"data":{"agentTask":{"id":"task1","result":{"carriedWords":` + w + `,"carriedBy":` + by + `}}}}`
}

func ops3761(calls *[]attnCall) []string {
	var ops []string
	for _, c := range *calls {
		// TeamAppIdentity is the scope line's decorating read, not part of the finish.
		if c.Op != "TeamAppIdentity" {
			ops = append(ops, c.Op)
		}
	}
	return ops
}

func hasOp3761(calls *[]attnCall, op string) bool {
	for _, c := range *calls {
		if c.Op == op {
			return true
		}
	}
	return false
}

func finishResult3761(t *testing.T, calls *[]attnCall, op string) map[string]any {
	t.Helper()
	for _, c := range *calls {
		if c.Op == op {
			res, _ := c.Vars["result"].(map[string]any)
			if res == nil {
				t.Fatalf("%s sent no result: %v", op, c.Vars)
			}
			return res
		}
	}
	t.Fatalf("no %s call; ops were %v", op, ops3761(calls))
	return nil
}

// A pending task assigned to a person is started and finished in the one act the server defines, so the CLI sends
// the finish alone: it must not ask for a start first (the server's own words: a pending task is started and
// finished in that one act, both events naming the carrier).
func TestTaskFinishCarriedWordsSendsThePersonsWordsAloneAndExactly3761(t *testing.T) {
	r := taskResponses()
	r["AgentTaskFinishCarried"] = `{"data":{"finishAgentTask":` + carriedFinish3761(t) + `}}`
	calls, out, err := runTeamTask(t, r, "team", "task", "finish", "task1", "--outcome", "succeeded", "--summary", "approved", "--carried-words", words3761)
	if err != nil {
		t.Fatalf("a carried finish: %v\n%s", err, out)
	}
	res := finishResult3761(t, calls, "AgentTaskFinishCarried")
	if res["carriedWords"] != words3761 {
		t.Errorf("the words were not sent exactly as given: %q", res["carriedWords"])
	}
	if res["outcome"] != "succeeded" || res["summary"] != "approved" {
		t.Errorf("the rest of the result changed: %v", res)
	}
	for _, op := range []string{"AgentTaskStart", "AgentTaskFinish", "AgentTaskGet"} {
		if hasOp3761(calls, op) {
			t.Errorf("a carried finish of a pending task is one call; %s was also sent (ops %v)", op, ops3761(calls))
		}
	}
	for _, want := range []string{"finished task", "carried by", "Rufus", "Ship it, but not before the Friday freeze.", "- Ana"} {
		if !strings.Contains(out, want) {
			t.Errorf("the receipt lacks %q:\n%s", want, out)
		}
	}
}

func TestTaskFinishCarriedJSONShowsTheWordsAndTheCarrier3761(t *testing.T) {
	r := taskResponses()
	r["AgentTaskFinishCarried"] = `{"data":{"finishAgentTask":` + carriedFinish3761(t) + `}}`
	_, out, err := runTeamTask(t, r, "team", "task", "finish", "task1", "--outcome", "succeeded", "--carried-words", words3761, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result struct {
			Outcome      string `json:"outcome"`
			CarriedWords string `json:"carriedWords"`
			CarriedBy    struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"carriedBy"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if env.Result.CarriedWords != words3761 || env.Result.CarriedBy.Name != "Rufus" || env.Result.CarriedBy.Kind != "WORKER" || env.Result.Outcome != "succeeded" {
		t.Errorf("--json lacks the words or the carrier: %+v\n%s", env.Result, out)
	}
}

// Missing or blank words are refused before any request: an empty quotation is no quotation (the server refuses it
// too, but only after a round trip, and as the same TASK_NOT_ASSIGNEE it gives a stranger).
func TestTaskFinishCarriedWordsBlankIsRefusedBeforeAnyRequest3761(t *testing.T) {
	for name, words := range map[string]string{"empty": "", "spaces": "   ", "newlines and tabs": " \n\t\r\n ", "a byte order mark": "\ufeff", "no-break and em spaces": "\u00a0\u2003", "line separators": "\u2028\u2029"} {
		t.Run(name, func(t *testing.T) {
			calls, _, err := runTeamTask(t, taskResponses(), "team", "task", "finish", "task1", "--outcome", "succeeded", "--carried-words", words)
			if err == nil || exitCodeFor(err) != 2 {
				t.Fatalf("want a usage refusal (exit 2), got %v", err)
			}
			if !strings.Contains(err.Error(), "--carried-words") {
				t.Errorf("the refusal does not name the flag: %v", err)
			}
			for _, op := range []string{"AgentTaskFinish", "AgentTaskFinishCarried", "AgentTaskStart"} {
				if hasOp3761(calls, op) {
					t.Errorf("a blank quotation reached the server (%s)", op)
				}
			}
		})
	}
}

// Findings go through their own operation (AgentTaskFinishWithFindings), which has no carriedWords input; a carried
// finish that also carries findings is not offered, and says so before anything is sent.
func TestTaskFinishCarriedWordsCannotCarryFindingsYet3761(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f.json")
	if err := os.WriteFile(file, []byte(`[{"severity":"P3","text":"x"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	calls, _, err := runTeamTask(t, taskResponses(), "team", "task", "finish", "task1", "--outcome", "succeeded", "--carried-words", "ok", "--findings-file", file)
	if err == nil || exitCodeFor(err) != 2 || !strings.Contains(err.Error(), "--findings-file") {
		t.Fatalf("want exit 2 naming --findings-file, got %v", err)
	}
	for _, op := range []string{"AgentTaskFinish", "AgentTaskFinishCarried", "AgentTaskFinishWithFindings"} {
		if hasOp3761(calls, op) {
			t.Errorf("a refused combination reached the server (%s)", op)
		}
	}
}

// A finish without the flag sends what it sends today: the same operation, and no carriedWords key.
func TestTaskFinishWithoutCarriedWordsIsUnchanged3761(t *testing.T) {
	calls, _, err := runTeamTask(t, taskResponses(), "team", "task", "finish", "task1", "--outcome", "succeeded", "--summary", "done")
	if err != nil {
		t.Fatal(err)
	}
	res := finishResult3761(t, calls, "AgentTaskFinish")
	if _, present := res["carriedWords"]; present {
		t.Errorf("an ordinary finish sent carriedWords: %v", res)
	}
	if hasOp3761(calls, "AgentTaskFinishCarried") {
		t.Errorf("an ordinary finish used the carried operation (ops %v)", ops3761(calls))
	}
}

// The server's refusals keep their codes: not the assignee and not a person's task exit 8; a blocked task exit 5;
// the assignee giving words exit 2. The refusal for a stranger names the way through (the words), so the page no
// longer says "assignee only" without the exception.
func TestTaskFinishCarriedRefusalsKeepTheirCodes3761(t *testing.T) {
	for name, tc := range map[string]struct {
		code, message string
		exit          int
		args          []string
	}{
		"a task assigned to a worker": {"TASK_NOT_ASSIGNEE", "Only the assignee may finish this task", 8, []string{"--carried-words", "ok"}},
		"a blocked task":              {"TASK_BLOCKED", "The task is blocked by 1 open task", 5, []string{"--carried-words", "ok"}},
		"the assignee giving words":   {"BAD_USER_INPUT", "carriedWords is refused from the assignee", 2, []string{"--carried-words", "ok"}},
		"no words, not the assignee":  {"TASK_NOT_ASSIGNEE", "Only the assignee may finish this task", 8, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := taskResponses()
			r["AgentTaskFinishCarried"] = refusal3761(tc.code, tc.message)
			r["AgentTaskFinish"] = refusal3761(tc.code, tc.message)
			argv := append([]string{"team", "task", "finish", "task1", "--outcome", "succeeded"}, tc.args...)
			_, _, err := runTeamTask(t, r, argv...)
			if err == nil || exitCodeFor(err) != tc.exit {
				t.Fatalf("want exit %d, got %v", tc.exit, err)
			}
			if !strings.Contains(err.Error(), tc.code) {
				t.Errorf("the server's code was lost: %v", err)
			}
			// The way through is named to a finish that did not use it, and only to that one (#4251).
			if tc.code == "TASK_NOT_ASSIGNEE" && strings.Contains(err.Error(), "--carried-words") != (tc.args == nil) {
				t.Errorf("the hint to --carried-words is wrong for args %v: %v", tc.args, err)
			}
		})
	}
}

// Against a server without the field a carried finish fails clearly and finishes nothing, while an ordinary
// finish and every ordinary read go on working.
func TestTaskFinishCarriedAgainstAnOlderServerFailsClearly3761(t *testing.T) {
	r := taskResponses()
	r["AgentTaskFinishCarried"] = oldFinish3761
	_, _, err := runTeamTask(t, r, "team", "task", "finish", "task1", "--outcome", "succeeded", "--carried-words", "ok")
	if err == nil || exitCodeFor(err) != 2 {
		t.Fatalf("want a usage refusal (exit 2), got %v", err)
	}
	for _, want := range []string{"carried", "released after", "2026-12-15", "nothing was finished"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal lacks %q: %v", want, err)
		}
	}
	// The same server finishes an ordinary task as before.
	calls, out, err := runTeamTask(t, r, "team", "task", "finish", "task1", "--outcome", "succeeded")
	if err != nil || !hasOp3761(calls, "AgentTaskFinish") || !strings.Contains(out, "finished task") {
		t.Errorf("an ordinary finish against that server: %v\n%s", err, out)
	}
}

// The concealed answer (cli#3352) names no input, so the refusal must not claim the server is old (#4251): it says
// the server named nothing, points at --carried-words as one possible cause, and still finishes nothing.
func TestTaskFinishCarriedConcealedRefusalDoesNotClaimAnOldServer4251(t *testing.T) {
	r := taskResponses()
	r["AgentTaskFinishCarried"] = oldFinishConcealed3761
	_, _, err := runTeamTask(t, r, "team", "task", "finish", "task1", "--outcome", "succeeded", "--carried-words", "ok")
	if err == nil || exitCodeFor(err) != 2 {
		t.Fatalf("want a usage refusal (exit 2), got %v", err)
	}
	for _, want := range []string{"--carried-words", "released after", "2026-12-15", "nothing was finished", "without naming it"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "does not support") {
		t.Errorf("the concealed refusal claims the server is old: %v", err)
	}
	calls, out, err := runTeamTask(t, r, "team", "task", "finish", "task1", "--outcome", "succeeded")
	if err != nil || !hasOp3761(calls, "AgentTaskFinish") || !strings.Contains(out, "finished task") {
		t.Errorf("an ordinary finish against that server: %v\n%s", err, out)
	}
}

// A refusal that is neither of the two is not read as an old server.
func TestTaskFinishCarriedOtherRefusalIsNotAnOldServer3761(t *testing.T) {
	r := taskResponses()
	r["AgentTaskFinishCarried"] = refusal3761("TASK_NOT_ASSIGNEE", "Only the assignee may finish this task")
	_, _, err := runTeamTask(t, r, "team", "task", "finish", "task1", "--outcome", "succeeded", "--carried-words", "ok")
	if err == nil || exitCodeFor(err) != 8 || strings.Contains(err.Error(), "released after") {
		t.Errorf("a real refusal was read as an old server: %v", err)
	}
}

// ---- the task read ----------------------------------------------------------

func TestTaskGetShowsTheWordsAndTheCarrier3761(t *testing.T) {
	r := taskResponses()
	r["AgentTaskGet"] = `{"data":{"agentTask":` + finishedTaskFieldsJSON + `}}`
	w := words3761
	r["AgentTaskCarried"] = carriedRead3761(&w, carriedParty3761)
	_, out, err := runTeamTask(t, r, "team", "task", "get", "task1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"carried by", "Rufus", "Ship it, but not before the Friday freeze.", "- Ana"} {
		if !strings.Contains(out, want) {
			t.Errorf("task get lacks %q:\n%s", want, out)
		}
	}
	_, jout, err := runTeamTask(t, r, "team", "task", "get", "task1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result struct {
			CarriedWords string `json:"carriedWords"`
			CarriedBy    struct {
				Name string `json:"name"`
			} `json:"carriedBy"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(jout), &env); err != nil {
		t.Fatalf("%v\n%s", err, jout)
	}
	if env.Result.CarriedWords != words3761 || env.Result.CarriedBy.Name != "Rufus" {
		t.Errorf("--json lacks the words or the carrier: %+v\n%s", env.Result, jout)
	}
}

// A task that was not finished by a carrier reads as it always did: no carried line, and no carried key in --json.
func TestTaskGetOfAnOrdinaryFinishIsUnchanged3761(t *testing.T) {
	r := taskResponses()
	r["AgentTaskGet"] = `{"data":{"agentTask":` + finishedTaskFieldsJSON + `}}`
	r["AgentTaskCarried"] = carriedRead3761(nil, "null")
	_, out, err := runTeamTask(t, r, "team", "task", "get", "task1")
	if err != nil || strings.Contains(out, "carried") {
		t.Errorf("an ordinary finish shows carried text (err %v):\n%s", err, out)
	}
	_, jout, err := runTeamTask(t, r, "team", "task", "get", "task1", "--json")
	if err != nil || strings.Contains(jout, "carried") {
		t.Errorf("an ordinary finish has carried keys in --json (err %v):\n%s", err, jout)
	}
}

// A task with no result has nothing to ask about: the narrow read is not sent.
func TestTaskGetOfAnUnfinishedTaskMakesNoCarriedRead3761(t *testing.T) {
	calls, _, err := runTeamTask(t, taskResponses(), "team", "task", "get", "task1")
	if err != nil {
		t.Fatal(err)
	}
	if hasOp3761(calls, "AgentTaskCarried") {
		t.Errorf("a task with no result asked for carried words (ops %v)", ops3761(calls))
	}
}

// An older server cannot have a carried finish, so the read it refuses by validation is no failure: the ordinary
// read still prints, exit 0. A different refusal is not swallowed.
func TestTaskGetAgainstAnOlderServerStillReads3761(t *testing.T) {
	r := taskResponses()
	r["AgentTaskGet"] = `{"data":{"agentTask":` + finishedTaskFieldsJSON + `}}`
	r["AgentTaskCarried"] = oldRead3761
	_, out, err := runTeamTask(t, r, "team", "task", "get", "task1")
	if err != nil {
		t.Fatalf("an older server must not break task get: %v", err)
	}
	if !strings.Contains(out, "Fix the flaky CI build") || strings.Contains(out, "carried") {
		t.Errorf("the ordinary read is not what it was:\n%s", out)
	}
	r["AgentTaskCarried"] = refusal3761("FORBIDDEN", "Forbidden")
	_, _, err = runTeamTask(t, r, "team", "task", "get", "task1")
	if err == nil || exitCodeFor(err) != 8 {
		t.Errorf("a real refusal of the narrow read was swallowed: %v", err)
	}
}

// The words are the person's, so a receipt and a read must neutralise what a terminal would act on (ESC, CSI, a
// huge quotation) and cope with a carrier the server did not name; --json keeps the words exactly (#4251).
func TestCarriedWordsAreTerminalSafeOnTheReceiptAndTheRead4251(t *testing.T) {
	evil := "ok\x1b[31mred\x1b]0;title\x07 \u009b31m" + strings.Repeat("x", 30000)
	for name, by := range map[string]string{"carrier with no name": `{"id":"wkr9","kind":"WORKER","name":null,"urn":null}`, "no carrier": `null`} {
		t.Run(name, func(t *testing.T) {
			r := taskResponses()
			r["AgentTaskGet"] = `{"data":{"agentTask":` + finishedTaskFieldsJSON + `}}`
			r["AgentTaskCarried"] = carriedRead3761(&evil, by)
			_, out, err := runTeamTask(t, r, "team", "task", "get", "task1")
			if err != nil {
				t.Fatal(err)
			}
			if strings.ContainsAny(out, "\x1b\x07\u009b") {
				t.Errorf("a control character (ESC, BEL or the 8-bit CSI U+009B) reached the terminal:\n%q", out[:min(len(out), 200)])
			}
			if len(out) > 25000 {
				t.Errorf("the quotation was not bounded: %d bytes", len(out))
			}
			if !strings.Contains(out, "carried by") {
				t.Errorf("no carried line:\n%.300s", out)
			}
		})
	}
	r := taskResponses()
	r["AgentTaskGet"] = `{"data":{"agentTask":` + finishedTaskFieldsJSON + `}}`
	r["AgentTaskCarried"] = carriedRead3761(&evil, carriedParty3761)
	_, jout, err := runTeamTask(t, r, "team", "task", "get", "task1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result struct {
			CarriedWords string `json:"carriedWords"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(jout), &env); err != nil {
		t.Fatalf("--json is not JSON: %v", err)
	}
	if env.Result.CarriedWords != evil {
		t.Errorf("--json did not keep the words exactly:\n got  %.120q (%d bytes)\n want %.120q (%d bytes)", env.Result.CarriedWords, len(env.Result.CarriedWords), evil, len(evil))
	}
}

// What the server does not call blank is sent as given: U+0085 is white space to Go and not to JavaScript's trim
// (the server's carriedWordsInput trims with value.trim()). The value on the wire is the untrimmed one.
func TestTaskFinishCarriedWordsOnlyServerBlankIsRefused4251(t *testing.T) {
	r := taskResponses()
	r["AgentTaskFinishCarried"] = `{"data":{"finishAgentTask":` + carriedFinish3761(t) + `}}`
	calls, _, err := runTeamTask(t, r, "team", "task", "finish", "task1", "--outcome", "succeeded", "--carried-words", "\u0085")
	if err != nil || !hasOp3761(calls, "AgentTaskFinishCarried") {
		t.Fatalf("a word the server does not call blank was refused: %v", err)
	}
	if got := finishResult3761(t, calls, "AgentTaskFinishCarried")["carriedWords"]; got != "\u0085" {
		t.Errorf("the words were not sent untrimmed: %q", got)
	}
}

// ---- the help ---------------------------------------------------------------

func TestTaskFinishHelpStatesTheCarriedFinish3761(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "task", "finish", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(out.String()), " ")
	for name, want := range map[string]string{
		"the exception to assignee only": "its assignee only, except that a worker of the task's App may finish a task assigned to a person by quoting that person's words with --carried-words.",
		"the flag":                       "--carried-words",
		"kept exactly, required":         "The words are kept exactly as given and are required: blank is refused before anything is sent.",
		"a pending task is one act":      "A pending task is started and finished in that one act; a blocked one exits 5.",
		"the server floor":               "needs a server released after the carried finish merged (2026-12-15)",
		"no findings with it":            "--carried-words cannot be combined with --findings-file",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("%s: help lacks %q:\n%s", name, want, out.String())
		}
	}
	if strings.Contains(help, "its assignee only. FINISHED") {
		t.Errorf("the page still says assignee only with no exception:\n%s", out.String())
	}
}
