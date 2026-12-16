package hostpoller

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// cli#3792: the poller installs the personal-data access hook for the Claude
// family, and leaves a Codex home alone (ruled on the issue): a hook Codex does
// not trust yet holds every launch on that home.

// Codex trusts a hook by its command and timeout together, so a change to either
// makes every Codex home ask again, which holds its launches. Do not change them.
func TestPIIHookCommandTextIsPinned3792(t *testing.T) {
	for tool, want := range map[string]string{
		"claude": "hadron team session record-pii-access --tool claude >/dev/null 2>&1 || exit 0",
		"codex":  "hadron team session record-pii-access --tool codex >/dev/null 2>&1 || exit 0",
	} {
		if h := piiHook(tool); h.command != want || h.event != "PreToolUse" || h.timeout != 10 {
			t.Errorf("%s hook = %+v", tool, h)
		}
	}
}

func TestLaunchInstallsThePIIHookForTheClaudeFamily3792(t *testing.T) {
	r, rec, dir := hookStart(t, claudeProf, claudeAcct, nil, nil)
	if r.outcome != Succeeded || len(rec.specs) != 1 {
		t.Fatalf("report %+v, launches %d", r, len(rec.specs))
	}
	if found, err := HasPIIHook("claude", dir); err != nil || !found {
		t.Fatalf("the hook is not in the worktree: %v", err)
	}
	if got := stopCommands(t, claudeHookFile(dir)); !slices.Equal(got, []string{wantHookCommand}) {
		t.Fatalf("the model-report hook is gone: %q", got)
	}
	if want := LaunchFamilyEnvVar + "=claude"; !slices.Contains(rec.specs[0].Env, want) {
		t.Fatalf("the launch environment lacks %s: %q", want, rec.specs[0].Env)
	}
	for _, family := range []string{"glm", "kimi"} { // both run Claude Code
		p, _, _ := testPoller(t)
		dir, prof := t.TempDir(), claudeProf
		prof.Family = family
		spec, err := orcaProfileLaunchSpec("iris", launchedFor{}, WorkerConfig{DiskTmp: t.TempDir()}, dir, "", "", prof, claudeAcct, Bind{})
		if err != nil {
			t.Fatal(err)
		}
		p.writePIIHook(t.Context(), "op", "worker.start", spec.ModelHook)
		if found, err := HasPIIHook("claude", dir); err != nil || !found || !slices.Contains(spec.Env, LaunchFamilyEnvVar+"="+family) {
			t.Fatalf("%s: installed %v (%v), env %q", family, found, err, spec.Env)
		}
	}
}

func TestLaunchNeverAddsThePIIHookToACodexHome3792(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, codexHookRel)
	p, _, _ := testPoller(t)
	var skips []Event
	p.emit = func(e Event) {
		if e.Kind == "pii-hook-skipped" {
			skips = append(skips, e)
		}
	}
	p.writePIIHook(t.Context(), "op", "worker.start", modelHookTarget{root: home, rel: codexHookRel})
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the poller wrote %s: %v", file, err)
	}
	if len(skips) != 1 || !strings.Contains(skips[0].Detail, "install-pii-hook --tool codex") {
		t.Fatalf("events %+v", skips)
	}
	// Once a person has installed it there is nothing to say.
	if wrote, err := InstallPIIHook(t.Context(), "codex", home); err != nil || !wrote {
		t.Fatal(wrote, err)
	}
	before, _ := os.ReadFile(file)
	p.writePIIHook(t.Context(), "op", "worker.start", modelHookTarget{root: home, rel: codexHookRel})
	if after, _ := os.ReadFile(file); string(after) != string(before) || len(skips) != 1 {
		t.Fatalf("events %+v, file %s", skips, after)
	}
}

func TestPIIHookState3792(t *testing.T) {
	home := t.TempDir()
	if _, err := InstallPIIHook(t.Context(), "codex", home); err != nil {
		t.Fatal(err)
	}
	orca := func(family, account string) WorkerConfig {
		return WorkerConfig{Family: family, LaunchVia: LaunchViaOrca, Profile: &LauncherProfile{Family: family, Account: account}}
	}
	c := &Config{
		Accounts: map[string]AccountProfile{"a": {Bin: "claude"}, "with": {Bin: "codex", CodexHome: home}, "without": {Bin: "codex", CodexHome: t.TempDir()}, "x": {Bin: "x"}},
		Workers: map[string]WorkerConfig{
			"claude": orca("claude", "a"), "glm": orca("glm", "a"), "plain": {Family: "claude"},
			"codex-with": orca("codex", "with"), "codex-without": orca("codex", "without"), "other": orca("other", "x"),
		},
	}
	for ref, want := range map[string]string{
		"claude": PIIHookAtLaunch, "glm": PIIHookAtLaunch, "plain": PIIHookAtLaunch, // an empty launch_via is Orca too
		"codex-with": PIIHookInstalled, "codex-without": PIIHookNeedsSetup, "other": PIIHookNotCovered,
	} {
		state, detail := c.PIIHookState(ref)
		if state != want || (detail == "") != (want == PIIHookAtLaunch) {
			t.Errorf("%s = %s %q, want %s", ref, state, detail, want)
		}
	}
}

// A hook limited to some tools does not cover the others, and the full hook
// beside it would record those tools twice. So it is refused by name.
func TestAPIIHookThatIsNotThereOnceForAllToolsIsRefused3792(t *testing.T) {
	h := piiHook("claude")
	group := func(matcher string) string {
		return `{` + matcher + `"hooks":[{"type":"command","command":"` + h.command + `","timeout":10}]}`
	}
	entry := func(fields string) string {
		return `{"hooks":[{"command":"` + h.command + `"` + fields + `}]}`
	}
	for groups, want := range map[string]string{
		group(``): "", group(`"matcher":"",`): "", group(`"matcher":"*",`): "",
		group(`"matcher":"Read",`):                   `only for the tools "Read"`,
		group(``) + "," + group(`"matcher":"Read",`): `only for the tools "Read"`,
		group(``) + "," + group(``):                  "more than once",
		// Only the whole entry as it is installed counts: any other one may not
		// run, may be cut short, or is not what Codex was asked to trust.
		entry(`,"type":"command","timeout":10`):              "",
		entry(`,"type":"command","timeout":1`):               "other settings",
		entry(`,"type":"command"`):                           "other settings",
		entry(`,"type":"prompt","timeout":10`):               "other settings",
		entry(`,"timeout":10`):                               "other settings",
		entry(`,"type":"command","timeout":10,"async":true`): "other settings",
	} {
		_, changed, err := mergeToolHook([]byte(`{"hooks":{"PreToolUse":[`+groups+`]}}`), h)
		if changed || (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: added %v, %v", groups, changed, err)
		}
	}
	// The model-report hook is still known by its command alone.
	stop := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"` + modelHook.command + `","timeout":5}]}]}}`
	if _, changed, err := mergeModelHook([]byte(stop)); changed || err != nil {
		t.Errorf("Stop: added %v, %v", changed, err)
	}
}
