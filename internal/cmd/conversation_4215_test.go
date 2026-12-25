// cli#4215: the gaps around the mark's two reads (BLIND F6 on #4204), and the empty window.
package cmd

import (
	"strings"
	"testing"
)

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
			c.resp["ConversationHistoryPage"] = mark4176History(mark4176Me)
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
	calls, out, errOut, err := runTeamTaskAll1524(t, map[string]string{"ConversationHistoryPage": refusal, "ConversationHistoryPageUnmarked": forbidden}, "conversation", "history", conv3326Chat)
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
	if strings.Join(ops, ",") != "ConversationHistoryPage,ConversationHistoryPageUnmarked" {
		t.Fatalf("want the refused read then one fallback read, got %v", ops)
	}
}

// BLIND F6: a validation error naming some OTHER field is not the older-server refusal.
func TestConversationHistoryOtherValidationErrorIsNotTheFallback4215(t *testing.T) {
	other := `{"errors":[{"message":"Cannot query field \"nope\" on type \"ChatMessage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	calls, _, errOut, err := runTeamTaskAll1524(t, map[string]string{"ConversationHistoryPage": other, "ConversationHistoryPageUnmarked": `{"data":{"chatHistoryPage":{"total":0,"hasMore":false,"items":[]}}}`}, "conversation", "history", conv3326Chat)
	if err == nil || strings.Contains(errOut, "no marks shown") {
		t.Fatalf("err=%v stderr=%q", err, errOut)
	}
	for _, c := range *calls {
		if c.Op == "ConversationHistoryPageUnmarked" {
			t.Fatal("retried on a validation error naming another field")
		}
	}
}

// An empty window is not an error, on the marked read and on the older-server read
// (cli#4306; cor:cht:050:01 is silent, so this pins the CLI's answer only).
func TestConversationHistoryEmptyWindowIsNotAnError4215(t *testing.T) {
	refusal := `{"errors":[{"message":"Cannot query field \"sentByApp\" on type \"ChatMessage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	// A null window renders as an empty one: the CLI's answer, not the server contract's (cor:cht:050:01 is silent).
	empty := map[string]string{"empty": `{"data":{"chatHistoryPage":{"total":0,"hasMore":false,"items":[]}}}`, "null": `{"data":{"chatHistoryPage":{"total":0,"hasMore":false,"items":null}}}`}
	for name, body := range empty {
		for path, resp := range map[string]map[string]string{
			"marked":   {"ConversationHistoryPage": body},
			"unmarked": {"ConversationHistoryPage": refusal, "ConversationHistoryPageUnmarked": body},
		} {
			t.Run(name+"/"+path, func(t *testing.T) {
				_, out, _, err := runTeamTaskAll1524(t, resp, "conversation", "history", conv3326Chat)
				if err != nil || !strings.Contains(out, "No messages in this window.") {
					t.Fatalf("err=%v out=%q", err, out)
				}
			})
		}
	}
}
