package cmd

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4673 over amalit-server#9557: mergeUsers refuses with three coded errors when the two accounts' chatbot
// values cannot be settled, and the whole merge rolls back. Each carries only extensions.valueCount. The CLI names the
// code and the count, exits with the state-conflict code (5: nothing about the command line is wrong, and running it
// again cannot change the answer until the accounts' data does), and prints nothing the server sent beyond the count.

// chatbotRefusal4673 is the server's refusal as a GraphQL error body. The message and the extra extensions stand for
// anything a server could add: none of it may be printed.
func chatbotRefusal4673(code, count string) string {
	count2 := ""
	if count != "" {
		count2 = `"valueCount":` + count + `,`
	}
	return `{"errors":[{"message":"SECRET-MESSAGE key=SECRET-KEY","extensions":{"code":"` + code + `",` + count2 +
		`"key":"SECRET-KEY","value":"SECRET-VALUE","person":"SECRET-PERSON","rowId":"SECRET-ROW"}}]}`
}

func runMerge4673(t *testing.T, body string, extra ...string) (calls int, out string, err error) {
	t.Helper()
	gql, _ := captureGraphQLFunc(t, func(string) string {
		calls++
		return body
	})
	f, o := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"user", "merge", "dup", "--into", "alice", "--yes", "--server", gql.URL}, extra...))
	err = root.Execute()
	return calls, o.String(), err
}

func TestUserMerge4673NamesTheCodeAndTheCountForEachRefusal(t *testing.T) {
	for _, code := range []string{"MERGE_CHATBOT_SHAPES_MIXED", "MERGE_CHATBOT_LOG_ENCRYPTED", "MERGE_CHATBOT_LOG_MALFORMED"} {
		t.Run(code, func(t *testing.T) {
			calls, out, err := runMerge4673(t, chatbotRefusal4673(code, "3"))
			if err == nil {
				t.Fatalf("a refused merge is an error; out %q", out)
			}
			if exitCodeFor(err) != exitcode.Conflict {
				t.Errorf("exit %d, want %d (state conflict)", exitCodeFor(err), exitcode.Conflict)
			}
			msg := err.Error()
			if !strings.Contains(msg, code) || !strings.Contains(msg, "3") || !strings.Contains(msg, "nothing was changed") {
				t.Errorf("the refusal names the code, the count and that nothing changed: %q", msg)
			}
			if calls != 1 {
				t.Errorf("a refusal is not retried: %d calls", calls)
			}
		})
	}
}

func TestUserMerge4673PrintsNothingTheServerSentBeyondTheCount(t *testing.T) {
	for _, code := range []string{"MERGE_CHATBOT_SHAPES_MIXED", "MERGE_CHATBOT_LOG_ENCRYPTED", "MERGE_CHATBOT_LOG_MALFORMED"} {
		_, out, err := runMerge4673(t, chatbotRefusal4673(code, "7"), "--json")
		if err == nil {
			t.Fatalf("%s: want an error", code)
		}
		all := err.Error() + "\n" + out + "\n" + api.ServerCodeOf(err)
		for _, secret := range []string{"SECRET-MESSAGE", "SECRET-KEY", "SECRET-VALUE", "SECRET-PERSON", "SECRET-ROW"} {
			if strings.Contains(all, secret) {
				t.Errorf("%s: %q reached the output: %q", code, secret, all)
			}
		}
	}
}

// The --json envelope keeps the server's code, as every coded refusal does (a script tells the three apart by it).
func TestUserMerge4673KeepsTheServerCodeForJSON(t *testing.T) {
	_, _, err := runMerge4673(t, chatbotRefusal4673("MERGE_CHATBOT_LOG_MALFORMED", "2"))
	var sc interface{ ServerCode() string }
	if err == nil || !errors.As(err, &sc) || sc.ServerCode() != "MERGE_CHATBOT_LOG_MALFORMED" {
		t.Fatalf("serverCode must be kept: %v", err)
	}
}

// A count the server did not send, or sent as something else, is never made up or echoed.
func TestUserMerge4673WithoutAUsableCountSaysSoAndPrintsNone(t *testing.T) {
	for name, count := range map[string]string{"absent": "", "a string": `"SECRET-COUNT"`, "negative": "-1", "fraction": "1.5"} {
		_, _, err := runMerge4673(t, chatbotRefusal4673("MERGE_CHATBOT_SHAPES_MIXED", count))
		if err == nil || exitCodeFor(err) != exitcode.Conflict || !strings.Contains(err.Error(), "MERGE_CHATBOT_SHAPES_MIXED") || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(err.Error(), "-1") || strings.Contains(err.Error(), "1.5") {
			t.Errorf("%s: an unusable count is not printed: %v", name, err)
		}
	}
}

// Nothing else about the command changes: the consent refusal still ends as it did, and a success still succeeds.
func TestUserMerge4673LeavesTheOtherRefusalsAlone(t *testing.T) {
	_, _, err := runMerge4673(t, `{"errors":[{"message":"nope","extensions":{"code":"MERGE_CONSENT_REQUIRED"}}]}`)
	if err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("consent refusal: %v (exit %d)", err, exitCodeFor(err))
	}
	_, _, err = runMerge4673(t, `{"errors":[{"message":"x","extensions":{"code":"MERGE_CHATBOT_UNRELATED"}}]}`)
	if err == nil || strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("an unknown code is not one of the three: %v", err)
	}
	var v map[string]any
	_, out, err := runMerge4673(t, `{"data":{"mergeUsers":`+uUserJSON+`}}`, "--json")
	if err != nil || json.Unmarshal([]byte(out), &v) != nil || v["id"] != "usr1" {
		t.Fatalf("success: %v %q", err, out)
	}
}
