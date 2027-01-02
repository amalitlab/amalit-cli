package resete2e

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeHost struct {
	t      *testing.T
	calls  []string
	status []string // the --status answers, in order
	home   string
	wt     string
	termWT string   // the worktree Orca says the terminal is in
	who    string   // the worker whoami names
	appID  string   // the App whoami names
	killed []string // pids the driver killed
	server string
	noIdle bool // the terminal never goes idle
}

func (f *fakeHost) run(_ context.Context, _ string, _ []string, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch {
	case name == "orca" && args[1] == "wait" && f.noIdle:
		return nil, errors.New("never idle")
	case name == "which":
		return []byte("/usr/bin/orca\n"), nil
	case name == "orca" && args[1] == "send" && strings.Contains(strings.Join(args, " "), "echo $$"):
		// the launch line: the shell in the terminal writes the pid file
		_ = os.WriteFile(filepath.Join(f.home, "agent.pid"), []byte("4242\n"), 0o600)
		dir := filepath.Join(f.home, "claude", "projects", "p")
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(filepath.Join(dir, "s-old.jsonl"), []byte(tsOld), 0o600)
	case name == "orca" && args[1] == "send" && strings.Contains(strings.Join(args, " "), "reset-context"):
		dir := filepath.Join(f.home, "claude", "projects", "p")
		_ = os.WriteFile(filepath.Join(dir, "s-new.jsonl"), []byte(tsNew), 0o600)
		_ = os.Chtimes(filepath.Join(dir, "s-new.jsonl"), time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	case name == "orca" && args[1] == "show":
		return []byte(`{"result":{"terminal":{"worktreePath":"` + f.termWT + `"}}}`), nil
	case name == "kill":
		f.killed = append(f.killed, args[0])
	case name == "amalit" && args[2] == "whoami":
		return []byte(`{"sessionId":"sess-1","bindingPath":"/b/binding.json","workerName":"` + f.who + `","appId":"` + f.appID + `","server":"` + f.server + `"}`), nil
	case name == "amalit" && args[2] == "reset-context":
		if len(f.status) == 0 {
			return []byte(`{"outcome":"none"}`), nil
		}
		s := f.status[0]
		if len(f.status) > 1 {
			f.status = f.status[1:]
		}
		if s == "ERR" {
			return nil, errors.New("status unavailable")
		}
		return []byte(s), nil
	}
	return nil, nil
}

func newDriver(t *testing.T) (*Driver, *fakeHost, map[string]string) {
	home, wt := t.TempDir(), t.TempDir()
	f := &fakeHost{t: t, home: home, wt: wt, termWT: wt, who: "e2e-disposable-01", appID: "app-test", status: []string{
		`{"outcome":"none"}`,
		`{"resetId":"r1","outcome":"pending","startedAt":"2027-01-01T10:00:00Z"}`,
		`{"resetId":"r1","outcome":"cleared","startedAt":"2027-01-01T10:00:00Z","finishedAt":"2027-01-01T10:00:09Z","logFile":""}`,
	}}
	env := map[string]string{
		"RESET_E2E_TERMINAL": "term_x", "RESET_E2E_KEY_FILE": "/keys/e2e.key", "RESET_E2E_CONFIG_HOME": home,
		"RESET_E2E_WORKTREE": wt, "RESET_E2E_WORKER": "e2e-disposable-01", ToolEnv: "claude", ShapeEnv: string(ShapeHostOrca),
		PlanEnv: "", SwitchesEnv: "", "RESET_E2E_BIN": "/opt/reset-e2e", CaseEnv: "normal", "RESET_E2E_APP_ID": "app-test",
	}
	d := &Driver{
		Getenv: func(k string) string { return env[k] }, Run: f.run, Sleep: func(time.Duration) {},
		Now:      func() time.Time { return time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC) },
		PidAlive: func(pid int) bool { return pid == 4242 }, Poll: time.Millisecond, Wait: time.Second,
	}
	return d, f, env
}

