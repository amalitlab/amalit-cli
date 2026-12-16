package cmd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#4026 (hadron-server#5547): `app reinstall` calls
// reinstallAppWithGrantReport and shows the install report. The server keeps no
// copy of the report, so this output is the only one.

const reinstallOp4026 = "ReinstallAppWithGrantReport"

func reinstallReply4026(app, report string) string {
	return `{"data":{"reinstallAppWithGrantReport":{"app":` + app + `,"grantRequests":` + report + `}}}`
}

const (
	reinstallFilled4026 = `{"written":[{"grantId":"grant-w","requestNodeId":"node-w","appId":"app-w"}],"alreadyPending":[],"skipped":[{"reason":"NO_ACTION","requestNodeId":"node-s","appId":"app-s"}]}`
	reinstallEmpty4026  = `{"written":[],"alreadyPending":[],"skipped":[]}`
)

func reinstall4026(t *testing.T, reply string, extra ...string) (string, []string, error) {
	t.Helper()
	out, captured, calls, err := runLifecycleOrdered(t, map[string]string{reinstallOp4026: reply},
		append([]string{"app", "reinstall", lifecycleID}, extra...)...)
	raw, ok := captured[reinstallOp4026]
	if !ok {
		t.Fatalf("%s was never sent (calls %v, err %v)", reinstallOp4026, calls, err)
	}
	var vars map[string]any
	if e := json.Unmarshal(raw, &vars); e != nil || vars["ref"] != lifecycleID {
		t.Errorf("variables %s, want ref %s", raw, lifecycleID)
	}
	return out, calls, err
}

func decode4026(t *testing.T, out string) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	return got
}

func TestAppReinstall4026ShowsAFilledReport(t *testing.T) {
	reply := reinstallReply4026(`{"id":"`+lifecycleID+`"}`, reinstallFilled4026)
	out, calls, err := reinstall4026(t, reply)
	if err != nil || !reflect.DeepEqual(calls, []string{reinstallOp4026}) {
		t.Fatalf("err %v calls %v", err, calls)
	}
	for _, w := range []string{"App " + lifecycleID + " is installed", "1 written, 0 already pending, 1 skipped",
		"grant grant-w from request node node-w in App app-w", "skipped: NO_ACTION", "node-s"} {
		if !strings.Contains(out, w) {
			t.Errorf("text lacks %q:\n%s", w, out)
		}
	}
	out, _, err = reinstall4026(t, reply, "--json")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"app": lifecycleID, "status": "installed", "grantRequestsStatus": "reported",
		"grantRequests": map[string]any{
			"written":        []any{map[string]any{"grantId": "grant-w", "requestNodeId": "node-w", "appId": "app-w"}},
			"alreadyPending": []any{},
			"skipped":        []any{map[string]any{"reason": "NO_ACTION", "requestNodeId": "node-s", "appId": "app-s"}},
		},
	}
	if got := decode4026(t, out); !reflect.DeepEqual(got, want) {
		t.Errorf("json %v, want %v", got, want)
	}
}

// An empty report, with the App and without it (a platform admin on a person's
// App gets app: null): both succeed, keep the caller's ref and say that empty
// does not mean nothing was written. The query does not select app, so the CLI
// decodes the same data either way; if it starts to, cover app: null for real.
func TestAppReinstall4026EmptyReportAndNullApp(t *testing.T) {
	if doc := strings.Join(strings.Fields(gen.ReinstallAppWithGrantReport_Operation), " "); strings.Contains(doc, "app {") {
		t.Errorf("the document now selects app: %s", doc)
	}
	for name, app := range map[string]string{"app returned": `{"id":"` + lifecycleID + `"}`, "app null": `null`} {
		reply := reinstallReply4026(app, reinstallEmpty4026)
		out, calls, err := reinstall4026(t, reply)
		if exitCodeFor(err) != exitcode.OK || len(calls) != 1 {
			t.Fatalf("%s: err %v calls %v", name, err, calls)
		}
		want := "✓ App " + lifecycleID + " is installed: the same App, with its id, keys, members and memories.\n" +
			"grant requests: none reported (the report covers only the Apps you manage, so this does not mean nothing was written)\n"
		if out != want {
			t.Errorf("%s: text %q, want %q", name, out, want)
		}
		out, _, err = reinstall4026(t, reply, "--json")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		wantJSON := map[string]any{
			"app": lifecycleID, "status": "installed", "grantRequestsStatus": "reported",
			"grantRequests": map[string]any{"written": []any{}, "alreadyPending": []any{}, "skipped": []any{}},
		}
		if got := decode4026(t, out); !reflect.DeepEqual(got, wantJSON) {
			t.Errorf("%s: json %v, want %v", name, got, wantJSON)
		}
	}
}

