package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#3737: `chat turn --welcome` and `--ai-config-choice`, the
// server-owned options of hadron-server#6226. A turn with neither stays on the
// operation it always used, so an older server keeps working.

const (
	ct3737Unsupported = "This server does not support chat welcome or per-turn AI config choice; upgrade the server and try again."

	ct3737Welcome = `{"data":{"runChatTurn":{"turnId":"turn-w","state":"APPLIED","replayed":false,"assistantMessageId":"msg-w","errorCode":null,"response":{"chatEnded":false,"conversationCompleted":null,"conversationHandoff":null,"detourReturned":false,"displayMessage":"Welcome!","newStageName":null,"offTrackReason":null,"onTrack":true,"rejectedNextStage":null,"routingSkipped":false,"stageTransitioned":false}}}}`
	// The welcome that lost the race (#6395): returned, not thrown.
	ct3737Superseded = `{"data":{"runChatTurn":{"turnId":"turn-s","state":"FAILED","replayed":false,"assistantMessageId":null,"errorCode":"WELCOME_SUPERSEDED","response":null}}}`
	ct3737Replayed   = `{"data":{"runChatTurn":{"turnId":"turn-s","state":"FAILED","replayed":true,"assistantMessageId":null,"errorCode":"WELCOME_SUPERSEDED","response":null}}}`

	ct3737UnknownArg = `{"message":"Unknown argument \"aiConfigChoice\" on field \"Mutation.runChatTurn\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
	ct3737NonNull    = `{"message":"Variable \"$userMessage\" of type \"String\" used in position expecting type \"String!\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
)

const ctOptionsOp = "RunChatTurnOptions"

func ct3737Vars(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("variables %s: %v", raw, err)
	}
	return got
}

func ct3737Want(t *testing.T, raw json.RawMessage, want map[string]any) {
	t.Helper()
	got := ct3737Vars(t, raw)
	if len(got) != len(want) {
		t.Fatalf("variables = %s, want exactly %v (an omitted key must stay omitted, not null)", raw, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("variables = %s, want %s=%v", raw, k, v)
		}
	}
}

// 1. --welcome omits userMessage; --ai-config-choice is sent exactly; both
// independently and together. Neither goes through the old operation.
func TestChatTurnWelcomeAndChoiceRequests3737(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want map[string]any
	}{
		{"welcome", []string{"--welcome", "--client-key", "k1"}, map[string]any{"chatId": "chat1", "clientKey": "k1"}},
		{"welcome and choice", []string{"--welcome", "--client-key", "k1", "--ai-config-choice", "default"}, map[string]any{"chatId": "chat1", "clientKey": "k1", "aiConfigChoice": "default"}},
		{"message and choice", []string{"--message", "hi", "--client-key", "k1", "--ai-config-choice", " cfg_1 "}, map[string]any{"chatId": "chat1", "clientKey": "k1", "userMessage": "hi", "aiConfigChoice": " cfg_1 "}},
		{"empty message and choice", []string{"--message", "", "--client-key", "k1", "--ai-config-choice", "default"}, map[string]any{"chatId": "chat1", "clientKey": "k1", "userMessage": "", "aiConfigChoice": "default"}},
	}
	for _, tc := range cases {
		url, captured, count := mgCountingGraphQL(t, map[string]string{ctOptionsOp: ct3737Welcome, "RunChatTurn": ct3671Turn})
		out, err := mgRun(t, url, append([]string{"chat", "turn", "chat1", "--json"}, tc.args...)...)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ct3737Want(t, captured[ctOptionsOp], tc.want)
		if count(ctOptionsOp) != 1 || count("RunChatTurn") != 0 {
			t.Errorf("%s: options sent %d, old operation %d; want 1 and 0", tc.name, count(ctOptionsOp), count("RunChatTurn"))
		}
		if !strings.Contains(out, `"turnId":"turn-w"`) {
			t.Errorf("%s: --json = %s", tc.name, out)
		}
	}
}

