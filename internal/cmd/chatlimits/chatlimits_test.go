package chatlimits

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/spf13/cobra"
)

func plan(t *testing.T, args ...string) (*Plan, error) {
	t.Helper()
	var f Flags
	cmd := &cobra.Command{Use: "x"}
	f.Register(cmd, "Agent")
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	return f.Plan()
}

func TestNoFlagIsNoPlan3709(t *testing.T) {
	if p, err := plan(t); p != nil || err != nil {
		t.Fatalf("got %v, %v", p, err)
	}
}

func TestEachOfTheSevenKeysIsSetAndKeepsTheOthers3709(t *testing.T) {
	for _, k := range Keys {
		p, err := plan(t, "--chat-limit", k+"=50")
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		out, err := p.Merge(json.RawMessage(`{"requestMs":900,"futureKey":7}`))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]int64
		_ = json.Unmarshal(out, &got)
		want := 50
		if k == "requestMs" {
			want = 50 // replaced
		}
		if got[k] != int64(want) || got["futureKey"] != 7 || (k != "requestMs" && got["requestMs"] != 900) {
			t.Errorf("%s: merged = %s", k, out)
		}
	}
}

func TestClearOneKeepsTheRestAndClearingTheLastSendsNull3709(t *testing.T) {
	p, _ := plan(t, "--clear-chat-limit", "inputChars")
	out, _ := p.Merge(json.RawMessage(`{"inputChars":5,"modelCallMs":9}`))
	if string(out) != `{"modelCallMs":9}` {
		t.Fatalf("merged = %s", out)
	}
	out, _ = p.Merge(json.RawMessage(`{"inputChars":5}`))
	if string(out) != "null" {
		t.Fatalf("last key cleared must send null, got %s", out)
	}
	out, _ = p.Merge(nil)
	if string(out) != "null" {
		t.Fatalf("clearing on nothing stored must send null, got %s", out)
	}
}

func TestClearAllSendsNull3709(t *testing.T) {
	p, _ := plan(t, "--clear-chat-limits")
	out, _ := p.Merge(json.RawMessage(`{"inputChars":5,"requestMs":9}`))
	if string(out) != "null" {
		t.Fatalf("merged = %s", out)
	}
}

func TestBadInputIsRefusedLocally3709(t *testing.T) {
	for _, args := range [][]string{
		{"--chat-limit", "inputChars=0"},
		{"--chat-limit", "inputChars=-3"},
		{"--chat-limit", "inputChars=2.5"},
		{"--chat-limit", "inputChars=abc"},
		{"--chat-limit", "inputChars"},
		{"--chat-limit", "criterionChars=10"},
		{"--clear-chat-limit", "judgedReplyChars"},
		{"--chat-limit", "inputChars=5", "--chat-limit", "inputChars=6"},
		{"--chat-limit", "inputChars=5", "--clear-chat-limit", "inputChars"},
		{"--clear-chat-limits", "--chat-limit", "inputChars=5"},
	} {
		_, err := plan(t, args...)
		code := -1
		if err != nil {
			code = exitcode.FromError(err)
		}
		if code != exitcode.Usage {
			t.Errorf("%v: err=%v code=%d, want a usage refusal", args, err, code)
		}
	}
}

func TestAStoredNonObjectIsNeverOverwritten3709(t *testing.T) {
	p, _ := plan(t, "--chat-limit", "inputChars=5")
	if _, err := p.Merge(json.RawMessage(`[1,2]`)); err == nil {
		t.Fatal("a stored array must refuse")
	}
}

func TestParseAndWrite3709(t *testing.T) {
	l, err := Parse(json.RawMessage(`{"requestMs":900,"inputChars":5,"futureKey":1}`))
	if err != nil || len(l) != 2 {
		t.Fatalf("%v %v", l, err)
	}
	var b bytes.Buffer
	if err := Write(&b, l, Limits{"inputChars": 8000}); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	if !strings.Contains(s, "inputChars: 5 (platform maximum 8000)") || !strings.Contains(s, "requestMs: 900\n") || strings.Index(s, "inputChars") > strings.Index(s, "requestMs") {
		t.Fatalf("output:\n%s", s)
	}
	if l, _ := Parse(json.RawMessage("null")); l != nil {
		t.Fatalf("null must read as none: %v", l)
	}
}
