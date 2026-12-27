package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#3709 (hadron-server#6103, cor:cht:020:01): the lower chat turn and judge
// limits an Agent and an App store. The server replaces ALL limits on a write, so the
// CLI reads the stored object, merges the change and sends the result. The CLI copies
// no maximum: above-maximum is the server's BAD_USER_INPUT, shown as returned.

const (
	maxima3709    = `{"inputChars":8000,"historyMessages":50,"historyChars":40000,"outputTokens":4096,"judgeOutputTokens":1024,"modelCallMs":120000,"requestMs":300000}`
	storedLim3709 = `{"requestMs":900,"futureKey":7}`
)

func agentWithLimits3709(limits string) string {
	return strings.Replace(agentJSON, `"usesTasks":true,`, `"usesTasks":true,"chatTurnLimits":`+limits+`,`, 1)
}

// wireLimits is the chatTurnLimits value of a recorded write.
func wireLimits3709(t *testing.T, c attnCall) string {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(c.RawVars, &raw); err != nil {
		t.Fatal(err)
	}
	v, ok := raw["chatTurnLimits"]
	if !ok {
		t.Fatalf("no chatTurnLimits on the wire: %s", c.RawVars)
	}
	return string(v)
}

type target3709 struct {
	name, get, set, getField, setField string
	argv                               []string
	setReply                           func(limits string) string
}

func targets3709() []target3709 {
	return []target3709{
		{"agent", "GetAgentChatTurnLimits", "SetAgentChatTurnLimits", "agent", "updateAgent",
			[]string{"agent", "update", "agt1"},
			func(l string) string { return `{"data":{"updateAgent":` + agentWithLimits3709(l) + `}}` }},
		{"app", "GetAppChatTurnLimits", "SetAppChatTurnLimits", "app", "updateApp",
			[]string{"app", "update", "hrn:app:acme.com:support", "--yes"},
			func(l string) string {
				return `{"data":{"updateApp":{"id":"app1","urn":"hrn:app:acme.com:support","name":"Support","sessionTimeoutSeconds":3600,"chatTurnLimits":` + l + `}}}`
			}},
	}
}

func responses3709(tg target3709, stored, reply string) map[string]string {
	return map[string]string{
		tg.get: `{"data":{"` + tg.getField + `":{"id":"x1","chatTurnLimits":` + stored + `},"chatTurnLimitMaximums":` + maxima3709 + `}}`,
		tg.set: tg.setReply(reply),
	}
}

// Kills: a key dropped from the flag set, a write that replaces instead of merging.
func TestEachChatLimitIsSetOnAnAgentAndAnAppAndKeepsTheOthers3709(t *testing.T) {
	for _, tg := range targets3709() {
		for _, key := range []string{"inputChars", "historyMessages", "historyChars", "outputTokens", "judgeOutputTokens", "modelCallMs", "requestMs"} {
			t.Run(tg.name+"/"+key, func(t *testing.T) {
				want := `{"futureKey":7,"` + key + `":42,"requestMs":900}`
				if key == "requestMs" {
					want = `{"futureKey":7,"requestMs":42}`
				}
				calls, out, err := runTeamTask(t, responses3709(tg, storedLim3709, want), append(append([]string{}, tg.argv...), "--chat-limit", key+"=42")...)
				if err != nil {
					t.Fatal(err)
				}
				if got := wireLimits3709(t, findCall(t, calls, tg.set)); got != want {
					t.Fatalf("sent %s, want %s", got, want)
				}
				if !strings.Contains(out, key+": 42") {
					t.Fatalf("the receipt must show the stored limit:\n%s", out)
				}
			})
		}
	}
}

// Kills: a clear that wipes the other stored limits; a last clear that sends {}.
func TestClearingOneKeepsTheRestAndTheLastClearSendsNull3709(t *testing.T) {
	for _, tg := range targets3709() {
		t.Run(tg.name, func(t *testing.T) {
			calls, _, err := runTeamTask(t, responses3709(tg, `{"inputChars":5,"requestMs":900}`, `{"requestMs":900}`), append(append([]string{}, tg.argv...), "--clear-chat-limit", "inputChars")...)
			if err != nil {
				t.Fatal(err)
			}
			if got := wireLimits3709(t, findCall(t, calls, tg.set)); got != `{"requestMs":900}` {
				t.Fatalf("sent %s", got)
			}
			calls, _, err = runTeamTask(t, responses3709(tg, `{"inputChars":5}`, `null`), append(append([]string{}, tg.argv...), "--clear-chat-limit", "inputChars")...)
			if err != nil {
				t.Fatal(err)
			}
			if got := wireLimits3709(t, findCall(t, calls, tg.set)); got != "null" {
				t.Fatalf("the last clear must send null, sent %s", got)
			}
			calls, _, err = runTeamTask(t, responses3709(tg, `{"inputChars":5,"requestMs":9}`, `null`), append(append([]string{}, tg.argv...), "--clear-chat-limits")...)
			if err != nil {
				t.Fatal(err)
			}
			if got := wireLimits3709(t, findCall(t, calls, tg.set)); got != "null" {
				t.Fatalf("--clear-chat-limits must send null, sent %s", got)
			}
		})
	}
}