// 1. Conflicting or absent message/welcome and an empty choice are usage errors
// before any request.
func TestChatTurnWelcomeUsage3737(t *testing.T) {
	url, _, count := mgCountingGraphQL(t, map[string]string{ctOptionsOp: ct3737Welcome, "RunChatTurn": ct3671Turn})
	for _, tc := range []struct {
		args []string
		want string // what the refusal must name, so a bare unknown-flag error is not enough
	}{
		{[]string{"chat", "turn", "c", "--welcome", "--message", "m", "--client-key", "k"}, "--welcome"},
		{[]string{"chat", "turn", "c", "--welcome", "--message", "", "--client-key", "k"}, "--welcome"},
		{[]string{"chat", "turn", "c", "--client-key", "k"}, "--welcome"},
		{[]string{"chat", "turn", "c", "--client-key", "k", "--ai-config-choice", "default"}, "--welcome"},
		{[]string{"chat", "turn", "c", "--welcome=false", "--client-key", "k"}, "--welcome"},
		{[]string{"chat", "turn", "c", "--welcome", "--client-key", "k", "--ai-config-choice", ""}, "--ai-config-choice"},
		{[]string{"chat", "turn", "c", "--message", "m", "--client-key", "k", "--ai-config-choice", ""}, "--ai-config-choice"},
		{[]string{"chat", "turn", "c", "--welcome", "--client-key", "k", "--ai-config-choice", "\xff"}, "--ai-config-choice"},
		{[]string{"chat", "turn", "c", "--welcome"}, "client-key"},
	} {
		_, err := mgRun(t, url, tc.args...)
		if got := exitCodeFor(err); err == nil || got != exitcode.Usage || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: exit %d (%v), want 2 naming %s", tc.args, got, err, tc.want)
		}
	}
	if count(ctOptionsOp)+count("RunChatTurn") != 0 {
		t.Fatal("a refused invocation sent a request")
	}
}

func ct3737Old(t *testing.T, errs ...string) (string, map[string]json.RawMessage, func(string) int) {
	t.Helper()
	return mgCountingGraphQL(t, map[string]string{
		"RunChatTurn": ct3671Turn,
		ctOptionsOp:   `{"errors":[` + strings.Join(errs, ",") + `]}`,
	})
}

// 2. Against an old schema a normal turn works on the old operation, and each
// new option gets the one specified error with one request and no fallback.
func TestChatTurnOlderServer3737(t *testing.T) {
	for _, errs := range [][]string{{ct3737UnknownArg}, {ct3737NonNull}, {ct3737NonNull, ct3737UnknownArg}} {
		url, captured, count := ct3737Old(t, errs...)
		if _, err := mgRun(t, url, ct3671TurnArgs()...); err != nil {
			t.Fatalf("a normal turn against the old schema: %v", err)
		}
		ct3671Vars(t, captured["RunChatTurn"], map[string]string{"chatId": "chat1", "userMessage": "hi", "clientKey": "key-1"})
		if count("RunChatTurn") != 1 || count(ctOptionsOp) != 0 {
			t.Fatalf("normal turn: old operation %d, options %d; want 1 and 0", count("RunChatTurn"), count(ctOptionsOp))
		}
		for _, extra := range [][]string{
			{"--welcome", "--client-key", "k"},
			{"--message", "hi", "--client-key", "k", "--ai-config-choice", "default"},
			{"--welcome", "--client-key", "k", "--ai-config-choice", "default"},
		} {
			before := count("RunChatTurn")
			sent := count(ctOptionsOp)
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append([]string{"chat", "turn", "chat1", "--json", "--server", url}, extra...))
			code := renderError(f, root.Execute())
			var env struct {
				Error struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(out.String()), &env); err != nil {
				t.Fatalf("%q: stdout %q: %v", extra, out.String(), err)
			}
			if code != 1 || env.Error.Code != 1 || env.Error.Message != ct3737Unsupported {
				t.Errorf("%q: exit %d, envelope %+v, want exit 1 and the fixed sentence", extra, code, env.Error)
			}
			if count(ctOptionsOp)-sent != 1 || count("RunChatTurn") != before {
				t.Errorf("%q: options sent %d times, old operation %d times more; want 1 and 0", extra, count(ctOptionsOp)-sent, count("RunChatTurn")-before)
			}
			// Text mode prints no turn result either.
			if text, err := mgRun(t, url, append([]string{"chat", "turn", "chat1"}, extra...)...); err == nil || strings.Contains(text, "turn:") || exitCodeFor(err) != 1 {
				t.Errorf("%q text: out %q err %v, want exit 1 and no result", extra, text, err)
			}
		}
	}
}

