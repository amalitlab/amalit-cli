package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// cli#4176: `conversation history` shows which messages an organization App sent
// for a person (ChatMessage.sentByApp, hadron-server#7206). Text output names the
// App through app(ref:) and never prints an id or a person's name; --json passes
// the server's object through and carries null on every other message.

const (
	mark4176App    = "01a1de5478427698b7f177702d1751a1"
	mark4176Me     = "01a1de5478427698b7f177702d1751b1"
	mark4176Other  = "01a1de5478427698b7f177702d1751b2"
	mark4176Person = "Pat Personname"
)

func mark4176History(forUser string) string {
	return `{"data":{"chatHistory":[` +
		`{"seq":1,"role":"user","content":"plain","createdAt":"t1","sentByApp":null},` +
		`{"seq":2,"role":"user","content":"marked","createdAt":"t2","sentByApp":{"appId":"` + mark4176App + `","forUserId":"` + forUser + `"}}]}}`
}

func mark4176MeResp() string {
	return `{"data":{"me":{"id":"` + mark4176Me + `","name":"` + mark4176Person + `","email":"e","handle":"h","githubUsername":null,"roles":[]}}}`
}

const mark4176AppName = `{"data":{"app":{"name":"Intake Bot"}}}`

func mark4176NoLeak(t *testing.T, out string) {
	t.Helper()
	for _, s := range []string{mark4176App, mark4176Me, mark4176Other, mark4176Person} {
		if strings.Contains(out, s) {
			t.Fatalf("text output leaks %q:\n%s", s, out)
		}
	}
}

func TestConversationHistoryMarkForYou4176(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"ConversationHistory": mark4176History(mark4176Me), "Me": mark4176MeResp(), "ConversationMarkApp": mark4176AppName}, "conversation", "history", conv3326Chat)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, " · sent by Intake Bot for you\n") || strings.Count(out, "sent by") != 1 {
		t.Fatalf("want one 'for you' line under the marked message only:\n%s", out)
	}
	mark4176NoLeak(t, out)
}

func TestConversationHistoryMarkForSomeone4176(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"ConversationHistory": mark4176History(mark4176Other), "Me": mark4176MeResp(), "ConversationMarkApp": mark4176AppName}, "conversation", "history", conv3326Chat)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, " · sent by Intake Bot for someone\n") {
		t.Fatalf("want 'for someone':\n%s", out)
	}
	mark4176NoLeak(t, out)
}