// Kills: a value the CLI checks against a copied maximum; a refusal swallowed.
func TestAServerRefusalIsShownAndNothingElseIsSent3709(t *testing.T) {
	for _, tg := range targets3709() {
		t.Run(tg.name, func(t *testing.T) {
			resp := responses3709(tg, `null`, ``)
			resp[tg.set] = `{"errors":[{"message":"chatTurnLimits.inputChars must be a whole number from 1 to 8000","extensions":{"code":"BAD_USER_INPUT"}}]}`
			argv := append(append([]string{}, tg.argv...), "--chat-limit", "inputChars=999999999")
			if tg.name == "agent" {
				argv = append(argv, "--name", "Renamed")
			}
			calls, _, err := runTeamTask(t, resp, argv...)
			if err == nil || exitCodeFor(err) == 0 || !strings.Contains(err.Error(), "inputChars") {
				t.Fatalf("want the server's field error and a non-zero exit, got %v", err)
			}
			for _, c := range *calls {
				if c.Op == "UpdateAgent" || c.Op == "UpdateApp" || strings.HasPrefix(c.Op, "UpdateAppSettings") {
					t.Fatalf("the rest of the command was sent after a refused limit: %s", c.Op)
				}
			}
		})
	}
}

// Kills: a local check that lets a bad value through, or that sends a request first.
func TestABadLimitIsRefusedBeforeAnyRequest3709(t *testing.T) {
	for _, tg := range targets3709() {
		for _, bad := range [][]string{
			{"--chat-limit", "inputChars=0"}, {"--chat-limit", "inputChars=-1"}, {"--chat-limit", "inputChars=1.5"},
			{"--chat-limit", "inputChars=x"}, {"--chat-limit", "nope=5"}, {"--clear-chat-limit", "criterionChars"},
		} {
			calls, _, err := runTeamTask(t, responses3709(tg, `null`, `null`), append(append([]string{}, tg.argv...), bad...)...)
			if err == nil || exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
				t.Errorf("%s %v: err=%v requests=%d, want a usage refusal and no request", tg.name, bad, err, len(*calls))
			}
		}
	}
}

// Kills: --json losing the new fields, or the old fields moving.
func TestAgentAndAppGetShowTheLimitsAndTheMaximaInJSON3709(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{
		"GetAgent":               `{"data":{"agent":` + agentJSON + `}}`,
		"GetAgentChatTurnLimits": `{"data":{"agent":{"id":"agt1","chatTurnLimits":{"inputChars":5,"futureKey":1}},"chatTurnLimitMaximums":` + maxima3709 + `}}`,
	}, "agent", "get", "agt1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct {
		ID                    string           `json:"id"`
		ChatTurnLimits        map[string]int64 `json:"chatTurnLimits"`
		ChatTurnLimitMaximums map[string]int64 `json:"chatTurnLimitMaximums"`
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil || dto.ID == "" || len(dto.ChatTurnLimits) != 1 || dto.ChatTurnLimits["inputChars"] != 5 || dto.ChatTurnLimitMaximums["inputChars"] != 8000 {
		t.Fatalf("%v\n%s", err, out)
	}
	_, text, err := runTeamTask(t, map[string]string{
		"GetAgent":               `{"data":{"agent":` + agentJSON + `}}`,
		"GetAgentChatTurnLimits": `{"data":{"agent":{"id":"agt1","chatTurnLimits":{"inputChars":5}},"chatTurnLimitMaximums":` + maxima3709 + `}}`,
	}, "agent", "get", "agt1")
	if err != nil || !strings.Contains(text, "inputChars: 5 (platform maximum 8000)") {
		t.Fatalf("%v\n%s", err, text)
	}
}