func TestDriverStartLaunchesUnderTheThrowawayHomeAndNeverReadsTheKey(t *testing.T) {
	d, f, env := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var launch string
	for _, c := range f.calls {
		if strings.Contains(c, "echo $$") {
			launch = c
		}
	}
	for _, want := range []string{"CLAUDE_CONFIG_DIR='" + filepath.Join(env["RESET_E2E_CONFIG_HOME"], "claude") + "'", "exec claude --model", "cd '" + env["RESET_E2E_WORKTREE"] + "'"} {
		if !strings.Contains(launch, want) {
			t.Errorf("launch line lacks %q:\n%s", want, launch)
		}
	}
	w, err := os.ReadFile(filepath.Join(env["RESET_E2E_CONFIG_HOME"], "bin", "orca"))
	if err != nil || !strings.Contains(string(w), "'/opt/reset-e2e' orca-shim") {
		t.Fatalf("orca wrapper: %q %v", w, err)
	}
}

func TestDriverResetBuildsTheEvidenceTheJudgePasses(t *testing.T) {
	d, _, _ := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ev, err := d.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v := Judge(ev); !v.Pass() {
		t.Fatalf("a normal reset did not pass: %v\n%+v", v.Reasons, ev)
	}
	if ev.ResetID != "r1" || ev.Old.ID != "s-old" || ev.New.ID != "s-new" || ev.AgentPIDBefore != 4242 || ev.AgentPIDAfter != 4242 {
		t.Fatalf("%+v", ev)
	}
}

func TestDriverJudgesAChangedAgentProcessAndARemainingRecoverFile(t *testing.T) {
	d, f, _ := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	d.PidAlive = func(int) bool { return false }
	_ = os.MkdirAll(filepath.Join(f.wt, ".amalit"), 0o700)
	_ = os.WriteFile(filepath.Join(f.wt, ".amalit", "recover.md"), []byte("x"), 0o600)
	ev, err := d.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	v := Judge(ev)
	has := func(r Reason) bool {
		for _, x := range v.Reasons {
			if x == r {
				return true
			}
		}
		return false
	}
	if !has(ReasonAgentProcessChanged) || !has(ReasonRecoverFilePresent) {
		t.Fatalf("reasons %v", v.Reasons)
	}
}

func TestDriverRefusesWhatItCannotFill(t *testing.T) {
	for name, mut := range map[string]func(map[string]string){
		"not disposable": func(e map[string]string) { e["RESET_E2E_WORKER"] = "hugo" },
		"other tool":     func(e map[string]string) { e[ToolEnv] = "codex" },
		"other shape":    func(e map[string]string) { e[ShapeEnv] = string(ShapeSupervise) },
		"no terminal":    func(e map[string]string) { e["RESET_E2E_TERMINAL"] = "" },
		"other case":     func(e map[string]string) { e[CaseEnv] = "clear-refused" },
	} {
		d, f, env := newDriver(t)
		mut(env)
		if err := d.Start(context.Background()); err == nil {
			t.Errorf("%s: started", name)
		}
		for _, c := range f.calls {
			if strings.Contains(c, "send") {
				t.Errorf("%s: typed into a terminal: %s", name, c)
			}
		}
	}
}

func TestDriverWaitsForTheNewResetNotAnEarlierOnesRecord(t *testing.T) {
	d, f, _ := newDriver(t)
	f.status = []string{
		`{"resetId":"r0","outcome":"cleared","startedAt":"2027-01-01T09:00:00Z"}`, // the earlier reset, read before asking
		`{"resetId":"r0","outcome":"cleared","startedAt":"2027-01-01T09:00:00Z"}`, // still the earlier one: not this reset's answer
		`{"resetId":"r1","outcome":"cleared","startedAt":"2027-01-01T10:00:01Z"}`,
	}
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ev, err := d.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ev.ResetID != "r1" {
		t.Fatalf("judged the earlier reset %q", ev.ResetID)
	}
}

