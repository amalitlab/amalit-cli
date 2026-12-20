package delivery

import (
	"errors"
	"strings"
	"testing"
)

// Texts copied from the server's renderer, never built from the CLI's own
// Prefix, so a rename sweep cannot move one side alone (amalit-cli#4145).
// Source: hadron-server src/modules/team/lib/messaging/renderBatch.ts at main
// 604ee30dd2: the header is `[hadron chat] <count> for <recipient>`, the parts
// are joined with " · " and the reply hint is REPLY_HINT. The header is a wire
// contract (cor:agt:080:26 item 1, Decided: Holger, 2026-10-18), not a CLI name.
const (
	serverBatchOne      = `[hadron chat] 1 for Liam · #5 Peter: hello · reply: hadron team chat post --reply-to <seq> "@name …"`
	serverBatchOverflow = `[hadron chat] 2 for Liam · #5 Peter: hello; #6 Ada: hi · +3 more waiting · read: hadron team chat inbox · reply: hadron team chat post --reply-to <seq> "@name …"`
)

func serverBatch(text string) Batch {
	return Batch{ID: "b1", WorkerID: "w1", Text: text,
		Ranges: []Range{{ChannelID: "c1", FromSeq: 5, ThroughSeq: 6, Seqs: []int{5, 6}}}}
}

func TestCheckBatchAcceptsTheServersHeader4145(t *testing.T) {
	for name, text := range map[string]string{"one": serverBatchOne, "overflow": serverBatchOverflow} {
		if err := CheckBatch(serverBatch(text)); err != nil {
			t.Errorf("%s: the server's own batch text is refused: %v", name, err)
		}
	}
}

func TestCheckBatchRefusesTheRenamedHeader4145(t *testing.T) {
	renamed := strings.Replace(serverBatchOne, "[hadron chat]", "[amalit chat]", 1)
	if err := CheckBatch(serverBatch(renamed)); !errors.Is(err, ErrMalformed) {
		t.Errorf("a batch opening [amalit chat] must be malformed (no second prefix), got %v", err)
	}
}

func TestPrefixIsTheServersHeaderStart4145(t *testing.T) {
	if !strings.HasPrefix(serverBatchOne, Prefix) || Prefix != "[hadron chat" {
		t.Errorf("Prefix = %q, want the start of the server's header %q", Prefix, "[hadron chat")
	}
}
