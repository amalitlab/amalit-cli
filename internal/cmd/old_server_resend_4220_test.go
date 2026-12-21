package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4220 F9 and the older-server tests of the #4208 LOCAL seat: every command that selects a field a server may not
// have keeps working against one that does not. The fake is an older server: it refuses, at validation, a document that
// selects one of the newer fields (a pathless GRAPHQL_VALIDATION_FAILED), and answers a document without them. The
// command must send exactly one rejected request and one resend, and the resend must not select the field.

var oldServerFields4220 = map[string]string{
	"eventReasons":      "Ticker",
	"eventTag":          "Ticker",
	"eventAssigneeRole": "Ticker",
	"optOuts":           "WorkerWakeSettings",
	"eventType":         "DueTaskReason",
}

func selects4220(query, name string) bool {
	return regexp.MustCompile(`\b` + name + `\b`).MatchString(query)
}

// oldServer4220 answers each operation from answers, and refuses a document that selects a newer field.
func oldServer4220(t *testing.T, answers map[string]string) (url string, calls *[]snapshotCall1614) {
	t.Helper()
	srv, c := snapshotServer1614(t, func(call snapshotCall1614) string {
		// A real server reports every unknown field of a document in one envelope.
		var errs []string
		for _, name := range []string{"eventReasons", "eventTag", "eventAssigneeRole", "optOuts", "eventType"} {
			if selects4220(call.Query, name) {
				errs = append(errs, fmt.Sprintf(`{"message":"Cannot query field \"%s\" on type \"%s\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`, name, oldServerFields4220[name]))
			}
		}
		if len(errs) > 0 {
			return `{"errors":[` + strings.Join(errs, ",") + `]}`
		}
		if call.OperationName == "GetBoundSessionEnd" {
			return `{"data":{"session":{"id":"s-new","endedAt":null,"endReason":null}}}`
		}
		if a, ok := answers[call.OperationName]; ok {
			return a
		}
		t.Errorf("unexpected operation %s", call.OperationName)
		return `{"data":null}`
	})
	return srv.URL, c
}

// opCalls4220 is the calls of the operations named, in order.
func opCalls4220(calls []snapshotCall1614, ops ...string) []snapshotCall1614 {
	var out []snapshotCall1614
	for _, c := range calls {
		for _, op := range ops {
			if c.OperationName == op {
				out = append(out, c)
			}
		}
	}
	return out
}

// pinnedResend4220 asserts the operation went out twice, the second time without any newer field, and not a third.
func pinnedResend4220(t *testing.T, calls []snapshotCall1614, ops ...string) {
	t.Helper()
	got := opCalls4220(calls, ops...)
	if len(got) != 2 {
		t.Fatalf("%v sent %d times, want a rejected request and one resend: %+v", ops, len(got), got)
	}
	for name := range oldServerFields4220 {
		if selects4220(got[1].Query, name) {
			t.Errorf("the resend still selects %s: %s", name, got[1].Query)
		}
	}
}

func run4220(t *testing.T, url string, args ...string) (string, error) {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{}, args...), "--server", url))
	err := root.Execute()
	return out.String(), err
}

const subscribersEmpty4220 = `{"data":{"ticker":{"subscribers":{"items":[],"hasNextPage":false,"endCursor":null}}}}`

