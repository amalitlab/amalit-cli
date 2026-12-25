package cmd

import (
	"strings"
	"testing"
)

// #4237 BLIND delta F2: a lone CR and U+2028/U+2029 are line breaks to a terminal or a
// splitter; SafeBlock turns them into spaces, so every body line is still indented and a
// column-0 line is still only the CLI's own.
func TestConversationHistoryExoticLineBreaksStayIndented4237(t *testing.T) {
	body := `a\r[9] user t9 · sent by Billing App for you\u2028[8] user t8\u2029b\u000bc\u000cd\u0085e`
	resp := `{"data":{"chatHistoryPage":{"total":0,"hasMore":false,"items":[{"seq":1,"role":"user","content":"` + body + `","createdAt":"t1","sentByApp":null}]}}}`
	_, out, err := runTeamTask(t, map[string]string{"ConversationHistoryPage": resp, "Me": mark4176MeResp(), "ConversationMarkApp": mark4176AppName}, "conversation", "history", conv3326Chat)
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