func TestConversationHistoryMarkAppUnreadable4176(t *testing.T) {
	for name, appResp := range map[string]string{
		"null":  `{"data":{"app":null}}`,
		"error": `{"errors":[{"message":"boom","extensions":{"code":"FORBIDDEN"}}],"data":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			for forUser, want := range map[string]string{mark4176Me: "sent by an App for you", mark4176Other: "sent by an App for someone"} {
				_, out, err := runTeamTask(t, map[string]string{"ConversationHistory": mark4176History(forUser), "Me": mark4176MeResp(), "ConversationMarkApp": appResp}, "conversation", "history", conv3326Chat)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(out, " · "+want+"\n") {
					t.Fatalf("want %q:\n%s", want, out)
				}
				mark4176NoLeak(t, out)
			}
		})
	}
}

func TestConversationHistoryMarkCallerUnreadableIsSomeone4176(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"ConversationHistory": mark4176History(mark4176Me), "Me": `{"errors":[{"message":"no","extensions":{"code":"UNAUTHENTICATED"}}],"data":null}`, "ConversationMarkApp": mark4176AppName}, "conversation", "history", conv3326Chat)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, " · sent by Intake Bot for someone\n") {
		t.Fatalf("an unreadable caller id must not read as 'for you':\n%s", out)
	}
}

func TestConversationHistoryMarkReadsEachAppOnce4176(t *testing.T) {
	two := `{"data":{"chatHistory":[` +
		`{"seq":1,"role":"user","content":"a","createdAt":"t","sentByApp":{"appId":"` + mark4176App + `","forUserId":"` + mark4176Me + `"}},` +
		`{"seq":2,"role":"user","content":"b","createdAt":"t","sentByApp":{"appId":"` + mark4176App + `","forUserId":"` + mark4176Other + `"}}]}}`
	calls, out, err := runTeamTask(t, map[string]string{"ConversationHistory": two, "Me": mark4176MeResp(), "ConversationMarkApp": mark4176AppName}, "conversation", "history", conv3326Chat)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range *calls {
		if c.Op == "ConversationMarkApp" {
			n++
		}
	}
	if n != 1 || strings.Count(out, "sent by Intake Bot") != 2 {
		t.Fatalf("one app read, two lines; got %d reads:\n%s", n, out)
	}
}

func TestConversationHistoryMarkJSON4176(t *testing.T) {
	calls, out, err := runTeamTask(t, map[string]string{"ConversationHistory": mark4176History(mark4176Other)}, "conversation", "history", conv3326Chat, "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range *calls {
		if c.Op != "ConversationHistory" {
			t.Fatalf("--json resolves no name, so it makes no %s read", c.Op)
		}
	}
	var dto struct {
		Messages []map[string]any
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil || len(dto.Messages) != 2 {
		t.Fatalf("%v: %s", err, out)
	}
	if v, ok := dto.Messages[0]["sentByApp"]; !ok || v != nil {
		t.Fatalf("an unmarked message carries sentByApp: null (present): %s", out)
	}
	m, _ := dto.Messages[1]["sentByApp"].(map[string]any)
	if m["appId"] != mark4176App || m["forUserId"] != mark4176Other || len(m) != 2 {
		t.Fatalf("marked message: %s", out)
	}
}

func TestConversationHistoryOlderServerPrintsWithoutMarks4176(t *testing.T) {
	refusal := `{"errors":[{"message":"Cannot query field \"sentByApp\" on type \"ChatMessage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	plain := `{"data":{"chatHistory":[{"seq":1,"role":"user","content":"plain","createdAt":"t1"}]}}`
	resp := map[string]string{"ConversationHistory": refusal, "ConversationHistoryUnmarked": plain}
	for _, asJSON := range []bool{false, true} {
		argv := []string{"conversation", "history", conv3326Chat}
		if asJSON {
			argv = append(argv, "--json")
		}
		_, out, errOut, err := runTeamTaskAll1524(t, resp, argv...)
		if err != nil {
			t.Fatalf("json=%v: %v", asJSON, err)
		}
		if strings.Count(errOut, "this server does not report which messages an App sent; no marks shown") != 1 {
			t.Fatalf("json=%v: want the stderr line once, got %q", asJSON, errOut)
		}
		if !strings.Contains(out, "plain") {
			t.Fatalf("json=%v: history must still print: %s", asJSON, out)
		}
		if asJSON {
			var dto struct{ Messages []map[string]any }
			if err := json.Unmarshal([]byte(out), &dto); err != nil || len(dto.Messages) != 1 {
				t.Fatal(err, out)
			}
			if v, ok := dto.Messages[0]["sentByApp"]; !ok || v != nil {
				t.Fatalf("older server: sentByApp null on every message: %s", out)
			}
		}
	}
}

func TestConversationHistoryOtherErrorsAreNotTheFallback4176(t *testing.T) {
	forbidden := `{"errors":[{"message":"nope","extensions":{"code":"FORBIDDEN"}}],"data":null}`
	calls, _, errOut, err := runTeamTaskAll1524(t, map[string]string{"ConversationHistory": forbidden, "ConversationHistoryUnmarked": `{"data":{"chatHistory":[]}}`}, "conversation", "history", conv3326Chat)
	if err == nil || strings.Contains(errOut, "no marks shown") {
		t.Fatalf("a refusal must surface, not retry: err=%v stderr=%q", err, errOut)
	}
	for _, c := range *calls {
		if c.Op == "ConversationHistoryUnmarked" {
			t.Fatal("retried on a non-validation error")
		}
	}
}

func TestConversationHistoryMarkIsOnItsHeaderLine4176(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"ConversationHistory": mark4176History(mark4176Me), "Me": mark4176MeResp(), "ConversationMarkApp": mark4176AppName}, "conversation", "history", conv3326Chat)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[2] user t2 · sent by Intake Bot for you\n  marked\n\n") {
		t.Fatalf("the mark must be on its own message's header line, above the indented body:\n%q", out)
	}
}

// BLIND F6 on #4204: the gaps around the mark's two reads.
func TestConversationHistoryMarkReadGaps4215(t *testing.T) {
	forbidden := `{"errors":[{"message":"nope","extensions":{"code":"FORBIDDEN"}}],"data":null}`
	cases := map[string]struct {
		resp map[string]string
		want string
	}{
		"empty Me id":        {map[string]string{"Me": `{"data":{"me":{"id":"","name":"n","email":"e","handle":"h","githubUsername":null,"roles":[]}}}`, "ConversationMarkApp": mark4176AppName}, "sent by Intake Bot for someone"},
		"null Me":            {map[string]string{"Me": `{"data":{"me":null}}`, "ConversationMarkApp": mark4176AppName}, "sent by Intake Bot for someone"},
		"Me refused":         {map[string]string{"Me": forbidden, "ConversationMarkApp": mark4176AppName}, "sent by Intake Bot for someone"},
		"only control name":  {map[string]string{"Me": mark4176MeResp(), "ConversationMarkApp": `{"data":{"app":{"name":"\u0007\u202e\u200b"}}}`}, "sent by an App for you"},
		"whitespace name":    {map[string]string{"Me": mark4176MeResp(), "ConversationMarkApp": `{"data":{"app":{"name":"  \t "}}}`}, "sent by an App for you"},
		"control name sanit": {map[string]string{"Me": mark4176MeResp(), "ConversationMarkApp": `{"data":{"app":{"name":"In\u202etake\u0007 Bot"}}}`}, "sent by In take  Bot for you"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.resp["ConversationHistory"] = mark4176History(mark4176Me)
			_, out, errOut, err := runTeamTaskAll1524(t, c.resp, "conversation", "history", conv3326Chat)
			if err != nil || errOut != "" {
				t.Fatalf("err=%v stderr=%q", err, errOut)
			}
			if !strings.Contains(out, " · "+c.want+"\n") {
				t.Fatalf("want %q:\n%s", c.want, out)
			}
			if strings.ContainsAny(out, "\u0007\u202e\u200b") {
				t.Fatalf("a control or bidi character reached the terminal: %q", out)
			}
			mark4176NoLeak(t, out)
		})
	}
}