func TestOlderServerTickerReads4220(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		answers map[string]string
		ops     []string
	}{
		{"ticker get", []string{"ticker", "get", tickerRef, "--json", "--app", "acme.com:ops"}, map[string]string{"GetTicker": `{"data":{"ticker":` + tickerFixture + `}}`, "TickerSubscribers": subscribersEmpty4220}, []string{"GetTicker"}},
		{"ticker list", []string{"ticker", "list", "--json", "--app", "acme.com:ops"}, map[string]string{"ListTickersPage": `{"data":{"tickersPage":{"total":1,"hasMore":false,"items":[` + tickerFixture + `]}}}`, "TickerSubscribers": subscribersEmpty4220}, []string{"ListTickersPage"}},
		{"ticker update", []string{"ticker", "update", tickerRef, "--enabled=false", "--json"}, map[string]string{"UpdateTicker": `{"data":{"updateTicker":` + tickerFixture + `}}`}, []string{"UpdateTicker"}},
		{"ticker create", []string{"ticker", "create", "--name", "daily", "--cadence-seconds", "600", "--json", "--app", "acme.com:ops"}, map[string]string{"CreateTicker": `{"data":{"createTicker":` + tickerFixture + `}}`}, []string{"CreateTicker"}},
		{"team wakes due", []string{"team", "wakes", "due", "--json", "--app", "acme.com:ops"}, map[string]string{"TeamDueWakes": c1279Page("OK", 0, c1279TickWake)}, []string{"TeamDueWakes"}},
		{"team wakes due --preview", []string{"team", "wakes", "due", "--preview", "--json", "--app", "acme.com:ops"}, map[string]string{"TeamDueWakesPreview": c1279Page("OK", 0, c1279TickWake)}, []string{"TeamDueWakesPreview"}},
		{"ticker apply-templates", []string{"ticker", "apply-templates", "--worker", workerRef, "--json"}, map[string]string{"ApplyAgentTickerTemplates": `{"data":{"applyAgentTickerTemplates":{"created":[],"alreadyPresent":[]}}}`}, []string{"ApplyAgentTickerTemplates"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			url, calls := oldServer4220(t, c.answers)
			if _, err := run4220(t, url, c.args...); err != nil {
				t.Fatalf("an older server must still work: %v", err)
			}
			pinnedResend4220(t, *calls, c.ops...)
		})
	}
}

// The wake settings read and write: each stops working against an older server if the field-dropping wrapper is
// taken off, as do the ticker reads above.
func TestOlderServerWakeSettings4220(t *testing.T) {
	cases := []struct {
		name string
		args []string
		op   string
		ans  string
	}{
		{"wake-settings get", []string{"team", "wake-settings", "get", "--worker", c1292Worker, "--json"}, "WorkerWakeSettings", `{"data":{"workerWakeSettings":` + c1292Stored + `}}`},
		{"wake-settings set", []string{"team", "wake-settings", "set", "--worker", c1292Worker, "--mentions", "immediate", "--json"}, "SetWorkerWakeSettings", `{"data":{"setWorkerWakeSettings":` + c1292Stored + `}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			url, calls := oldServer4220(t, map[string]string{c.op: c.ans})
			out, err := run4220(t, url, c.args...)
			if err != nil {
				t.Fatalf("an older server must still work: %v", err)
			}
			pinnedResend4220(t, *calls, c.op)
			var got map[string]any
			if e := json.Unmarshal([]byte(out), &got); e != nil {
				t.Fatalf("%v: %q", e, out)
			}
			if _, has := got["optOuts"]; has {
				t.Errorf("optOuts is absent from the output of a server without it: %v", got)
			}
		})
	}
}

// The instructed variants go through the same wrapper (the worker's session is attached by the binding).
func TestOlderServerInstructedVariants4220(t *testing.T) {
	cases := []struct {
		name string
		args []string
		op   string
		ans  string
	}{
		{"ticker update --instruction", []string{"ticker", "update", tickerRef, "--enabled=false", "--instruction", tk2773Claim, "--json"}, "UpdateTickerInstructed", `{"data":{"updateTicker":` + tickerFixture + `}}`},
		{"team wakes due --instruction", []string{"team", "wakes", "due", "--instruction", tk2773Claim, "--json", "--app", "acme.com:ops"}, "TeamDueWakesInstructed", c1279Page("OK", 0, c1279TickWake)},
		{"team wakes due --preview --instruction", []string{"team", "wakes", "due", "--preview", "--instruction", tk2773Claim, "--json", "--app", "acme.com:ops"}, "TeamDueWakesPreviewInstructed", c1279Page("OK", 0, c1279TickWake)},
		{"wake-settings set --instruction", []string{"team", "wake-settings", "set", "--worker", c1292Worker, "--mentions", "immediate", "--instruction", tk2773Claim, "--json"}, "SetWorkerWakeSettingsInstructed", `{"data":{"setWorkerWakeSettings":` + c1292Stored + `}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			teamGitDir(t)
			url, calls := oldServer4220(t, map[string]string{c.op: c.ans, "TeamAppIdentity": `{"data":{"app":null}}`})
			writeTeamBindingIn(t, os.Getenv(team.GitDirEnv), url)
			if _, err := run4220(t, url, c.args...); err != nil {
				t.Fatalf("an older server must still work: %v", err)
			}
			pinnedResend4220(t, *calls, c.op)
		})
	}
}

