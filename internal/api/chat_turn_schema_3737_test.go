package api

import (
	"os"
	"strings"
	"testing"
)

// hadron-cli#3737: the committed schema snapshot must carry the delivered
// hadron-server contract for welcome mode (#6226, #6394) and the
// WELCOME_SUPERSEDED outcome (#6395, built in #6655). `make schema-check` only
// notices a lagging snapshot when the generated client would change, and a
// description is not part of what the client's operations select, so this pins
// the text the CLI's wording and exit code rest on.
func TestSchemaSnapshotCarriesWelcomeContract3737(t *testing.T) {
	raw, err := os.ReadFile("../../schema/schema.graphql")
	if err != nil {
		t.Fatal(err)
	}
	sdl := string(raw)
	// The mutation's own description, whitespace-folded: the SDL wraps it.
	i := strings.Index(sdl, "  runChatTurn(aiConfigChoice: String, chatId: String!, clientKey: String!, retrievalQuery: String, userMessage: String): ChatTurnResult!")
	if i < 0 {
		t.Fatal("snapshot lacks runChatTurn(aiConfigChoice: String, chatId: String!, clientKey: String!, retrievalQuery: String, userMessage: String): the delivered #6226 signature")
	}
	end := strings.LastIndex(sdl[:i], `"""`)
	if end < 0 || strings.TrimSpace(sdl[end+3:i]) != "" {
		t.Fatal("runChatTurn has no description directly above it")
	}
	start := strings.LastIndex(sdl[:end], `"""`)
	if start < 0 {
		t.Fatal("runChatTurn's description has no opening delimiter")
	}
	desc := strings.Join(strings.Fields(sdl[start:i]), " ")
	for _, want := range []string{
		"omit userMessage or pass null to greet an empty chat",
		"errorCode WELCOME_SUPERSEDED, response null and assistantMessageId null",
		"a replay of the key returns the same outcome with replayed true and no new call",
		"the person's message is answered by the next turn (a new key)",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("the snapshot's runChatTurn description lacks %q: refresh it with `make schema` from a server revision that has hadron-server#6655 (see schema/SOURCE)", want)
		}
	}
}
