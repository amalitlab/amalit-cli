package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4189: `chat turn --retrieval-query`, the optional retrievalQuery of runChatTurn (hadron-server#3951).

const (
	ct4189Op          = "RunChatTurnRetrieval"
	ct4189Unsupported = "This server does not support a retrieval query on a chat turn; upgrade the server and try again."
	ct4189UnknownArg  = `{"message":"Unknown argument \"retrievalQuery\" on field \"Mutation.runChatTurn\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
)

func ct4189Responses() map[string]string {
	return map[string]string{ct4189Op: ct3737Welcome, ctOptionsOp: ct3737Welcome, "RunChatTurn": ct3671Turn}
}

func TestChatTurnRetrievalQueryRequests4189(t *testing.T) {
	long := strings.Repeat("a", 512)
	for _, tc := range []struct {
		name string
		args []string
		want map[string]any
	}{
		{"message", []string{"--message", "hi", "--retrieval-query", " q "}, map[string]any{"userMessage": "hi", "retrievalQuery": " q "}},
		{"welcome", []string{"--welcome", "--retrieval-query", "x"}, map[string]any{"retrievalQuery": "x"}},
		{"empty is sent", []string{"--message", "hi", "--retrieval-query", ""}, map[string]any{"userMessage": "hi", "retrievalQuery": ""}},
		{"with choice", []string{"--welcome", "--ai-config-choice", "default", "--retrieval-query", "x"}, map[string]any{"aiConfigChoice": "default", "retrievalQuery": "x"}},
		{"512", []string{"--message", "hi", "--retrieval-query", long}, map[string]any{"userMessage": "hi", "retrievalQuery": long}},
	} {
		tc.want["chatId"], tc.want["clientKey"] = "chat1", "k1"
		url, captured, count := mgCountingGraphQL(t, ct4189Responses())
		if _, err := mgRun(t, url, append([]string{"chat", "turn", "chat1", "--client-key", "k1", "--json"}, tc.args...)...); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ct3737Want(t, captured[ct4189Op], tc.want)
		if count(ct4189Op) != 1 || count(ctOptionsOp)+count("RunChatTurn") != 0 {
			t.Errorf("%s: wrong operations", tc.name)
		}
	}
}

// Without the flag nothing names the argument: a server that predates it still answers welcome and choice turns.
func TestChatTurnWithoutRetrievalQueryKeepsDocuments4189(t *testing.T) {
	for _, tc := range []struct {
		args []string
		op   string
	}{
		{[]string{"--message", "hi"}, "RunChatTurn"},
		{[]string{"--welcome"}, ctOptionsOp},
		{[]string{"--message", "hi", "--ai-config-choice", "default"}, ctOptionsOp},
	} {
		url, captured, count := mgCountingGraphQL(t, ct4189Responses())
		if _, err := mgRun(t, url, append([]string{"chat", "turn", "chat1", "--client-key", "k1"}, tc.args...)...); err != nil {
			t.Fatalf("%q: %v", tc.args, err)
		}
		if count(tc.op) != 1 || count(ct4189Op) != 0 {
			t.Errorf("%q: want %s only", tc.args, tc.op)
		}
		if _, ok := ct3737Vars(t, captured[tc.op])["retrievalQuery"]; ok {
			t.Errorf("%q: retrievalQuery must be absent", tc.args)
		}
	}
}

func TestChatTurnRetrievalQueryLimit4189(t *testing.T) {
	for _, tc := range []struct{ value, got string }{
		{strings.Repeat("a", 513), "got 513"},
		// An emoji is two UTF-16 code units, the server's count: 257 of them are 514.
		{strings.Repeat("😀", 257), "got 514"},
		{"\xff", "not valid UTF-8"},
	} {
		url, _, count := mgCountingGraphQL(t, ct4189Responses())
		_, err := mgRun(t, url, "chat", "turn", "c", "--message", "m", "--client-key", "k", "--retrieval-query", tc.value)
		if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "--retrieval-query") || !strings.Contains(err.Error(), tc.got) {
			t.Errorf("want exit 2 naming %q, got %v", tc.got, err)
		}
		if count(ct4189Op) != 0 {
			t.Error("a refused query was sent")
		}
	}
}

func TestChatTurnRetrievalQueryOlderServer4189(t *testing.T) {
	url, _, count := mgCountingGraphQL(t, map[string]string{ct4189Op: `{"errors":[` + ct4189UnknownArg + `]}`, "RunChatTurn": ct3671Turn})
	_, err := mgRun(t, url, "chat", "turn", "c", "--message", "m", "--client-key", "k", "--retrieval-query", "x")
	if err == nil || exitCodeFor(err) != exitcode.Error || err.Error() != ct4189Unsupported {
		t.Fatalf("got %v", err)
	}
	if count(ct4189Op) != 1 || count("RunChatTurn") != 0 {
		t.Error("want one request and no fallback")
	}
}