// 2. Only a confirmed schema-validation incompatibility is mapped. A real
// server refusal, another validation error, a path-carrying error, a 5xx
// envelope and a lost answer all keep their own handling.
func TestChatTurnOnlyConfirmedIncompatibilityIsMapped3737(t *testing.T) {
	notMapped := []struct {
		name, body string
		status     int
		exit       int
	}{
		{"another field", `{"errors":[{"message":"Cannot query field \"nope\" on type \"ChatTurnResult\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, 200, 2},
		{"refusal", ct3671Refusal("QUOTA_EXCEEDED", ""), 200, 1},
		{"not found", ct3671Refusal("CHAT_NOT_FOUND", ""), 200, 4},
		{"validation text without the code", `{"errors":[{"message":"Unknown argument \"aiConfigChoice\" on field \"Mutation.runChatTurn\".","extensions":{"code":"BAD_USER_INPUT"}}]}`, 200, 2},
		{"mixed with another refusal", `{"errors":[` + ct3737UnknownArg + `,{"message":"busy","extensions":{"code":"CHAT_TURN_BUSY"}}]}`, 200, 2},
		{"carries a path", `{"errors":[{"message":"Unknown argument \"aiConfigChoice\" on field \"Mutation.runChatTurn\".","path":["runChatTurn"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, 200, 2},
		{"a gateway 502 with the envelope", `{"errors":[` + ct3737UnknownArg + `]}`, 502, 1},
	}
	for _, tc := range notMapped {
		var sends atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			sends.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		text, err := mgRun(t, srv.URL, "chat", "turn", "c", "--welcome", "--client-key", "k")
		srv.Close()
		if err == nil || strings.Contains(err.Error(), ct3737Unsupported) || strings.Contains(text, ct3737Unsupported) {
			t.Errorf("%s: %v / %q, must not be the unsupported-server sentence", tc.name, err, text)
		}
		if got := exitCodeFor(err); got != tc.exit {
			t.Errorf("%s: exit %d (%v), want %d", tc.name, got, err, tc.exit)
		}
		if sends.Load() != 1 {
			t.Errorf("%s: sent %d times, want 1", tc.name, sends.Load())
		}
	}
	var sends atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sends.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	_, err := mgRun(t, srv.URL, "chat", "turn", "c", "--welcome", "--client-key", "k", "--ai-config-choice", "default")
	if got := exitCodeFor(err); got != exitcode.Unavailable || sends.Load() != 1 {
		t.Errorf("transport loss: exit %d (%v), sent %d; want 7 and 1", got, err, sends.Load())
	}
}

// 3. A rerun with the same supplied key is sent with that key unchanged, shows
// the stored result as replayed, and is one request per invocation; a different
// choice on the replay is only sent, never turned into a second call.
func TestChatTurnReplaySameKey3737(t *testing.T) {
	stored := strings.Replace(ct3737Welcome, `"replayed":false`, `"replayed":true`, 1)
	url, captured, count := mgCountingGraphQL(t, map[string]string{ctOptionsOp: stored})
	for i, choice := range []string{"default", "cfg_other"} {
		out, err := mgRun(t, url, "chat", "turn", "chat1", "--welcome", "--client-key", "same-key", "--ai-config-choice", choice)
		if err != nil {
			t.Fatal(err)
		}
		ct3737Want(t, captured[ctOptionsOp], map[string]any{"chatId": "chat1", "clientKey": "same-key", "aiConfigChoice": choice})
		if !strings.Contains(out, "replayed: yes") {
			t.Errorf("run %d: %q does not show the replay", i, out)
		}
		if count(ctOptionsOp) != i+1 {
			t.Errorf("run %d: %d requests in total, want one per invocation", i, count(ctOptionsOp))
		}
	}
	// A new key is a new attempt: it goes out as given.
	if _, err := mgRun(t, url, "chat", "turn", "chat1", "--welcome", "--client-key", "new-key"); err != nil {
		t.Fatal(err)
	}
	ct3737Want(t, captured[ctOptionsOp], map[string]any{"chatId": "chat1", "clientKey": "new-key"})
}

// 4. WELCOME_SUPERSEDED: exit 1, the text says why and what to do, --json is
// the server's state and errorCode unchanged, no retry, and the same key's
// replay is the same outcome with replayed true.
func TestChatTurnWelcomeSuperseded3737(t *testing.T) {
	url, captured, count := mgCountingGraphQL(t, map[string]string{ctOptionsOp: ct3737Superseded})
	args := []string{"chat", "turn", "chat1", "--welcome", "--client-key", "key-s"}
	text, err := mgRun(t, url, args...)
	if got := exitCodeFor(err); got != 1 {
		t.Fatalf("exit %d (%v), want 1", got, err)
	}
	for _, want := range []string{"state: FAILED", "error code: WELCOME_SUPERSEDED", "no greeting was stored because a message arrived first", "needs a new --client-key"} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "reply:") || strings.Contains(text, "assistant message") {
		t.Errorf("text %q shows a reply that was never stored", text)
	}
	out, err := mgRun(t, url, append(args, "--json")...)
	if got := exitCodeFor(err); got != 1 {
		t.Fatalf("--json exit %d (%v), want 1", got, err)
	}
	if want := `{"turnId":"turn-s","state":"FAILED","replayed":false,"assistantMessageId":null,"response":null,"errorCode":"WELCOME_SUPERSEDED"}`; out != want {
		t.Fatalf("--json = %s, want %s", out, want)
	}
	if count(ctOptionsOp) != 2 {
		t.Fatalf("sent %d requests for 2 invocations: the command retried", count(ctOptionsOp))
	}
	ct3737Want(t, captured[ctOptionsOp], map[string]any{"chatId": "chat1", "clientKey": "key-s"})

	url, _, count = mgCountingGraphQL(t, map[string]string{ctOptionsOp: ct3737Replayed})
	out, err = mgRun(t, url, append(args, "--json")...)
	if got := exitCodeFor(err); got != 1 {
		t.Fatalf("replay exit %d (%v), want 1", got, err)
	}
	if !strings.Contains(out, `"replayed":true`) || !strings.Contains(out, `"errorCode":"WELCOME_SUPERSEDED"`) {
		t.Fatalf("replay --json = %s", out)
	}
	if count(ctOptionsOp) != 1 {
		t.Fatalf("replay sent %d requests, want 1", count(ctOptionsOp))
	}
}

// A FAILED turn with another code does not claim a message arrived first.
func TestChatTurnOtherFailureHasNoSupersededText3737(t *testing.T) {
	other := strings.Replace(ct3737Superseded, "WELCOME_SUPERSEDED", "PROVIDER_REFUSED", 1)
	url, _, _ := mgCountingGraphQL(t, map[string]string{ctOptionsOp: other})
	text, err := mgRun(t, url, "chat", "turn", "chat1", "--welcome", "--client-key", "k")
	if exitCodeFor(err) != 1 || strings.Contains(text, "no greeting was stored") {
		t.Fatalf("exit %d, text %q", exitCodeFor(err), text)
	}
}

// Review: the options operation must render exactly what the legacy one renders for the same result — a
// fully populated one with non-default routing, an APPLIED replay with a null response, and every state.
func TestChatTurnOptionsOutputParity3737(t *testing.T) {
	populated := `{"turnId":"t1","state":"APPLIED","replayed":false,"assistantMessageId":"m1","errorCode":null,"response":{"chatEnded":true,"conversationCompleted":true,"conversationHandoff":"agent-7","detourReturned":true,"displayMessage":"Bye now","newStageName":"wrap-up","offTrackReason":"asked about weather","onTrack":false,"rejectedNextStage":"billing","routingSkipped":true,"stageTransitioned":true}}`
	replay := `{"turnId":"t2","state":"APPLIED","replayed":true,"assistantMessageId":null,"errorCode":null,"response":null}`
	wrap := func(r string) string { return `{"data":{"runChatTurn":` + r + `}}` }
	results := []string{populated, replay}
	for _, s := range []string{"FAILED", "UNKNOWN", "PENDING", "RUNNING"} {
		results = append(results, `{"turnId":"t3","state":"`+s+`","replayed":false,"assistantMessageId":null,"errorCode":"X","response":null}`)
	}
	for _, r := range results {
		url, _, _ := mgCountingGraphQL(t, map[string]string{"RunChatTurn": wrap(r), ctOptionsOp: wrap(r)})
		for _, extra := range [][]string{{"--json"}, {}} {
			legacy, lerr := mgRun(t, url, append([]string{"chat", "turn", "c", "--message", "hi", "--client-key", "k"}, extra...)...)
			opts, oerr := mgRun(t, url, append([]string{"chat", "turn", "c", "--message", "hi", "--client-key", "k", "--ai-config-choice", "default"}, extra...)...)
			if legacy != opts || exitCodeFor(lerr) != exitCodeFor(oerr) {
				t.Errorf("%v: legacy %q exit %d, options %q exit %d", extra, legacy, exitCodeFor(lerr), opts, exitCodeFor(oerr))
			}
		}
	}
}
