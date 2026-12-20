package cmd

import (
	"encoding/json"
	"errors"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

func lookupFrom4130(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

// #4130: the rename to amalit is a hard cut, so an old HADRON_* setting is never
// read; it is refused by name instead of being ignored without a word.
// Only a token has a second way out (the browser login); another variable has none.
func TestLegacyEnvUnsetHintIsForTheTokenOnly4130(t *testing.T) {
	err := legacyEnvRefusal(lookupFrom4130(map[string]string{"HADRON_SERVER": "https://x"}))
	if err == nil || strings.Contains(err.Error(), "unset") {
		t.Fatalf("a non-token refusal carries the sign-in hint: %v", err)
	}
}

func TestLegacyEnvIsRefusedByName4130(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want []string // names the refusal must carry; nil = no refusal
	}{
		"none":               {map[string]string{}, nil},
		"new only":           {map[string]string{"AMALIT_TOKEN": "t"}, nil},
		"old token":          {map[string]string{"HADRON_TOKEN": "secret-value"}, []string{"HADRON_TOKEN is set", "AMALIT_TOKEN", "unset HADRON_TOKEN", "amalit auth login"}},
		"old empty":          {map[string]string{"HADRON_TOKEN": ""}, nil},
		"both set, new wins": {map[string]string{"HADRON_TOKEN": "a", "AMALIT_TOKEN": "b"}, nil},
		// An empty AMALIT_* is read as unset (a CI secret not defined yet), so
		// it must not quiet the refusal.
		"new set empty":       {map[string]string{"HADRON_SERVER": "https://x", "AMALIT_SERVER": ""}, []string{"HADRON_SERVER is set", "AMALIT_SERVER"}},
		"two old":             {map[string]string{"HADRON_SERVER": "https://value4130.example", "HADRON_SPEC_MEMORY": "value-4130"}, []string{"HADRON_SERVER, HADRON_SPEC_MEMORY are set", "AMALIT_SERVER, AMALIT_SPEC_MEMORY"}},
		"launch-internal old": {map[string]string{"HADRON_AGENT_PID": "1", "HADRON_LAUNCH_GRANT": "g"}, nil},
		"not a CLI variable":  {map[string]string{"HADRON_SERVER_DIR": "../hadron-server"}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := legacyEnvRefusal(lookupFrom4130(tc.env))
			if tc.want == nil {
				if err != nil {
					t.Fatalf("want no refusal, got %v", err)
				}
				return
			}
			var ee *exitcode.CodedError
			if !errors.As(err, &ee) || ee.Code != exitcode.Usage {
				t.Fatalf("want a usage refusal, got %v", err)
			}
			for _, w := range append(tc.want, "Nothing was run", "hadron-cli#4130") {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("refusal lacks %q: %s", w, err)
				}
			}
			for _, v := range tc.env {
				if v != "" && strings.Contains(err.Error(), v) {
					t.Errorf("refusal echoes a value: %s", err)
				}
			}
		})
	}
}

