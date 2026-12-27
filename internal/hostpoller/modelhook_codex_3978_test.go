package hostpoller

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// cli#3978: Codex holds an interactive launch at "Hooks need review" while any
// hook in its home is untrusted, and the poller cannot trust one. Measured with
// the model-report hook itself (codex-cli 0.174.0, the poller's argv, a
// disposable home): every launch after the poller added it sent no first
// prompt. So the poller never writes the model-report hook into a Codex home
// (approved capability removal, QAIZ): it says why in its log, and `team host
// status` shows the hook needs setup, which a person does once and trusts with
// /hooks. A home that already has the hook is left as it is.

const codexHomeHooks3978 = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"keep"}]}]}}`

// Red today: the launch rewrote hooks.json. Green: the bytes are untouched, the
// file the launch did not find stays absent, and the prompt still carries the model.
func TestStartLeavesTheCodexHomeUnchanged3978(t *testing.T) {
	for name, seed := range map[string]string{"an existing hooks.json": codexHomeHooks3978, "no hooks.json": ""} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			file := filepath.Join(home, codexHookRel)
			if seed != "" {
				writeFile3524(t, file, seed)
			}
			prof := LauncherProfile{Family: "codex", Mode: ModeLong, Account: "a"}
			var skips []Event
			r, rec, dir := hookStartEvents(t, prof, AccountProfile{Bin: "codex", CodexHome: home}, map[string]any{"family": "codex", "model": "gpt-6.1-sol"}, nil, func(e Event) {
				if e.Kind == "model-hook-skipped" {
					skips = append(skips, e)
				}
			})
			if r.outcome != Succeeded || len(rec.specs) != 1 {
				t.Fatalf("the launch itself must go ahead: %+v, launches %d", r, len(rec.specs))
			}
			// #4559 item 6: the launch step itself says the hook was skipped, naming the home's file (a launch path that
			// stopped calling writeModelHook for Codex would leave the home as it is and say nothing).
			if len(skips) != 1 || !strings.Contains(skips[0].Detail, file) {
				t.Fatalf("the launch logs one skip that names %s: %+v", file, skips)
			}
			b, err := os.ReadFile(file)
			switch {
			case seed == "" && !os.IsNotExist(err):
				t.Fatalf("the poller created %s: %v %s", file, err, b)
			case seed != "" && string(b) != seed:
				t.Fatalf("the poller changed %s:\n%s", file, b)
			}
			if !strings.Contains(rec.specs[0].Prompt, "--model gpt-6.1-sol ") {
				t.Fatalf("prompt = %q", rec.specs[0].Prompt)
			}
			if _, err := os.Stat(claudeHookFile(dir)); !os.IsNotExist(err) {
				t.Fatalf("a Codex start wrote Claude settings: %v", err)
			}
		})
	}
}

// The worker's own codex_home is a Codex home too.
func TestStartLeavesTheWorkersCodexHomeUnchanged3978(t *testing.T) {
	home := t.TempDir()
	p, _, _ := testPoller(t)
	tgt := modelHookFor(LauncherProfile{Family: "codex"}, AccountProfile{Bin: "codex"}, WorkerConfig{CodexHome: home}, t.TempDir())
	p.writeModelHook(t.Context(), "op", "worker.start", tgt)
	if _, err := os.Stat(filepath.Join(home, codexHookRel)); !os.IsNotExist(err) {
		t.Fatalf("the poller wrote the worker's Codex home: %v", err)
	}
}

// The skip is logged with its reason and the way out, once per launch, and the
// relaunch path (which calls the same step) says the same.
func TestTheCodexSkipIsLoggedWithItsReason3978(t *testing.T) {
	home := t.TempDir()
	p, _, _ := testPoller(t)
	var skips, writes []Event
	p.emit = func(e Event) {
		switch e.Kind {
		case "model-hook-skipped":
			skips = append(skips, e)
		case "model-hook":
			writes = append(writes, e)
		}
	}
	for _, opType := range []string{"worker.start", "worker.relaunch"} {
		p.writeModelHook(t.Context(), "op", opType, modelHookTarget{root: home, rel: codexHookRel})
	}
	if len(writes) != 0 || len(skips) != 2 {
		t.Fatalf("writes %+v, skips %+v", writes, skips)
	}
	for _, e := range skips {
		for _, want := range []string{"Codex", "/hooks", "sync-model --hook", "holds every Codex launch"} {
			if !strings.Contains(e.Detail, want) {
				t.Errorf("the skip does not say %q: %q", want, e.Detail)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(home, codexHookRel)); !os.IsNotExist(err) {
		t.Fatalf("written: %v", err)
	}
}

// A home where a person installed the hook is left exactly as it is, and the
// log does not ask for a setup that was done.
func TestACodexHomeThatHasTheHookIsLeftAsItIs3978(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, codexHookRel)
	writeFile3524(t, file, codexHomeHooks3978)
	if wrote, err := installModelHook(t.Context(), modelHookTarget{root: home, rel: codexHookRel}); err != nil || !wrote {
		t.Fatal(wrote, err)
	}
	before, _ := os.ReadFile(file)
	p, _, _ := testPoller(t)
	var events []Event
	p.emit = func(e Event) {
		if strings.HasPrefix(e.Kind, "model-hook") {
			events = append(events, e)
		}
	}
	p.writeModelHook(t.Context(), "op", "worker.start", modelHookTarget{root: home, rel: codexHookRel})
	if after, _ := os.ReadFile(file); string(after) != string(before) || len(events) != 0 {
		t.Fatalf("events %+v, file %s", events, after)
	}
}

// The Claude family still gets the hook at launch.
func TestTheClaudeFamilyStillGetsTheModelHook3978(t *testing.T) {
	r, rec, dir := hookStart(t, claudeProf, claudeAcct, nil, nil)
	if r.outcome != Succeeded || len(rec.specs) != 1 {
		t.Fatalf("%+v", r)
	}
	if got := stopCommands(t, claudeHookFile(dir)); !slices.Equal(got, []string{wantHookCommand}) {
		t.Fatalf("claude: stop hooks = %q", got)
	}
	for _, family := range []string{"glm", "kimi"} { // both run Claude Code
		p, _, _ := testPoller(t)
		dir, prof := t.TempDir(), claudeProf
		prof.Family = family
		p.writeModelHook(t.Context(), "op", "worker.start", modelHookFor(prof, claudeAcct, WorkerConfig{}, dir))
		if got := stopCommands(t, claudeHookFile(dir)); !slices.Equal(got, []string{wantHookCommand}) {
			t.Fatalf("%s: stop hooks = %q", family, got)
		}
	}
}

func TestModelHookState3978(t *testing.T) {
	home := t.TempDir()
	if _, err := installModelHook(t.Context(), modelHookTarget{root: home, rel: codexHookRel}); err != nil {
		t.Fatal(err)
	}
	orca := func(family, account string) WorkerConfig {
		return WorkerConfig{Family: family, LaunchVia: LaunchViaOrca, Profile: &LauncherProfile{Family: family, Account: account}}
	}
	// A hook the way `team session sync-model --help` (SETUP) shows it, written by hand, and one the worker's own codex_home holds.
	manual := t.TempDir()
	writeFile3524(t, filepath.Join(manual, codexHookRel), manualCodexHook4559)
	ownHome := t.TempDir()
	if _, err := installModelHook(t.Context(), modelHookTarget{root: ownHome, rel: codexHookRel}); err != nil {
		t.Fatal(err)
	}
	// A worker with no launch profile reads its own codex_home (the account is then not known).
	workerHome := WorkerConfig{Family: "codex", CodexHome: ownHome}
	c := &Config{
		Accounts: map[string]AccountProfile{"a": {Bin: "claude"}, "with": {Bin: "codex", CodexHome: home}, "without": {Bin: "codex", CodexHome: t.TempDir()}, "nohome": {Bin: "codex"}, "manual": {Bin: "codex", CodexHome: manual}, "x": {Bin: "x"}},
		Workers: map[string]WorkerConfig{
			"claude": orca("claude", "a"), "glm": orca("glm", "a"), "plain": {Family: "claude"},
			"codex-with": orca("codex", "with"), "codex-without": orca("codex", "without"), "codex-nohome": orca("codex", "nohome"),
			"codex-manual": orca("codex", "manual"), "codex-workerhome": workerHome,
			"other": orca("other", "x"),
		},
	}
	for ref, want := range map[string]string{
		"claude": ModelHookAtLaunch, "glm": ModelHookAtLaunch, "plain": ModelHookAtLaunch,
		"codex-with": ModelHookInstalled, "codex-without": ModelHookNeedsSetup, "codex-nohome": ModelHookNeedsSetup,
		"codex-manual": ModelHookInstalled, "codex-workerhome": ModelHookInstalled, // #4559 items 5 and 1
		"other": ModelHookNotCovered,
	} {
		state, detail := c.ModelHookState(ref)
		if state != want || (detail == "") != (want == ModelHookAtLaunch) {
			t.Errorf("%s = %s %q, want %s", ref, state, detail, want)
		}
		if want == ModelHookNeedsSetup && (!strings.Contains(detail, "/hooks") || !strings.Contains(detail, "sync-model")) {
			t.Errorf("%s: the detail does not say how to set it up: %q", ref, detail)
		}
		// #4559 item 3: a home that has the hook may still hold every Codex launch until it is trusted.
		if want == ModelHookInstalled && (!strings.Contains(detail, "Hooks need review") || !strings.Contains(detail, "every Codex launch")) {
			t.Errorf("%s: the detail does not say an untrusted hook holds every launch: %q", ref, detail)
		}
	}
	// #4559 item 2: no home named is not a home that lacks the hook, and the default home is not looked in.
	if _, detail := c.ModelHookState("codex-nohome"); !strings.Contains(detail, "no codex_home is named") || !strings.Contains(detail, "default Codex home is not checked") {
		t.Errorf("a Codex worker with no codex_home says so: %q", detail)
	}
	if _, detail := c.ModelHookState("codex-without"); strings.Contains(detail, "no codex_home is named") {
		t.Errorf("a worker whose home lacks the hook must not be told it has no home: %q", detail)
	}
}

// The JSON `amalit team session sync-model --help` shows under SETUP, as a person pastes it.
const manualCodexHook4559 = `{"hooks":{"Stop":[{"hooks":[{"type":"command",
    "command":"amalit team session sync-model --hook"}]}]}}`

// #4559 item 4: the skip names the file it looked in, and an unreadable file says so instead of reading like a missing hook.
func TestTheCodexSkipNamesTheFileAndWhyItCouldNotBeRead4559(t *testing.T) {
	skipFor := func(t *testing.T, home string) string {
		t.Helper()
		p, _, _ := testPoller(t)
		var skips []Event
		p.emit = func(e Event) {
			if e.Kind == "model-hook-skipped" {
				skips = append(skips, e)
			}
		}
		p.writeModelHook(t.Context(), "op", "worker.start", modelHookTarget{root: home, rel: codexHookRel})
		if len(skips) != 1 {
			t.Fatalf("skips %+v", skips)
		}
		return skips[0].Detail
	}
	t.Run("absent", func(t *testing.T) {
		home := t.TempDir()
		d := skipFor(t, home)
		if !strings.Contains(d, filepath.Join(home, codexHookRel)) || !strings.Contains(d, "has no model-report hook") || strings.Contains(d, "could not be looked for") {
			t.Errorf("an absent file names itself and is not called unreadable: %q", d)
		}
	})
	t.Run("a symlink", func(t *testing.T) {
		home := t.TempDir()
		if err := os.Symlink(filepath.Join(home, "elsewhere.json"), filepath.Join(home, codexHookRel)); err != nil {
			t.Fatal(err)
		}
		d := skipFor(t, home)
		if !strings.Contains(d, filepath.Join(home, codexHookRel)) || !strings.Contains(d, "could not be looked for") || !strings.Contains(d, "treated as absent") {
			t.Errorf("a symlinked file names itself and says it could not be read: %q", d)
		}
	})
	t.Run("not JSON", func(t *testing.T) {
		home := t.TempDir()
		writeFile3524(t, filepath.Join(home, codexHookRel), "{not json")
		d := skipFor(t, home)
		if !strings.Contains(d, filepath.Join(home, codexHookRel)) || !strings.Contains(d, "could not be looked for") {
			t.Errorf("a malformed file names itself and says it could not be read: %q", d)
		}
	})
	t.Run("the hand-written hook is not skipped", func(t *testing.T) { // item 5 through the launch step
		home := t.TempDir()
		writeFile3524(t, filepath.Join(home, codexHookRel), manualCodexHook4559)
		p, _, _ := testPoller(t)
		var events []Event
		p.emit = func(e Event) {
			if strings.HasPrefix(e.Kind, "model-hook") {
				events = append(events, e)
			}
		}
		p.writeModelHook(t.Context(), "op", "worker.start", modelHookTarget{root: home, rel: codexHookRel})
		if len(events) != 0 {
			t.Errorf("a home with the documented hook is left alone and not skipped: %+v", events)
		}
	})
}

// #4559 item 7: the relaunch loop calls the same step, so a Codex relaunch logs the skip too (a loop that stopped calling
// writeModelHook would leave a Claude relaunch's hook file unwritten, which TestPeriodicRelaunchUsesTwoSweeps... pins, and
// a Codex one silent, which this pins), and leaves the home as it is.
func TestACodexRelaunchLogsTheModelHookSkipAndLeavesTheHome4559(t *testing.T) {
	home := t.TempDir()
	f := newLoopFixtureFor2060(t, "codex", AccountProfile{Bin: "codex", CodexHome: home})
	var skips []Event
	f.p.emit = func(e Event) {
		if e.Kind == "model-hook-skipped" && e.Type == "worker.relaunch" {
			skips = append(skips, e)
		}
	}
	for i := 0; i < 2; i++ { // the first sweep observes, the second launches
		if err := f.p.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.p.Wait()
	}
	if len(f.launches) != 1 {
		t.Fatalf("launches=%d", len(f.launches))
	}
	if len(skips) != 1 || !strings.Contains(skips[0].Detail, filepath.Join(home, codexHookRel)) {
		t.Fatalf("the relaunch logs one skip that names the home's file: %+v", skips)
	}
	if _, err := os.Stat(filepath.Join(home, codexHookRel)); !os.IsNotExist(err) {
		t.Fatalf("the relaunch wrote the Codex home: %v", err)
	}
}
