package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4230: the combined and failure paths of `app update
// --team-dark-window-seconds`, over cli#4221.

const (
	limitsStored4230 = `{"data":{"app":{"id":"capp1","chatTurnLimits":{"requestMs":900}},"chatTurnLimitMaximums":{"requestMs":300000}}}`
	limitsSet4230    = `{"data":{"updateApp":{"id":"capp1","urn":"hrn:app:acme.com:support","name":"FromLimits","sessionTimeoutSeconds":1,"chatTurnLimits":{"requestMs":42}}}}`
	refused4230      = `{"errors":[{"message":"no","extensions":{"code":"BAD_USER_INPUT"}}]}`
)

func combined4230(extra map[string]string) map[string]string {
	r := map[string]string{"GetAppChatTurnLimits": limitsStored4230, "SetAppChatTurnLimits": limitsSet4230}
	for k, v := range extra {
		r[k] = v
	}
	return r
}

// Both earlier writes are named. Kills: dropping either `written` append.
func TestAppUpdateNotesLimitsAndWindowTogether4230(t *testing.T) {
	_, _, errOut, err := runDarkWindow3912(t, combined4230(map[string]string{"SetAppTeamDarkWindow": darkWindowOK3912, "UpdateApp": refused4230}),
		"--chat-limit", "requestMs=42", "--team-dark-window-seconds", "900", "--name", "Desk", "--yes")
	if err == nil || !strings.Contains(errOut, "note: the chat turn limits and the dark-team window were already written before this failure") {
		t.Fatalf("err %v stderr %q", err, errOut)
	}
}

// Limits written, then the window refused: "were", and nothing after is sent.
// Kills: a verb chosen by len(written) alone, and going on after the refusal.
func TestAppUpdateLimitsThenWindowFailure4230(t *testing.T) {
	captured, _, errOut, err := runDarkWindow3912(t, combined4230(map[string]string{"SetAppTeamDarkWindow": refused4230, "UpdateApp": appUpdateOK1058}),
		"--chat-limit", "requestMs=42", "--team-dark-window-seconds", "900", "--name", "Desk", "--yes")
	if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(errOut, "note: the chat turn limits were already written") {
		t.Fatalf("err %v stderr %q", err, errOut)
	}
	if _, sent := captured["UpdateApp"]; sent {
		t.Error("the other settings were sent after the window was refused")
	}
}

// The window with another setting: both sent, the receipt from the later write.
// Kills: taking the receipt from the window reply when other settings were written.
func TestAppUpdateWindowWithOtherSettings4230(t *testing.T) {
	later := strings.Replace(appUpdateOK1058, `"name":"Support"`, `"name":"FromUpdate"`, 1)
	captured, out, errOut, err := runDarkWindow3912(t, map[string]string{"SetAppTeamDarkWindow": darkWindowOK3912, "UpdateApp": later},
		"--team-dark-window-seconds", "900", "--name", "Desk", "--yes", "--json")
	if err != nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if len(captured) != 2 || !strings.Contains(out, `"name": "FromUpdate"`) || !strings.Contains(out, "teamDarkWindowSeconds") {
		t.Fatalf("requests %v out %s", captured, out)
	}
}

// The window with chat limits only: no third write, the receipt from the window reply.
// Kills: counting the window among the other changes.
func TestAppUpdateWindowWithChatLimitsOnly4230(t *testing.T) {
	captured, out, errOut, err := runDarkWindow3912(t, combined4230(map[string]string{"SetAppTeamDarkWindow": darkWindowOK3912}),
		"--chat-limit", "requestMs=42", "--team-dark-window-seconds", "900", "--yes", "--json")
	if err != nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if _, sent := captured["UpdateApp"]; sent || !strings.Contains(out, `"name": "Support"`) {
		t.Fatalf("requests %v out %s", captured, out)
	}
}

// updateApp: null on the window write is an unknown outcome, and nothing follows.
// Kills: reading a null App as success.
func TestAppUpdateWindowNullReplyIsUnknown4230(t *testing.T) {
	captured, out, _, err := runDarkWindow3912(t, map[string]string{"SetAppTeamDarkWindow": `{"data":{"updateApp":null}}`, "UpdateApp": appUpdateOK1058},
		"--team-dark-window-seconds", "900", "--name", "Desk", "--yes")
	if err == nil || exitCodeFor(err) != exitcode.Unavailable || !strings.Contains(err.Error(), "outcome unknown") {
		t.Fatalf("err %v", err)
	}
	if _, sent := captured["UpdateApp"]; sent || strings.Contains(out, "Updated") {
		t.Errorf("requests %v out %q", captured, out)
	}
}

// A transport failure on the window write is an unknown outcome, sent once.
// Kills: returning the mapped error without the unknown-outcome wording, and a retry.
func TestAppUpdateWindowTransportFailureIsUnknown4230(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		calls++
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"app", "update", appRef1058, "--team-dark-window-seconds", "900", "--name", "Desk", "--yes", "--server", srv.URL})
	err := root.Execute()
	if err == nil || exitCodeFor(err) != exitcode.Unavailable || !strings.Contains(err.Error(), "outcome unknown") || calls != 1 {
		t.Fatalf("err %v calls %d", err, calls)
	}
}

// The help says what an older server does, and the range and default agree
// with the one source everywhere they are written.
func TestAppUpdateDarkWindowHelp4230(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(out)
	root.SetArgs([]string{"app", "update", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(out.String()), " ")
	if !strings.Contains(help, "A server older than 2026-12-15") || !strings.Contains(help, "the other settings are not written") {
		t.Errorf("help says nothing about an older server:\n%s", out)
	}
	doc, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := cmdutil.DarkWindowRangeHelp + ", default " + cmdutil.DarkWindowDefaultHelp; !strings.Contains(string(doc), want) {
		t.Errorf("agentic-usage.md lacks %q", want)
	}
}
