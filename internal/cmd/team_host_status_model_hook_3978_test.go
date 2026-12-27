package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cli#3978: the poller no longer adds the model-report hook to a Codex home, so
// `team host status` says, per worker, whether the hook is added at launch or
// needs a person (modelHook / modelHookDetail, the piiHook pair's shape).
func TestHostStatusShowsTheModelHookNeedsSetupForCodex3978(t *testing.T) {
	home := t.TempDir()
	// #4559 item 1: a worker whose own codex_home holds the hook (written as `sync-model --help` shows it) reads installed,
	// and one that names no home reads needs-setup with that said.
	hooked := t.TempDir()
	if err := os.WriteFile(filepath.Join(hooked, "hooks.json"), []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"amalit team session sync-model --hook"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := writeHostConfig(t, "    worktrees: [repo/iris]\n  dara:\n    family: codex\n    launch: [x]\n    codex_home: "+home+"\n    worktrees: [repo/dara]\n"+
		"  ema:\n    family: codex\n    launch: [x]\n    codex_home: "+hooked+"\n    worktrees: [repo/ema]\n"+
		"  noma:\n    family: codex\n    launch: [x]\n    worktrees: [repo/noma]\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.OperationName {
		case "HostRegistrations":
			_, _ = w.Write([]byte(`{"data":{"hostRegistrations":[]}}`))
		case "HostStatusLeaveAlone":
			_, _ = w.Write([]byte(`{"data":{"worker":{"id":"w1","leaveAlone":false}}}`))
		default:
			t.Errorf("unexpected operation %s", req.OperationName)
		}
	}))
	defer srv.Close()

	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "host", "status", "--config", cfg, "--server", srv.URL, "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Workers []struct {
			Worker          string  `json:"worker"`
			ModelHook       string  `json:"modelHook"`
			ModelHookDetail *string `json:"modelHookDetail"`
		} `json:"workers"`
	}
	if err := json.Unmarshal([]byte(out.String()), &d); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"modelHookDetail": null`) {
		t.Errorf("an at-launch worker's detail must be present as null: %s", out.String())
	}
	got := map[string]string{}
	for _, w := range d.Workers {
		got[w.Worker] = w.ModelHook
		switch w.Worker {
		case "iris":
			if w.ModelHookDetail != nil {
				t.Errorf("iris detail = %q, want null", *w.ModelHookDetail)
			}
		case "dara":
			if w.ModelHookDetail == nil || !strings.Contains(*w.ModelHookDetail, "/hooks") {
				t.Errorf("dara detail = %v, want what to do", w.ModelHookDetail)
			}
		case "ema":
			if w.ModelHookDetail == nil || !strings.Contains(*w.ModelHookDetail, "Hooks need review") {
				t.Errorf("ema detail = %v, want the untrusted-hook warning", w.ModelHookDetail)
			}
		case "noma":
			if w.ModelHookDetail == nil || !strings.Contains(*w.ModelHookDetail, "no codex_home is named") {
				t.Errorf("noma detail = %v, want that no home is named", w.ModelHookDetail)
			}
		}
	}
	if got["iris"] != "at-launch" || got["dara"] != "needs-setup" || got["ema"] != "installed" || got["noma"] != "needs-setup" {
		t.Fatalf("modelHook = %v: %s", got, out.String())
	}

	f, human := testFactory(t)
	root = NewRootCmd(f)
	root.SetArgs([]string{"team", "host", "status", "--config", cfg, "--server", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(human.String(), "model-report hook needs-setup (dara): ") {
		t.Errorf("human status lacks the dara line: %s", human.String())
	}
	if strings.Contains(human.String(), "model-report hook at-launch") {
		t.Errorf("an at-launch worker must get no line: %s", human.String())
	}
}

// The help says what the new field means.
func TestHostStatusHelpExplainsModelHook3978(t *testing.T) {
	help := strings.Join(strings.Fields(cmdHelpOut(t, "team", "host", "status")), " ")
	for _, want := range []string{"modelHook in --json", "needs-setup", "/hooks"} {
		if !strings.Contains(help, want) {
			t.Errorf("host status help lacks %q", want)
		}
	}
	run := strings.Join(strings.Fields(cmdHelpOut(t, "team", "host", "run")), " ")
	if !strings.Contains(run, "never to a Codex home") {
		t.Errorf("host run help still says the poller writes the Codex hook:\n%s", run)
	}
}