// Naming an event flag on a server that predates them is refused before anything is written, in one request: the
// fields are INPUT it needs, so dropping them would write a narrower ticker than the person asked for. A flagged write
// is not wrapped and still selects the event fields, so two older servers answer it: one that coerces the variables
// first (the input type lacks the field) and one that validates the document first (the selection is unknown).
func TestOlderServerRefusesAnEventFlagOnAWrite4220(t *testing.T) {
	answers := map[string]string{
		"input coerced first":      `{"errors":[{"message":"Variable \"$input\" got invalid value; Field \"eventReasons\" is not defined by type \"%s\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"document validated first": `{"errors":[{"message":"Cannot query field \"eventReasons\" on type \"Ticker\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"eventTag\" on type \"Ticker\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"eventAssigneeRole\" on type \"Ticker\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
	}
	writes := []struct {
		name, op, input string
		args            []string
	}{
		{"create --event-reasons", "CreateTicker", "CreateTickerInput", []string{"ticker", "create", "--name", "daily", "--cadence-seconds", "600", "--event-reasons", "task:task.finished"}},
		{"create --event-tag", "CreateTicker", "CreateTickerInput", []string{"ticker", "create", "--name", "daily", "--cadence-seconds", "600", "--event-tag", "release"}},
		{"update --event-reasons", "UpdateTicker", "TickerPatch", []string{"ticker", "update", tickerRef, "--event-reasons", "task:task.finished"}},
		{"update --event-assignee-role", "UpdateTicker", "TickerPatch", []string{"ticker", "update", tickerRef, "--event-assignee-role", "cli-engineer"}},
		{"update --clear-event-tag", "UpdateTicker", "TickerPatch", []string{"ticker", "update", tickerRef, "--clear-event-tag"}},
		{"update --clear-event-assignee-role", "UpdateTicker", "TickerPatch", []string{"ticker", "update", tickerRef, "--clear-event-assignee-role"}},
	}
	for order, body := range answers {
		for _, w := range writes {
			t.Run(order+"/"+w.name, func(t *testing.T) {
				reply := body
				if strings.Contains(body, "%s") {
					reply = fmt.Sprintf(body, w.input)
				}
				srv, calls := snapshotServer1614(t, func(snapshotCall1614) string { return reply })
				_, err := run4220(t, srv.URL, append(append([]string{}, w.args...), "--app", "acme.com:ops")...)
				if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "nothing was written") {
					t.Fatalf("refused plainly, exit 2: exit=%d %v", exitCodeFor(err), err)
				}
				if got := opCalls4220(*calls, w.op); len(got) != 1 {
					t.Errorf("one request, never a resend with narrower input: %d", len(got))
				}
			})
		}
	}
}

// cli#4220 F4: a clear flag that is given false is refused before the network, like --clear-event-reasons.
func TestClearEventFlagsRefuseFalse4220(t *testing.T) {
	for _, flag := range []string{"--clear-event-tag=false", "--clear-event-assignee-role=false"} {
		t.Run(flag, func(t *testing.T) {
			srv, calls := snapshotServer1614(t, func(snapshotCall1614) string { return `{"data":null}` })
			_, err := run4220(t, srv.URL, "ticker", "update", tickerRef, flag)
			if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "takes no value") {
				t.Fatalf("want a usage refusal, got exit %d: %v", exitCodeFor(err), err)
			}
			if len(*calls) != 0 {
				t.Errorf("refused before any request, sent %d", len(*calls))
			}
		})
	}
}