// The refusal comes from the binary before any command runs, as exit 2, and in
// the --json error shape when --json is asked for.
func TestLegacyEnvRefusalFromTheBinary4130(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "amalit")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/amalit").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	run := func(args ...string) (string, string, int) {
		cmd := exec.Command(bin, args...)
		var env []string
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "HADRON_") && !strings.HasPrefix(kv, "AMALIT_") {
				env = append(env, kv)
			}
		}
		cmd.Env = append(env, "XDG_CONFIG_HOME="+t.TempDir(), "HADRON_TOKEN=hdr_user_secret4130")
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		var xe *exec.ExitError
		if errors.As(err, &xe) {
			code = xe.ExitCode()
		}
		return stdout.String(), stderr.String(), code
	}
	_, stderr, code := run("config", "list")
	if code != exitcode.Usage || !strings.HasPrefix(stderr, "amalit: HADRON_TOKEN is set") || strings.Contains(stderr, "hdr_user_secret4130") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	stdout, stderr, code := run("config", "list", "--json")
	var doc struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	raw := stdout + stderr
	if code != exitcode.Usage || json.Unmarshal([]byte(strings.TrimSpace(raw)), &doc) != nil || !strings.Contains(doc.Error.Message, "AMALIT_TOKEN") {
		t.Fatalf("exit %d, want the --json error shape: stdout %q stderr %q", code, stdout, stderr)
	}
	// #4143 item 3: a flag's value is not the command, so a value that spells
	// one cannot skip the refusal.
	for _, args := range [][]string{
		{"--server", "version", "config", "list"},
		{"--app", "-h", "config", "list"},
		{"--server=version", "config", "list"},
		// #4158: the value of a subcommand's own flag is not help either.
		{"node", "create", "--name", "-h", "--content", "x"},
	} {
		if _, stderr, code := run(args...); code != exitcode.Usage || !strings.HasPrefix(stderr, "amalit: HADRON_TOKEN is set") {
			t.Errorf("%v: exit %d, stderr %q; want the refusal", args, code, stderr)
		}
	}
	// A command that reads no settings still runs, so the person can read what to rename.
	if stdout, stderr, code = run("version", "--json"); code != 0 || !json.Valid([]byte(stdout)) || stderr != "" {
		t.Fatalf("version with HADRON_TOKEN set: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestReadsSettings4130(t *testing.T) {
	for args, want := range map[string]bool{
		"":                     false, // the bare root prints its help
		"version":              false,
		"version --json":       false,
		"--help":               false,
		"memory ls --help":     false,
		"help memory":          false,
		"completion bash":      false,
		"__complete memory l":  false,
		"agentic-usage":        false,
		"memory ls":            true,
		"auth login":           true,
		"--json memory ls":     true,
		"--server x memory ls": true,
		"upgrade":              true,
		"node get -- --help":   true,
		"--server x version":   false, // a flag value is skipped, so the command is version
		// #4143 item 3: a flag's value is never the command.
		"--server version memory ls": true,
		"--app -h memory ls":         true,
		"--app --help memory ls":     true,
		"--server=version memory ls": true,
		"--unlock x memory ls":       true,
		"--server x --json version":  false,
		// #4158: a SUBCOMMAND flag's value is never help or the command either.
		"node create --name -h":        true,
		"node create --name --help":    true,
		"node create --name=-h":        true,
		"node create -h":               false,
		"node create --help":           false,
		"memory create --name version": true,
		// A subcommand's own SHORTHAND value, alone and in a group (#4158 LOCAL F1, F4).
		"node create -c -h":        true,
		"node create -c --help":    true,
		"node create -c-h":         true,
		"node rm -rm -h foo":       true,
		"node rm -r -h":            false,
		"--json version memory ls": false,
		"--server x -h":            false,
		"--app a completion bash":  false,
	} {
		var a []string
		if args != "" {
			a = strings.Fields(args)
		}
		if got := readsSettings(NewRootCmd(cmdutil.NewFactory()), a); got != want {
			t.Errorf("readsSettings(%q) = %v, want %v", args, got, want)
		}
	}
}

// #4143 item 8 (blind F4): the contract names every old variable the CLI
// refuses, and each one it deliberately does not, and they match
// legacyEnvSuffixes and legacyEnvExcluded. Adding a name to one list without
// the other fails here.
func TestLegacyEnvContractMatchesTheGuardList4143(t *testing.T) {
	doc := agentic.Doc()
	start := strings.Index(doc, "**Renamed from `hadron` in v2.0.0")
	end := strings.Index(doc, "Variables the host poller sets")
	if start < 0 || end < start {
		t.Fatal("the rename paragraph of agentic-usage.md moved; update this test with it")
	}
	para := strings.Join(strings.Fields(doc[start:end]), " ") // line breaks do not matter
	guardedPart, excludedPart, ok := strings.Cut(para, "deliberately not guarded")
	if !ok {
		t.Fatal(`agentic-usage.md does not say which old variables are "deliberately not guarded"`)
	}
	names := func(s string) []string {
		var out []string
		for _, m := range regexp.MustCompile("`HADRON_([A-Z_]+)`").FindAllStringSubmatch(s, -1) {
			out = append(out, m[1])
		}
		sort.Strings(out)
		return out
	}
	// The sentence names its subject before the phrase: HADRON_PATH.
	excludedNames := names(guardedPart[strings.LastIndex(guardedPart, ". ")+1:] + excludedPart[:strings.Index(excludedPart, ".")])
	guarded := names(guardedPart[:strings.LastIndex(guardedPart, ". ")])
	sortedCopy := func(in []string) []string { out := append([]string(nil), in...); sort.Strings(out); return out }
	if want := sortedCopy(legacyEnvSuffixes); !reflect.DeepEqual(guarded, want) {
		t.Errorf("the contract guards %v; legacyEnvSuffixes is %v", guarded, want)
	}
	if want := sortedCopy(legacyEnvExcluded); !reflect.DeepEqual(excludedNames, want) {
		t.Errorf("the contract excludes %v; legacyEnvExcluded is %v", excludedNames, want)
	}
}