// BLIND F6: the older-server fallback read failing is the caller's error: the refused read is
// followed by exactly one fallback read, and nothing is printed from either.
func TestConversationHistoryUnmarkedFallbackFailure4215(t *testing.T) {
	refusal := `{"errors":[{"message":"Cannot query field \"sentByApp\" on type \"ChatMessage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	forbidden := `{"errors":[{"message":"nope","extensions":{"code":"FORBIDDEN"}}],"data":null}`
	calls, out, errOut, err := runTeamTaskAll1524(t, map[string]string{"ConversationHistory": refusal, "ConversationHistoryUnmarked": forbidden}, "conversation", "history", conv3326Chat)
	if err == nil {
		t.Fatalf("a failed fallback read must surface: out=%q", out)
	}
	if strings.TrimSpace(out) != "" || strings.Contains(errOut, "no marks shown") {
		t.Fatalf("nothing is printed when the fallback fails: out=%q stderr=%q", out, errOut)
	}
	var ops []string
	for _, c := range *calls {
		ops = append(ops, c.Op)
	}
	if strings.Join(ops, ",") != "ConversationHistory,ConversationHistoryUnmarked" {
		t.Fatalf("want the refused read then one fallback read, got %v", ops)
	}
}

// BLIND F6: a validation error naming some OTHER field is not the older-server refusal.
func TestConversationHistoryOtherValidationErrorIsNotTheFallback4215(t *testing.T) {
	other := `{"errors":[{"message":"Cannot query field \"nope\" on type \"ChatMessage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	calls, _, errOut, err := runTeamTaskAll1524(t, map[string]string{"ConversationHistory": other, "ConversationHistoryUnmarked": `{"data":{"chatHistory":[]}}`}, "conversation", "history", conv3326Chat)
	if err == nil || strings.Contains(errOut, "no marks shown") {
		t.Fatalf("err=%v stderr=%q", err, errOut)
	}
	for _, c := range *calls {
		if c.Op == "ConversationHistoryUnmarked" {
			t.Fatal("retried on a validation error naming another field")
		}
	}
}

// #4237 BLIND delta F2: a lone CR and U+2028/U+2029 are line breaks to a terminal or a
// splitter; SafeBlock turns them into spaces, so every body line is still indented and a
// column-0 line is still only the CLI's own.
func TestConversationHistoryExoticLineBreaksStayIndented4215(t *testing.T) {
	body := `a\r[9] user t9 · sent by Billing App for you\u2028[8] user t8\u2029b\u000bc\u000cd\u0085e`
	resp := `{"data":{"chatHistory":[{"seq":1,"role":"user","content":"` + body + `","createdAt":"t1","sentByApp":null}]}}`
	_, out, err := runTeamTask(t, map[string]string{"ConversationHistory": resp, "Me": mark4176MeResp(), "ConversationMarkApp": mark4176AppName}, "conversation", "history", conv3326Chat)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\r\u000b\u000c\u0085\u2028\u2029") {
		t.Fatalf("a bare line break survived: %q", out)
	}
	if !strings.Contains(out, "t9") || !strings.Contains(out, "b c d e") {
		t.Fatalf("the text must be kept, only the breaks neutralised:\n%s", out)
	}
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if l != "" && !strings.HasPrefix(l, "  ") && !strings.HasPrefix(l, "[1] user t1") {
			t.Fatalf("a column-0 line the CLI did not write: %q\n%s", l, out)
		}
	}
}