func TestDriverRefusesATerminalThatIsNotTheDisposableWorkersBeforeTyping(t *testing.T) {
	for name, mut := range map[string]func(*fakeHost, map[string]string){
		"terminal in another worktree": func(f *fakeHost, _ map[string]string) { f.termWT = t.TempDir() },
		"another worker":               func(f *fakeHost, _ map[string]string) { f.who = "hugo" },
		"another App":                  func(f *fakeHost, _ map[string]string) { f.appID = "production" },
		"no App id given":              func(_ *fakeHost, e map[string]string) { e["RESET_E2E_APP_ID"] = "" },
	} {
		d, f, env := newDriver(t)
		mut(f, env)
		err := d.Start(context.Background())
		if err == nil || !strings.Contains(err.Error(), string(ReasonNotDisposable)) {
			t.Errorf("%s: %v", name, err)
		}
		for _, c := range f.calls {
			if strings.Contains(c, " send ") {
				t.Errorf("%s: typed before the check: %s", name, c)
			}
		}
	}
}

func TestDriverSeedsTheThrowawayAgentConfigWithoutReadingTheKey(t *testing.T) {
	d, _, env := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(env["RESET_E2E_CONFIG_HOME"], "claude")
	g, _ := os.ReadFile(filepath.Join(dir, ".claude.json"))
	s, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if !strings.Contains(string(g), `"hasCompletedOnboarding":true`) || !strings.Contains(string(g), env["RESET_E2E_WORKTREE"]) {
		t.Fatalf(".claude.json: %s", g)
	}
	if !strings.Contains(string(s), "apiKeyHelper") || !strings.Contains(string(s), "/keys/e2e.key") {
		t.Fatalf("settings.json: %s", s)
	}
}

func TestDriverCleanupEndsTheAgentAndSaysSoWhenItDoesNotEnd(t *testing.T) {
	d, f, _ := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	alive := true
	d.PidAlive = func(int) bool { a := alive; alive = false; return a }
	if err := d.Cleanup(context.Background()); err != nil || len(f.killed) != 1 || f.killed[0] != "4242" {
		t.Fatalf("cleanup: %v killed %v", err, f.killed)
	}
	d.PidAlive = func(int) bool { return true }
	if err := d.Cleanup(context.Background()); err == nil {
		t.Fatal("an agent that survives cleanup was not reported")
	}
}

func TestDriverSaysUnsupportedForACaseItDoesNotFill(t *testing.T) {
	d, _, env := newDriver(t)
	env[CaseEnv] = "reply-dropped"
	if err := d.Supports(); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("supports: %v", err)
	}
	env[CaseEnv] = "normal"
	if err := d.Supports(); err != nil {
		t.Fatal(err)
	}
}

func TestDriverDoesNotTakeAnEarlierRecordForThisResetWhenTheFirstReadFailed(t *testing.T) {
	d, f, _ := newDriver(t)
	f.status = []string{
		"ERR", // the read before asking fails: the earlier reset's ID is unknown
		`{"resetId":"r0","outcome":"cleared","startedAt":"2027-01-01T09:00:00Z"}`, // an old record, a different ID
		`{"resetId":"r1","outcome":"cleared","startedAt":"2027-01-01T10:00:01Z"}`,
	}
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ev, err := d.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ev.ResetID != "r1" {
		t.Fatalf("took the earlier record %q for this reset", ev.ResetID)
	}
}

func TestDriverSupportsNeedsNoEnvironmentButTheCaseToolAndShape(t *testing.T) {
	env := map[string]string{CaseEnv: "reply-dropped", ToolEnv: "claude", ShapeEnv: "host-orca"}
	d := &Driver{Getenv: func(k string) string { return env[k] }}
	if err := d.Supports(); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("an unsupported case with no config home set read as supported: %v", err)
	}
	env[CaseEnv] = "normal"
	if err := d.Supports(); err != nil {
		t.Fatal(err)
	}
}

func TestDriverCleanupEndsAnAgentWhoseStartFailedAfterTheLaunch(t *testing.T) {
	d, f, _ := newDriver(t)
	f.noIdle = true
	if err := d.Start(context.Background()); err == nil {
		t.Fatal("a start that never went idle succeeded")
	}
	d.PidAlive = func(int) bool { return len(f.killed) == 0 }
	if err := d.Cleanup(context.Background()); err != nil || len(f.killed) != 1 || f.killed[0] != "4242" {
		t.Fatalf("cleanup: %v killed %v", err, f.killed)
	}
}

