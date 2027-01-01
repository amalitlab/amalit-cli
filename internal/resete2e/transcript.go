package resete2e

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
)

// The recovery line the reset helper types into the cleared conversation starts with this (internal/cmd/team's
// recoveryOpeningReset); the hook's pointer line is not a typed prompt and is not a transcript user entry.
const recoveryLinePrefix = "You were relaunched fresh after a context reset."

// ParseClaudeTranscript reads one Claude Code conversation (one session's JSONL) into kinds and names, never text: a user prompt
// is the recovery line, or unrelated; an assistant tool call that runs `amalit team session boot-prompt` or `… take-checkpoint`
// is a command. The transcript does not carry the reset's ID, so the caller, which read it from the reset log, passes it, and
// every recovery line and command of this conversation is stamped with it. Unparseable lines are skipped: the judge reads only
// what is recognized, and a missing event fails the assertion that needs it.
func ParseClaudeTranscript(r io.Reader, resetID string) (Conversation, error) {
	var conv Conversation
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var line struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			IsSidechain bool `json:"isSidechain"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.IsSidechain {
			continue
		}
		if conv.ID == "" && line.SessionID != "" {
			conv.ID = line.SessionID
		}
		switch line.Type {
		case "user":
			var text string
			if json.Unmarshal(line.Message.Content, &text) != nil {
				continue // a tool result or a block list: not a typed prompt
			}
			if strings.HasPrefix(strings.TrimSpace(text), recoveryLinePrefix) {
				conv.Events = append(conv.Events, Event{Kind: EventRecoveryLine, ResetID: resetID})
			} else {
				conv.Events = append(conv.Events, Event{Kind: EventUnrelated})
			}
		case "assistant":
			var blocks []struct {
				Type  string `json:"type"`
				Name  string `json:"name"`
				Input struct {
					Command string `json:"command"`
				} `json:"input"`
			}
			if json.Unmarshal(line.Message.Content, &blocks) != nil {
				continue
			}
			for _, b := range blocks {
				if b.Type != "tool_use" || b.Name != "Bash" {
					continue
				}
				if name := commandName(b.Input.Command); name != "" {
					conv.Events = append(conv.Events, Event{Kind: EventCommand, Name: name, ResetID: resetID})
				}
			}
		}
	}
	return conv, sc.Err()
}

// commandName names the recovery command a shell line runs: `amalit team session boot-prompt` or `take-checkpoint` (the binary
// may be `amalit` or `hadron`, with flags after).
func commandName(cmd string) string {
	// A newline ends a command as `;` does, and a leading NAME=value is an environment prefix, not the command word.
	f := strings.Fields(strings.NewReplacer("\n", " ; ", "\r", " ; ").Replace(cmd))
	for i := 0; i+3 < len(f); i++ {
		// The binary must be the command word: first, right after a separator, or after environment assignments. `echo amalit
		// team session boot-prompt` and a commented line are not the command.
		if i > 0 && !commandSeparator(f[i-1]) && (!isAssignment(f[i-1]) || !atCommandStart(f, i-1)) {
			continue
		}
		if (f[i] == "amalit" || f[i] == "hadron" || strings.HasSuffix(f[i], "/amalit") || strings.HasSuffix(f[i], "/hadron")) && f[i+1] == "team" && f[i+2] == "session" {
			switch f[i+3] {
			case "boot-prompt":
				return CmdBootPrompt
			case "take-checkpoint":
				return CmdTakeCheckpoint
			}
		}
	}
	return ""
}

func isAssignment(tok string) bool {
	k, _, ok := strings.Cut(tok, "=")
	return ok && k != "" && !strings.ContainsAny(k, "/-. \t\"'$")
}

// atCommandStart: the token at i begins a command (first, or after a separator or another assignment).
func atCommandStart(f []string, i int) bool {
	for i > 0 && isAssignment(f[i-1]) {
		i--
	}
	return i == 0 || commandSeparator(f[i-1])
}

func commandSeparator(tok string) bool {
	switch tok {
	case "&&", "||", ";", "|", "(", "$(", "`", "then", "do", "else":
		return true
	}
	return strings.HasSuffix(tok, ";")
}