// Kills: a server before #6103 breaking `agent get`.
func TestAgentGetStillAnswersOnAServerWithoutTheLimits3709(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{
		"GetAgent":               `{"data":{"agent":` + agentJSON + `}}`,
		"GetAgentChatTurnLimits": `{"errors":[{"message":"Cannot query field \"chatTurnLimits\" on type \"Agent\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"chatTurnLimitMaximums\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
	}, "agent", "get", "agt1", "--json")
	if err != nil || strings.Contains(out, "chatTurnLimit") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Kills: limit variables on a write that did not ask for them.
func TestAWriteWithoutALimitFlagSendsNoLimit3709(t *testing.T) {
	calls, _, err := runTeamTask(t, map[string]string{"UpdateAgent": `{"data":{"updateAgent":` + agentJSON + `}}`}, "agent", "update", "agt1", "--name", "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range *calls {
		if strings.Contains(string(c.RawVars), "chatTurnLimits") || strings.Contains(c.Op, "ChatTurnLimits") {
			t.Fatalf("a limit went out without a flag: %s %s", c.Op, c.RawVars)
		}
	}
}

// BLIND F1: an App whose stored limits read null is treated as unset (the server answers null
// for none set AND for a member's projection, which cannot write at all). Pins that reading.
// Kills: a null read that fails, or one that invents keys.
func TestANullStoredLimitsReadIsTreatedAsUnset3709(t *testing.T) {
	for _, tg := range targets3709() {
		t.Run(tg.name, func(t *testing.T) {
			calls, _, err := runTeamTask(t, responses3709(tg, `null`, `{"requestMs":42}`), append(append([]string{}, tg.argv...), "--chat-limit", "requestMs=42")...)
			if err != nil {
				t.Fatal(err)
			}
			if got := wireLimits3709(t, findCall(t, calls, tg.set)); got != `{"requestMs":42}` {
				t.Fatalf("sent %s", got)
			}
		})
	}
}

// BLIND F3: a limit flag next to another setting writes both, once each, and the receipt
// carries both. Kills: otherChanges arithmetic that skips the other write, a later write that
// overwrites the limits in the receipt.
func TestALimitFlagBesideAnotherSettingWritesBoth3709(t *testing.T) {
	cases := []struct {
		tg     target3709
		extra  []string
		other  string
		reply  string
		nameIn string
	}{
		{targets3709()[0], []string{"--name", "Renamed"}, "UpdateAgent", "", ""},
		{targets3709()[1], []string{"--name", "Renamed"}, "UpdateApp", `{"data":{"updateApp":{"id":"app1","urn":"hrn:app:acme.com:support","name":"Renamed","sessionTimeoutSeconds":3600}}}`, ""},
	}
	for _, c := range cases {
		t.Run(c.tg.name, func(t *testing.T) {
			resp := responses3709(c.tg, `{"requestMs":900}`, `{"requestMs":42}`)
			if c.reply != "" {
				resp[c.other] = c.reply
			}
			if c.tg.name == "agent" {
				resp[c.other] = `{"data":{"updateAgent":` + agentWithLimits3709(`null`) + `}}`
			}
			argv := append(append([]string{}, c.tg.argv...), "--chat-limit", "requestMs=42")
			argv = append(argv, c.extra...)
			argv = append(argv, "--json")
			calls, out, err := runTeamTask(t, resp, argv...)
			if err != nil {
				t.Fatal(err)
			}
			if got := wireLimits3709(t, findCall(t, calls, c.tg.set)); got != `{"requestMs":42}` {
				t.Fatalf("limits sent %s", got)
			}
			if findCall(t, calls, c.other).Op != c.other {
				t.Fatalf("the other setting was not written")
			}
			var dto struct {
				ChatTurnLimits map[string]int64 `json:"chatTurnLimits"`
			}
			if err := json.Unmarshal([]byte(out), &dto); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if dto.ChatTurnLimits["requestMs"] != 42 {
				t.Fatalf("the receipt lost the written limits after the second write:\n%s", out)
			}
		})
	}
}

// BLIND F2: when the App's other write fails after the limits were written, say so.
// Kills: a plain error that reads as "nothing changed".
func TestAnAppUpdateThatFailsAfterTheLimitsSaysTheyWereWritten3709(t *testing.T) {
	tg := targets3709()[1]
	resp := responses3709(tg, `{"requestMs":900}`, `{"requestMs":42}`)
	resp["UpdateApp"] = `{"errors":[{"message":"name taken","extensions":{"code":"BAD_USER_INPUT"}}]}`
	argv := append(append([]string{}, tg.argv...), "--chat-limit", "requestMs=42", "--name", "Renamed")
	_, _, stderr, err := runTeamTaskAll1524(t, resp, argv...)
	if err == nil {
		t.Fatal("want the failure")
	}
	if !strings.Contains(stderr, "chat turn limits were already written") {
		t.Fatalf("no partial-write note on stderr:\n%s", stderr)
	}
}

// BLIND F4 and F6: `app get` shows the stored limits and the maxima, and a reply the CLI cannot
// read is said, not shown as "none set".
func TestAppGetShowsTheLimitsAndSaysAnUnreadableReply3709(t *testing.T) {
	base := func(stored string) map[string]string {
		return map[string]string{
			"GetApp":                `{"data":{"app":{"id":"app1","urn":"hrn:app:acme.com:support","name":"Support","appType":"TEAM","description":null}}}`,
			"GetAppSelfJoin":        `{"data":{"app":{"selfJoin":{"state":"CLOSED","role":null}}}}`,
			"GetAppMetadata":        cb1913Meta,
			"GetAppChatbotAiConfig": cb1913Pinned(""),
			"GetAppMainAgent":       mainOldServer, // cli#4542: not what this test reads
			"GetAppChatTurnLimits":  `{"data":{"app":{"id":"app1","chatTurnLimits":` + stored + `},"chatTurnLimitMaximums":` + maxima3709 + `}}`,
		}
	}
	_, out, _, err := runTeamTaskAll1524(t, base(`{"inputChars":5}`), "app", "get", "hrn:app:acme.com:support")
	if err != nil || !strings.Contains(out, "inputChars: 5 (platform maximum 8000)") {
		t.Fatalf("%v\n%s", err, out)
	}
	_, _, stderr, _ := runTeamTaskAll1524(t, base(`{"requestMs":5.5}`), "app", "get", "hrn:app:acme.com:support")
	if !strings.Contains(stderr, "could not be read") {
		t.Fatalf("an unreadable stored object must be said on stderr, got:\n%s", stderr)
	}
}

// LOCAL F1: an older server rejects chatTurnLimits and chatTurnLimitMaximums together; both
// gets still answer. Kills: one IsFrameworkValidationOnlyFor call per field name.
func TestAppGetStillAnswersOnAServerWithoutTheLimits3709(t *testing.T) {
	resp := map[string]string{
		"GetApp":                `{"data":{"app":{"id":"app1","urn":"hrn:app:acme.com:support","name":"Support","appType":"TEAM","description":null}}}`,
		"GetAppSelfJoin":        `{"data":{"app":{"selfJoin":{"state":"CLOSED","role":null}}}}`,
		"GetAppMetadata":        cb1913Meta,
		"GetAppChatbotAiConfig": cb1913Pinned(""),
		"GetAppMainAgent":       mainOldServer, // cli#4542: not what this test reads
		"GetAppChatTurnLimits":  `{"errors":[{"message":"Cannot query field \"chatTurnLimits\" on type \"App\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"chatTurnLimitMaximums\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
	}
	_, out, err := runTeamTask(t, resp, "app", "get", "hrn:app:acme.com:support", "--json")
	if err != nil || strings.Contains(out, "chatTurnLimit") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// LOCAL F5: clearing the last limit on an Agent says so in text, as `app update` does.
func TestAgentUpdateSaysNoneSetAfterTheLastClear3709(t *testing.T) {
	tg := targets3709()[0]
	_, out, err := runTeamTask(t, responses3709(tg, `{"inputChars":5}`, `null`), append(append([]string{}, tg.argv...), "--clear-chat-limit", "inputChars")...)
	if err != nil || !strings.Contains(out, "none set") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// cli#4172: after a limit write whose reply holds limits this CLI cannot show (only keys it does
// not know, or a value that does not read), the text must not say "none set" over them; it says
// on stderr that they are not shown. Kills: the empty-state line printed over a stored value.
func TestUpdateNeverSaysNoneSetOverLimitsItCannotShow4172(t *testing.T) {
	for _, tg := range targets3709() {
		for name, reply := range map[string]string{"unknown keys only": `{"futureKey":7}`, "unreadable value": `{"requestMs":5.5}`} {
			t.Run(tg.name+"/"+name, func(t *testing.T) {
				argv := append(append([]string{}, tg.argv...), "--chat-limit", "requestMs=42")
				_, out, stderr, err := runTeamTaskAll1524(t, responses3709(tg, `{"requestMs":900}`, reply), argv...)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(out, "none set") {
					t.Fatalf("\"none set\" printed over stored limits:\n%s", out)
				}
				if !strings.Contains(stderr, "not shown") {
					t.Fatalf("no note that the limits are not shown:\n%s", stderr)
				}
			})
		}
	}
}

// cli#4172: the default chat home goes after the chat limits when both are given; the help says so.
func TestAgentUpdateHelpOrdersTheChatLimitsBeforeTheHome4172(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{}, "agent", "update", "--help")
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(out), " ")
	if !strings.Contains(flat, "sent first (after the chat limits, when --chat-limit is also given)") {
		t.Fatalf("help does not give the order of the chat limits and the default chat home")
	}
}
