package resete2e

import (
	"strings"
	"testing"
)

const tsOld = `{"type":"user","sessionId":"s-old","message":{"role":"user","content":"please reset"}}
{"type":"assistant","sessionId":"s-old","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"amalit team session reset-context --json"}}]}}
{"type":"attachment","sessionId":"s-old"}
`

const tsNew = `{"type":"user","sessionId":"s-new","message":{"role":"user","content":"You were relaunched fresh after a context reset. Your worker binding is intact.\n1. x"}}
{"type":"assistant","sessionId":"s-new","message":{"content":[{"type":"text","text":"ok"},{"type":"tool_use","name":"Bash","input":{"command":"amalit team session boot-prompt"}}]}}
{"type":"user","sessionId":"s-new","message":{"content":[{"type":"tool_result","content":"SECRET BOOT PROMPT"}]}}
{"type":"assistant","sessionId":"s-new","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"/usr/local/bin/amalit team session take-checkpoint --json"}}]}}
not json
{"type":"assistant","isSidechain":true,"sessionId":"s-new","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"amalit team session boot-prompt"}}]}}
`

func TestParseClaudeTranscriptKindsAndNamesOnly(t *testing.T) {
	newC, err := ParseClaudeTranscript(strings.NewReader(tsNew), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if newC.ID != "s-new" {
		t.Fatalf("id %q", newC.ID)
	}
	want := []Event{
		{Kind: EventRecoveryLine, ResetID: "r1"},
		{Kind: EventCommand, Name: CmdBootPrompt, ResetID: "r1"},
		{Kind: EventCommand, Name: CmdTakeCheckpoint, ResetID: "r1"},
	}
	if len(newC.Events) != len(want) {
		t.Fatalf("events %+v", newC.Events)
	}
	for i := range want {
		if newC.Events[i] != want[i] {
			t.Fatalf("event %d: %+v want %+v", i, newC.Events[i], want[i])
		}
	}
	if ran, ordered := recoveryRan(newC, "r1"); !ran || !ordered {
		t.Fatalf("recovery ran=%v ordered=%v", ran, ordered)
	}
}

func TestParseClaudeTranscriptOldConversationHasNoRecoveryLine(t *testing.T) {
	oldC, err := ParseClaudeTranscript(strings.NewReader(tsOld), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if hasRecoveryLine(oldC, "r1") {
		t.Fatal("old conversation shows a recovery line")
	}
	if len(oldC.Events) != 1 || oldC.Events[0].Kind != EventUnrelated {
		t.Fatalf("events %+v", oldC.Events)
	}
}

func TestCommandNameRefusesLookalikes(t *testing.T) {
	for _, c := range []string{"echo amalit team session boot-prompt-x", "amalit team session shed", "amalit team boot-prompt", "cat boot-prompt", "", "echo amalit team session boot-prompt", "# amalit team session boot-prompt"} {
		if n := commandName(c); n != "" {
			t.Errorf("%q named %q", c, n)
		}
	}
	for _, c := range []string{"cd x\namalit team session boot-prompt", "FOO=1 amalit team session boot-prompt", "A=1 B=2 hadron team session boot-prompt --json"} {
		if commandName(c) != CmdBootPrompt {
			t.Errorf("%q: the command is not found", c)
		}
	}
	for _, c := range []string{"echo a\necho amalit team session boot-prompt", "FOO=1 echo amalit team session boot-prompt"} {
		if n := commandName(c); n != "" {
			t.Errorf("%q named %q", c, n)
		}
	}
	if commandName("cd x && hadron team session boot-prompt --json") != CmdBootPrompt {
		t.Error("a command after && is not found")
	}
}

func TestTranscriptDigestShowsWhatTheAgentRanAndWhatCameBack(t *testing.T) {
	in := `{"type":"user","message":{"content":"Run the reset"}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Running it"},{"type":"tool_use","name":"Bash","input":{"command":"amalit team session reset-context --json"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"amalit: not logged in"}]}}
{"type":"assistant","isSidechain":true,"message":{"content":"hidden"}}
`
	d := TranscriptDigest(strings.NewReader(in))
	for _, want := range []string{"prompt: Run the reset", "said: Running it", "ran Bash: amalit team session reset-context --json", "result: amalit: not logged in"} {
		if !strings.Contains(d, want) {
			t.Errorf("digest lacks %q:\n%s", want, d)
		}
	}
	if strings.Contains(d, "hidden") {
		t.Error("a sidechain line is in the digest")
	}
}