func TestDriverCleanupFailsWhenItLaunchedAndCannotFindThePid(t *testing.T) {
	d, f, env := newDriver(t)
	if err := os.WriteFile(filepath.Join(env["RESET_E2E_CONFIG_HOME"], launchedFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.Cleanup(context.Background()); err == nil || len(f.killed) != 0 {
		t.Fatalf("a launched agent with no pid: %v killed %v", err, f.killed)
	}
}

func TestDriverCleanupDoesNotKillAPidThatIsNotTheAgent(t *testing.T) {
	d, f, _ := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	d.PidIsAgent = func(int) bool { return false }
	if err := d.Cleanup(context.Background()); err == nil || len(f.killed) != 0 {
		t.Fatalf("a reused pid was killed: %v %v", err, f.killed)
	}
}

func TestDriverCleanupAndResetRefuseAWrongTargetBeforeDoingAnything(t *testing.T) {
	for _, entry := range []string{"reset", "cleanup"} {
		d, f, _ := newDriver(t)
		if err := d.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		f.who = "hugo"
		f.calls, f.killed = nil, nil
		var err error
		if entry == "reset" {
			_, err = d.Reset(context.Background())
		} else {
			err = d.Cleanup(context.Background())
		}
		if err == nil || !strings.Contains(err.Error(), string(ReasonNotDisposable)) {
			t.Errorf("%s: %v", entry, err)
		}
		for _, c := range f.calls {
			if strings.Contains(c, "orca terminal send") || strings.HasPrefix(c, "kill") {
				t.Errorf("%s acted on a wrong target: %s", entry, c)
			}
		}
	}
}

func TestDriverLaunchLineDropsTheAmbientKeyAndSeedsOnlyTheAmalitAllowList(t *testing.T) {
	d, f, env := newDriver(t)
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	launch := ""
	for _, c := range f.calls {
		if strings.Contains(c, "echo $$") {
			launch = c
		}
	}
	for _, v := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"} {
		if !strings.Contains(launch, "-u "+v) {
			t.Errorf("the launch line does not unset %s: %s", v, launch)
		}
	}
	b, _ := os.ReadFile(filepath.Join(env["RESET_E2E_CONFIG_HOME"], "claude", "settings.json"))
	var st struct {
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(b, &st); err != nil || !slices.Equal(st.Permissions.Allow, AllowedCommands) {
		t.Fatalf("allow list %v (%v)", st.Permissions.Allow, err)
	}
}

func TestDriverTimeoutNamesWhatTheAgentDidBecauseTheHomeIsRemoved(t *testing.T) {
	d, f, _ := newDriver(t)
	f.status = []string{`{"outcome":"none"}`}
	d.Wait = 20 * time.Millisecond
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := d.Reset(context.Background())
	if err == nil || !strings.Contains(err.Error(), "in time") || !strings.Contains(err.Error(), "-transcript-digest.txt") {
		t.Fatalf("the timeout does not name the digest file: %v", err)
	}
	if strings.Contains(err.Error(), "reset-context") {
		t.Fatalf("transcript text is in the error: %v", err)
	}
	p := err.Error()[strings.LastIndex(err.Error(), " ")+1:]
	if st, e := os.Stat(p); e != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("digest file %s: %v %v", p, e, st)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "--status --json") || !strings.Contains(string(b), "the terminal screen now") || !strings.Contains(string(b), "first polls after the ask") {
		t.Fatalf("the digest file lacks the status and the screen:\n%s", b)
	}
}

func TestTheAllowListIsOnlyTheResetAndRecoverySteps(t *testing.T) {
	for _, a := range AllowedCommands {
		if !strings.HasPrefix(a, "Bash(amalit team session ") && !strings.HasPrefix(a, "Bash(hadron team session ") {
			t.Errorf("%s is not a session step", a)
		}
		if strings.Contains(a, "session start") || strings.Contains(a, "--as") {
			t.Errorf("%s can bind or act as someone", a)
		}
	}
}

func TestOnlyAClaudeOfThisHomeIsTheAgent(t *testing.T) {
	cl := []byte("claude\x00--model\x00x\x00")
	env := []byte("A=1\x00CLAUDE_CONFIG_DIR=/s/home-1/claude\x00")
	if !IsAgentOfHome(cl, env, "/s/home-1") {
		t.Error("the run's own agent is not the agent")
	}
	if IsAgentOfHome(cl, env, "/s/home-2") {
		t.Error("another worker's claude read as this run's agent")
	}
	if IsAgentOfHome([]byte("vim\x00"), env, "/s/home-1") || IsAgentOfHome(cl, env, "") {
		t.Error("a process that is not claude, or no home, read as the agent")
	}
}

func TestTheAgentsAmalitConfigHoldsNoCredentialAndAsMeIsDenied(t *testing.T) {
	d, f, env := newDriver(t)
	f.server = "https://api.example.test"
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	home := env["RESET_E2E_CONFIG_HOME"]
	var files []string
	_ = filepath.WalkDir(filepath.Join(home, "xdg"), func(p string, e os.DirEntry, _ error) error {
		if !e.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	if len(files) != 1 || filepath.Base(files[0]) != "config.toml" {
		t.Fatalf("the throwaway amalit config holds %v (only config.toml)", files)
	}
	b, _ := os.ReadFile(files[0])
	for _, bad := range []string{"token", "credential", "secret", "key"} {
		if strings.Contains(strings.ToLower(string(b)), bad) {
			t.Errorf("the throwaway config mentions %q:\n%s", bad, b)
		}
	}
	if !strings.Contains(string(b), "https://api.example.test") || !strings.Contains(string(b), "app-test") {
		t.Errorf("the config names neither server nor App:\n%s", b)
	}
	s, _ := os.ReadFile(filepath.Join(home, "claude", "settings.json"))
	if !strings.Contains(string(s), "--as-me") {
		t.Errorf("--as-me is not denied:\n%s", s)
	}
	launch := ""
	for _, c := range f.calls {
		if strings.Contains(c, "echo $$") {
			launch = c
		}
	}
	if !strings.Contains(launch, "XDG_CONFIG_HOME="+shq(filepath.Join(home, "xdg"))) || !strings.Contains(launch, "-u AMALIT_TOKEN") || strings.Contains(launch, "XDG_STATE_HOME") {
		t.Errorf("launch line: %s", launch)
	}
}

func TestTheAmalitKeyFileIsReadByTheAgentsShellAndNeverByTheDriver(t *testing.T) {
	d, f, env := newDriver(t)
	env["RESET_E2E_AMALIT_KEY_FILE"] = "/keys/amalit-e2e.key"
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	launch := ""
	for _, c := range f.calls {
		if strings.Contains(c, "echo $$") {
			launch = c
		}
	}
	if !strings.Contains(launch, `AMALIT_TOKEN="$(cat `) || !strings.Contains(launch, "/keys/amalit-e2e.key") || !strings.Contains(launch, "export AMALIT_TOKEN") {
		t.Fatalf("launch line: %s", launch)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "cat ") {
			t.Errorf("the driver read the key: %s", c)
		}
	}
	d2, f2, _ := newDriver(t)
	if err := d2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range f2.calls {
		if strings.Contains(c, "export AMALIT_TOKEN") {
			t.Errorf("a token is exported with no key file: %s", c)
		}
	}
}

func TestTheKeysValueNeverReachesACallAnErrorOrTheDigestFile(t *testing.T) {
	d, f, env := newDriver(t)
	key := filepath.Join(t.TempDir(), "amalit.key")
	const secret = "SENTINEL-KEY-VALUE-do-not-log"
	if err := os.WriteFile(key, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	env["RESET_E2E_AMALIT_KEY_FILE"] = key
	env["RESET_E2E_KEY_FILE"] = key
	f.status = []string{`{"outcome":"none"}`}
	d.Wait = 20 * time.Millisecond
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := d.Reset(context.Background())
	if err == nil {
		t.Fatal("expected the timeout")
	}
	all := strings.Join(f.calls, "\n") + "\n" + err.Error()
	p := err.Error()[strings.LastIndex(err.Error(), " ")+1:]
	b, _ := os.ReadFile(p)
	all += "\n" + string(b)
	if strings.Contains(all, secret) {
		t.Fatal("the key's value reached a call, an error or the digest file")
	}
}