const unknownReinstallReport4026 = `{"errors":[{"message":"Cannot query field \"reinstallAppWithGrantReport\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

func TestAppReinstall4026OldServerRunsTheLegacyMutationAndReportsUnavailable(t *testing.T) {
	responses := map[string]string{
		reinstallOp4026: unknownReinstallReport4026,
		"ReinstallApp":  `{"data":{"reinstallApp":true}}`,
	}
	for _, extra := range [][]string{nil, {"--json"}} {
		out, _, calls, err := runLifecycleOrdered(t, responses, append([]string{"app", "reinstall", lifecycleID}, extra...)...)
		if err != nil || !reflect.DeepEqual(calls, []string{reinstallOp4026, "ReinstallApp"}) {
			t.Fatalf("%v: err %v calls %v", extra, err, calls)
		}
		if extra == nil {
			want := "✓ App " + lifecycleID + " is installed: the same App, with its id, keys, members and memories.\n" +
				"grant requests: no report from this server (it predates the grant-request report), so what happened to them is unknown\n"
			if out != want {
				t.Errorf("text %q, want %q", out, want)
			}
			continue
		}
		want := map[string]any{"app": lifecycleID, "status": "installed", "grantRequestsStatus": "unavailable"}
		if got := decode4026(t, out); !reflect.DeepEqual(got, want) {
			t.Errorf("json %v, want %v", got, want)
		}
	}
}

// cli#4041: a successor that answers without its report (a payload with no
// report, or no payload at all) still committed the reinstall. The text covers
// every Agent of the App, not one Agent's install, and says where to look.
func TestAppReinstall4041MissingReport(t *testing.T) {
	for name, reply := range map[string]string{
		"payload without report": `{"data":{"reinstallAppWithGrantReport":{"grantRequests":null}}}`,
		"null payload":           `{"data":{"reinstallAppWithGrantReport":null}}`,
	} {
		t.Run(name, func(t *testing.T) {
			out, calls, err := reinstall4026(t, reply)
			if err != nil || !reflect.DeepEqual(calls, []string{reinstallOp4026}) {
				t.Fatalf("err %v calls %v", err, calls)
			}
			want := "✓ App " + lifecycleID + " is installed: the same App, with its id, keys, members and memories.\n" +
				"grant requests: the server sent no report (a contract break, not an empty report) and it cannot be fetched again; " +
				"check the pending grants of each App concerned with \"hadron team grant app-list <app-ref>\"\n"
			if out != want {
				t.Errorf("text %q, want %q", out, want)
			}
			out, _, err = reinstall4026(t, reply, "--json")
			if err != nil {
				t.Fatal(err)
			}
			wantJSON := map[string]any{"app": lifecycleID, "status": "installed", "grantRequestsStatus": "missing"}
			if got := decode4026(t, out); !reflect.DeepEqual(got, wantJSON) {
				t.Errorf("json %v, want %v", got, wantJSON)
			}
		})
	}
}

// The legacy mutation's own refusal is still the command's answer.
func TestAppReinstall4026LegacyRefusalIsReturned(t *testing.T) {
	_, _, calls, err := runLifecycleOrdered(t, map[string]string{
		reinstallOp4026: unknownReinstallReport4026,
		"ReinstallApp":  `{"errors":[{"message":"refused","extensions":{"code":"APP_DELETED"}}]}`,
	}, "app", "reinstall", lifecycleID)
	if exitCodeFor(err) != exitcode.Conflict || len(calls) != 2 {
		t.Fatalf("err %v (exit %d) calls %v", err, exitCodeFor(err), calls)
	}
}

// Any other error is returned after one request: a write is never sent twice on
// a real failure.
func TestAppReinstall4026OtherErrorsDoNotFallBack(t *testing.T) {
	for name, reply := range map[string]string{
		"typed refusal":          `{"errors":[{"message":"refused","extensions":{"code":"APP_URN_IN_USE"}}]}`,
		"another field rejected": `{"errors":[{"message":"Cannot query field \"bogus\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"unusable answer":        `not json`,
	} {
		out, _, calls, err := runLifecycleOrdered(t, map[string]string{
			reinstallOp4026: reply,
			"ReinstallApp":  `{"data":{"reinstallApp":true}}`,
		}, "app", "reinstall", lifecycleID)
		if err == nil || !reflect.DeepEqual(calls, []string{reinstallOp4026}) {
			t.Errorf("%s: err %v calls %v", name, err, calls)
		}
		if strings.Contains(out, "is installed") {
			t.Errorf("%s: claimed success: %s", name, out)
		}
	}
}

func TestAppReinstall4026HelpSaysWhoGetsTheReportAndThatItIsOnce(t *testing.T) {
	f, _ := testFactory(t)
	command, _, err := NewRootCmd(f).Find([]string{"app", "reinstall"})
	if err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(command.Long), " ")
	for _, w := range []string{"a person acting as themselves who manages the App",
		"App keys, runs, impersonated sessions, worker sessions", "does not mean nothing was written",
		"cannot be fetched again", "hadron team grant app-list", "grantRequestsStatus"} {
		if !strings.Contains(help, w) {
			t.Errorf("help lacks %q:\n%s", w, help)
		}
	}
}
