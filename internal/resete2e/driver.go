package resete2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The host driver for a host with Orca and Claude Code (cli#4579): `reset-e2e driver start|reset|cleanup`, the program
// ExecEnv calls. It is a first cut: the shapes host-orca and hand-started with the claude agent, and the evidence the five
// assertions of a passing reset read (the normal case). A case or shape it cannot fill is refused with a clear error, never
// judged on evidence it did not collect.
//
// What it needs in the environment of `reset-e2e run`, besides what ExecEnv sets:
//
//	RESET_E2E_TERMINAL   the Orca terminal handle of the disposable worker's idle shell
//	RESET_E2E_KEY_FILE   the file holding the disposable agent's API key; read by the SHELL in the terminal, never by this process
//	RESET_E2E_BIN        the reset-e2e binary (the fault runner the orca wrapper calls); default: this program
//	RESET_E2E_MODEL      the agent's model (default claude-haiku-5-5: the cheapest, the harness judges no answer)
//
// It never reads the screen: the terminal is only typed into and waited on (`orca terminal wait --for tui-idle`), and every
// assertion is judged from the agent's own transcript, the status record, the reset log, the recover file and the process table.

// ErrUnsupported is a case, shape or tool the driver does not fill the evidence for.
var ErrUnsupported = errors.New("unsupported by this driver")

// Supports is nil when the driver can run the case, shape and tool in its environment.
func (d *Driver) Supports() error {
	return d.checkSupported()
}

// Runner runs a command and returns its stdout. Tests inject one.
type Runner func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error)

// Driver is the host driver. Getenv, Run and Sleep are seams for tests.
type Driver struct {
	Getenv func(string) string
	Run    Runner
	Sleep  func(time.Duration)
	Now    func() time.Time
	// PidAlive reports whether the process is the agent still running; tests replace it.
	PidAlive func(pid int) bool
	// PidIsAgent reports whether the process is the agent this run launched (its command line), so a reused pid is not killed.
	PidIsAgent func(pid int) bool
	// Poll and Wait bound how long a verb waits for the reset to finish and the agent to idle.
	Poll, Wait time.Duration

	early []string // the terminal's screen in the first polls after the ask, for a failure's digest file (diagnosis only)
}

type driverState struct {
	Pid      int      `json:"pid"`
	Session  string   `json:"session"`
	Binding  string   `json:"binding"`
	Worktree string   `json:"worktree"`
	Before   []string `json:"transcriptsBefore"`
}

const launchedFile = "agent.launched"

const stateFile = "driver-state.json"

func (d *Driver) env(k string) string { return d.Getenv(k) }

func (d *Driver) need(keys ...string) error {
	for _, k := range keys {
		if d.env(k) == "" {
			return fmt.Errorf("driver: %s is not set", k)
		}
	}
	return nil
}

// checkSupported is the part of the scope that needs no environment but the case, the tool and the shape.
func (d *Driver) checkSupported() error {
	if c := d.env(CaseEnv); c != "normal" {
		return fmt.Errorf("%w: the case %q (this driver fills the evidence of the normal case only)", ErrUnsupported, c)
	}
	if t := d.env(ToolEnv); t != "claude" {
		return fmt.Errorf("%w: the tool %q (claude only)", ErrUnsupported, t)
	}
	if s := d.env(ShapeEnv); s != string(ShapeHostOrca) && s != string(ShapeHandStarted) {
		return fmt.Errorf("%w: the shape %q (host-orca, hand-started)", ErrUnsupported, s)
	}
	return nil
}

func (d *Driver) checkScope() error {
	if err := d.checkSupported(); err != nil {
		return err
	}
	if err := d.need("RESET_E2E_TERMINAL", "RESET_E2E_KEY_FILE", "RESET_E2E_CONFIG_HOME", "RESET_E2E_WORKTREE", "RESET_E2E_WORKER"); err != nil {
		return err
	}
	if !strings.HasPrefix(d.env("RESET_E2E_WORKER"), DisposablePrefix) {
		return fmt.Errorf("%s: the driver touches only a worker named %s…", ReasonNotDisposable, DisposablePrefix)
	}
	return nil
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (d *Driver) orca(ctx context.Context, args ...string) ([]byte, error) {
	return d.Run(ctx, "", nil, "orca", append([]string{"terminal"}, args...)...)
}

func (d *Driver) send(ctx context.Context, text string) error {
	_, err := d.orca(ctx, "send", "--terminal", d.env("RESET_E2E_TERMINAL"), "--text", text, "--enter")
	return err
}

func (d *Driver) idle(ctx context.Context) error {
	_, err := d.orca(ctx, "wait", "--terminal", d.env("RESET_E2E_TERMINAL"), "--for", "tui-idle", "--timeout-ms", strconv.Itoa(int(d.Wait/time.Millisecond)))
	return err
}

// terminalWorktree is the worktree Orca says the terminal is in.
func (d *Driver) terminalWorktree(ctx context.Context) (string, error) {
	out, err := d.orca(ctx, "show", "--terminal", d.env("RESET_E2E_TERMINAL"), "--json")
	if err != nil {
		return "", fmt.Errorf("driver: the terminal: %w", err)
	}
	var v struct {
		Result struct {
			Terminal struct {
				WorktreePath string `json:"worktreePath"`
			} `json:"terminal"`
			WorktreePath string `json:"worktreePath"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", fmt.Errorf("driver: the terminal: %w", err)
	}
	if v.Result.Terminal.WorktreePath != "" {
		return v.Result.Terminal.WorktreePath, nil
	}
	return v.Result.WorktreePath, nil
}

func sameDir(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// tokenPrefix is the shell text, inside the agent's own launch shell, that exports AMALIT_TOKEN from a key file named by
// RESET_E2E_AMALIT_KEY_FILE (a dedicated App key of the test App, Xan's ruling on condition 2): the file is read by that shell,
// never by this process, and the value is in no argument list, since it is expanded inside the quoted script.
func tokenPrefix(keyFile string) string {
	if keyFile == "" {
		return ""
	}
	return "AMALIT_TOKEN=\"$(cat " + shq(keyFile) + ")\"; export AMALIT_TOKEN; "
}

// verifyTarget refuses, before anything is typed, a terminal that is not the disposable worker's: Orca must say the terminal is
// in the scratch worktree, and `whoami` there must name the disposable worker bound in the one test App (by id:
// RESET_E2E_APP_ID, required, because a run's --app can be a reference and the check must not be a tautology).
func (d *Driver) verifyTarget(ctx context.Context) (whoami, error) {
	refuse := func(why string) (whoami, error) { return whoami{}, fmt.Errorf("%s: %s", ReasonNotDisposable, why) }
	if d.env("RESET_E2E_APP_ID") == "" {
		return refuse("RESET_E2E_APP_ID (the test App's id) is not set")
	}
	wt := d.env("RESET_E2E_WORKTREE")
	tw, err := d.terminalWorktree(ctx)
	if err != nil {
		return whoami{}, err
	}
	if !sameDir(tw, wt) {
		return refuse("the terminal is not in the disposable worker's worktree")
	}
	who, err := d.whoami(ctx, wt)
	if err != nil {
		return whoami{}, err
	}
	if who.WorkerName != d.env("RESET_E2E_WORKER") || !strings.HasPrefix(who.WorkerName, DisposablePrefix) {
		return refuse("the worktree's worker is not the disposable worker")
	}
	if who.AppID != d.env("RESET_E2E_APP_ID") {
		return refuse("the worker is not bound in the test App")
	}
	return who, nil
}

// AllowedCommands are the only commands the agent under test may run without a prompt: the reset and the recovery line's own
// steps. A prefix rule does not cover a root flag before the subcommand (`amalit --as-me team …`), and `team session start`
// (which can bind) is not here, so a command outside the list stops at a prompt no one answers.
var AllowedCommands = []string{
	"Bash(amalit team session reset-context:*)", "Bash(amalit team session boot-prompt:*)", "Bash(amalit team session recover:*)",
	"Bash(amalit team session take-checkpoint:*)", "Bash(amalit team session whoami:*)",
	"Bash(hadron team session reset-context:*)", "Bash(hadron team session boot-prompt:*)", "Bash(hadron team session recover:*)",
	"Bash(hadron team session take-checkpoint:*)", "Bash(hadron team session whoami:*)",
}

// DeniedCommands are refused outright: acting as the person is not the agent's to do (`--as-me`), wherever the flag stands.
var DeniedCommands = []string{"Bash(*--as-me*)", "Bash(*auth login*)", "Bash(*AMALIT_TOKEN*)"}

// IsAgentOfHome reports whether a process (its /proc cmdline and environ, NUL-separated) is a `claude` launched with this run's
// throwaway config home, so a reused pid that is another worker's agent is not the process a cleanup ends.
func IsAgentOfHome(cmdline, environ []byte, home string) bool {
	if home == "" {
		return false
	}
	argv0 := strings.SplitN(string(cmdline), "\x00", 2)[0]
	if filepath.Base(argv0) != "claude" && !strings.Contains(string(cmdline), "claude") {
		return false
	}
	for _, kv := range strings.Split(string(environ), "\x00") {
		if kv == "CLAUDE_CONFIG_DIR="+filepath.Join(home, "claude") {
			return true
		}
	}
	return false
}

// seedAgentConfig writes the throwaway config home's Claude files so a first launch stops at no dialog: onboarding done, the
// scratch worktree trusted, `amalit` commands allowed without a prompt, and the API key read at run time by `apiKeyHelper`
// from its file (this process never reads it).
func seedAgentConfig(home, worktree, keyFile, server, appID string) error {
	dir := filepath.Join(home, "claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	trust := map[string]any{"hasTrustDialogAccepted": true, "hasCompletedProjectOnboarding": true}
	projects := map[string]any{worktree: trust}
	if real, err := filepath.EvalSymlinks(worktree); err == nil {
		projects[real] = trust
	}
	global, _ := json.Marshal(map[string]any{
		"hasCompletedOnboarding": true, "theme": "dark",
		"projects": projects,
	})
	settings, _ := json.Marshal(map[string]any{
		"apiKeyHelper": "cat " + shq(keyFile),
		"permissions":  map[string]any{"allow": AllowedCommands, "deny": DeniedCommands},
	})
	// The amalit config the agent sees: which server and App, and nothing else; no login is copied here (the worker session's
	// own credential is found under the state directory, which is not redirected).
	cfgDir := filepath.Join(home, "xdg", "amalit")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return err
	}
	var cfg strings.Builder
	if server != "" {
		cfg.WriteString("server = " + strconv.Quote(server) + "\n")
	}
	if appID != "" {
		cfg.WriteString("app = " + strconv.Quote(appID) + "\n")
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(cfg.String()), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), global, 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0o600)
}

// Start makes the orca wrapper, launches the agent in the terminal under the throwaway config home and the disposable key, and
// records the agent's pid and the session it starts in.
func (d *Driver) Start(ctx context.Context) error {
	if err := d.checkScope(); err != nil {
		return err
	}
	home, wt := d.env("RESET_E2E_CONFIG_HOME"), d.env("RESET_E2E_WORKTREE")
	who0, err := d.verifyTarget(ctx)
	if err != nil {
		return err
	}
	if err := seedAgentConfig(home, wt, d.env("RESET_E2E_KEY_FILE"), who0.Server, who0.AppID); err != nil {
		return err
	}
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return err
	}
	self := d.env("RESET_E2E_BIN")
	if self == "" {
		self, _ = os.Executable()
	}
	realOrca, err := d.Run(ctx, "", nil, "which", "orca")
	if err != nil {
		return fmt.Errorf("driver: no orca on PATH: %w", err)
	}
	wrapper := "#!/bin/sh\nexec " + shq(self) + " orca-shim -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "orca"), []byte(wrapper), 0o700); err != nil {
		return err
	}
	pidFile := filepath.Join(home, "agent.pid")
	model := d.env("RESET_E2E_MODEL")
	if model == "" {
		model = "claude-haiku-5-5"
	}
	// The key is read by the agent's apiKeyHelper from its file (seedAgentConfig); it is never in this process or in a log of it.
	line := "cd " + shq(wt) + " && env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN -u CLAUDE_CODE_OAUTH_TOKEN -u AMALIT_TOKEN" +
		" XDG_CONFIG_HOME=" + shq(filepath.Join(home, "xdg")) +
		" CLAUDE_CONFIG_DIR=" + shq(filepath.Join(home, "claude")) +
		" CODEX_HOME=" + shq(filepath.Join(home, "codex")) +
		" PATH=" + shq(bin) + ":\"$PATH\"" +
		" " + PlanEnv + "=" + shq(d.env(PlanEnv)) +
		" " + SwitchesEnv + "=" + shq(d.env(SwitchesEnv)) +
		" " + RealOrcaEnv + "=" + shq(strings.TrimSpace(string(realOrca))) +
		" " + CallLogEnv + "=" + shq(filepath.Join(home, "orca-calls.log")) +
		" sh -c " + shq(tokenPrefix(d.env("RESET_E2E_AMALIT_KEY_FILE"))+"echo $$ > "+shq(pidFile)+"; exec claude --model "+shq(model))
	// Marked before anything is typed: a Start that fails after the launch must still be cleaned up by pid.
	if err := os.WriteFile(filepath.Join(home, launchedFile), nil, 0o600); err != nil {
		return err
	}
	if err := d.send(ctx, line); err != nil {
		return fmt.Errorf("driver: launch: %w", err)
	}
	if err := d.idle(ctx); err != nil {
		return fmt.Errorf("driver: the agent did not come up: %w", err)
	}
	pid, err := readPid(pidFile)
	if err != nil {
		return err
	}
	who, err := d.whoami(ctx, wt)
	if err != nil {
		return err
	}
	st := driverState{Pid: pid, Session: who.SessionID, Binding: who.BindingPath, Worktree: wt, Before: transcripts(home)}
	b, _ := json.Marshal(st)
	return os.WriteFile(filepath.Join(home, stateFile), b, 0o600)
}

type whoami struct {
	SessionID   string `json:"sessionId"`
	BindingPath string `json:"bindingPath"`
	WorkerName  string `json:"workerName"`
	AppID       string `json:"appId"`
	Server      string `json:"server"`
}

func (d *Driver) whoami(ctx context.Context, wt string) (whoami, error) {
	out, err := d.Run(ctx, wt, nil, "amalit", "team", "session", "whoami", "--json")
	if err != nil {
		return whoami{}, fmt.Errorf("driver: whoami: %w", err)
	}
	var w whoami
	if err := json.Unmarshal(out, &w); err != nil {
		return whoami{}, fmt.Errorf("driver: whoami: %w", err)
	}
	return w, nil
}

type statusOut struct {
	StatusRecord
	LogFile string `json:"logFile"`
}

func (d *Driver) status(ctx context.Context, wt string) (statusOut, error) {
	out, err := d.Run(ctx, wt, nil, "amalit", "team", "session", "reset-context", "--status", "--json")
	if err != nil {
		return statusOut{}, fmt.Errorf("driver: --status: %w", err)
	}
	var s statusOut
	if err := json.Unmarshal(out, &s); err != nil {
		return statusOut{}, fmt.Errorf("driver: --status: %w", err)
	}
	return s, nil
}

// Reset has the agent run `reset-context`, waits for the reset to finish and for the recovered conversation to go idle, and
// prints the Evidence.
func (d *Driver) Reset(ctx context.Context) (Evidence, error) {
	if err := d.checkScope(); err != nil {
		return Evidence{}, err
	}
	home, wt := d.env("RESET_E2E_CONFIG_HOME"), d.env("RESET_E2E_WORKTREE")
	var st driverState
	raw, err := os.ReadFile(filepath.Join(home, stateFile))
	if err != nil {
		return Evidence{}, fmt.Errorf("driver: no start state: %w", err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return Evidence{}, err
	}
	if _, err := d.verifyTarget(ctx); err != nil {
		return Evidence{}, err
	}
	prev, _ := d.status(ctx, wt)
	sentAt := d.Now()
	if err := d.send(ctx, "Run `amalit team session reset-context --json` now, then follow the recovery line that appears."); err != nil {
		return Evidence{}, fmt.Errorf("driver: ask for the reset: %w", err)
	}
	var cur statusOut
	deadline := time.Now().Add(d.Wait)
	for {
		d.Sleep(d.Poll)
		// The reset's own terminal check runs while the agent is mid-turn, and its refusal keeps no line: the screen as it was
		// then is what names the row it could not read, and the deadline's screen is not that screen.
		if len(d.early) < 8 {
			scr, _ := d.orca(ctx, "read", "--terminal", d.env("RESET_E2E_TERMINAL"), "--screen")
			d.early = append(d.early, fmt.Sprintf("[poll %d]\n%s", len(d.early)+1, scr))
		}
		if cur, err = d.status(ctx, wt); err != nil {
			return Evidence{}, err
		}
		// A reset of this ask: a new ID that started after the ask was typed (a failed read of the earlier record above must not
		// let that record pass for this one).
		fresh := cur.ResetID != "" && cur.ResetID != prev.ResetID && !cur.StartedAt.Before(sentAt.Add(-10*time.Second))
		if fresh && cur.Outcome != StatusPending && cur.Outcome != "" {
			break
		}
		if time.Now().After(deadline) {
			return Evidence{}, errors.New("driver: the reset did not finish in time" + d.digestOfNewest(ctx))
		}
	}
	_ = d.idle(ctx) // the recovered conversation finishes its recovery, or the wait times out and the judge sees what ran
	ev := Evidence{}
	var entry LogEntry
	var haveLog bool
	if cur.LogFile != "" {
		if f, err := os.Open(cur.LogFile); err == nil { // #nosec G304 -- the path the CLI's own --status names
			entry, haveLog, _ = LogEntryFor(f, cur.ResetID)
			_ = f.Close()
		}
	}
	FillFromRecords(&ev, cur.StatusRecord, entry, haveLog)
	files := transcripts(home)
	var newFiles []string
	for _, f := range files {
		if !contains(st.Before, f) {
			newFiles = append(newFiles, f)
		}
	}
	all := append(append([]string{}, st.Before...), newFiles...)
	if len(all) > 0 {
		ev.Old = readConversation(all[0], ev.ResetID)
	}
	if len(newFiles) > 0 {
		ev.New = readConversation(newFiles[len(newFiles)-1], ev.ResetID)
	} else if len(all) > 1 {
		ev.New = readConversation(all[len(all)-1], ev.ResetID)
	}
	ev.AgentPIDBefore = st.Pid
	if d.PidAlive(st.Pid) {
		ev.AgentPIDAfter = st.Pid
	}
	ev.WorktreeBefore, ev.WorktreeAfter = st.Worktree, wt
	ev.SessionBefore, ev.BindingBefore = st.Session, st.Binding
	if who, err := d.whoami(ctx, wt); err == nil {
		ev.SessionAfter, ev.BindingAfter = who.SessionID, who.BindingPath
	}
	if _, err := os.Stat(filepath.Join(wt, ".amalit", "recover.md")); err == nil {
		ev.RecoverFilePresent = true
	}
	return ev, nil
}

// Cleanup interrupts and closes the agent in the terminal and removes what the run left in the worktree's recover file.
func (d *Driver) Cleanup(ctx context.Context) error {
	if err := d.checkScope(); err != nil {
		return err
	}
	if _, err := d.verifyTarget(ctx); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(d.env("RESET_E2E_WORKTREE"), ".amalit", "recover.md"))
	home := d.env("RESET_E2E_CONFIG_HOME")
	if _, err := os.Stat(filepath.Join(home, launchedFile)); err != nil {
		return nil // nothing was launched
	}
	// The pid: the run's state if Start got that far, else the file the launch line wrote.
	pid := 0
	if raw, err := os.ReadFile(filepath.Join(home, stateFile)); err == nil { // #nosec G304 -- the run's own home
		var st driverState
		if json.Unmarshal(raw, &st) == nil {
			pid = st.Pid
		}
	}
	if pid <= 0 {
		pid, _ = readPid(filepath.Join(home, "agent.pid"))
	}
	if pid <= 0 {
		return errors.New("driver: the agent was launched but its pid is unknown; end it by hand")
	}
	if !d.PidAlive(pid) {
		return nil
	}
	// An interrupt does not end the agent: end the process the launch line recorded, if it is still the agent (a reused pid
	// is somebody else's), then see it gone, so the next case does not type into a live agent.
	if d.PidIsAgent != nil && !d.PidIsAgent(pid) {
		return fmt.Errorf("driver: pid %d is alive but is not the agent; not killing it", pid)
	}
	_, _ = d.Run(ctx, "", nil, "kill", strconv.Itoa(pid))
	for i := 0; i < 50 && d.PidAlive(pid); i++ {
		d.Sleep(200 * time.Millisecond)
	}
	if d.PidAlive(pid) {
		return fmt.Errorf("driver: the agent (pid %d) is still running after cleanup", pid)
	}
	return nil
}

func transcripts(home string) []string {
	m, _ := filepath.Glob(filepath.Join(home, "claude", "projects", "*", "*.jsonl"))
	sort.Slice(m, func(i, j int) bool {
		a, _ := os.Stat(m[i])
		b, _ := os.Stat(m[j])
		if a == nil || b == nil {
			return m[i] < m[j]
		}
		return a.ModTime().Before(b.ModTime())
	})
	return m
}

func readConversation(path, resetID string) Conversation {
	f, err := os.Open(path) // #nosec G304 -- a transcript under the run's own throwaway config home
	if err != nil {
		return Conversation{}
	}
	defer func() { _ = f.Close() }()
	c, _ := ParseClaudeTranscript(f, resetID)
	return c
}

func readPid(path string) (int, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- the pid file the launch line wrote in the run's home
	if err != nil {
		return 0, fmt.Errorf("driver: no agent pid: %w", err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n <= 0 {
		return 0, errors.New("driver: the agent pid file is not a pid")
	}
	return n, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// digestOfNewest writes what the agent did in the newest transcript to a file beside the throwaway home (mode 0600, in the
// scratch root) and names the file: the home is removed at cleanup, and with it the only record of why a run failed. The error
// text, which reaches logs, carries the path and no transcript text.
func (d *Driver) digestOfNewest(ctx context.Context) string {
	home := d.env("RESET_E2E_CONFIG_HOME")
	ts := transcripts(home)
	if len(ts) == 0 {
		return " (no transcript)"
	}
	f, err := os.Open(ts[len(ts)-1]) // #nosec G304 -- a transcript under the run's own throwaway config home
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	out := filepath.Join(filepath.Dir(home), filepath.Base(home)+"-transcript-digest.txt")
	text := TranscriptDigest(f) + "\n"
	// What the reset had reached, and what the terminal showed (for the person reading the failure only: the screen is never
	// judged and never leaves this 0600 file).
	if st, err := d.Run(ctx, d.env("RESET_E2E_WORKTREE"), nil, "amalit", "team", "session", "reset-context", "--status", "--json"); err == nil {
		text += "\n--- reset-context --status --json ---\n" + string(st) + "\n"
	}
	if len(d.early) > 0 {
		text += "\n--- the terminal screen in the first polls after the ask, mid-turn (diagnosis only) ---\n" + strings.Join(d.early, "\n") + "\n"
	}
	if scr, err := d.orca(ctx, "read", "--terminal", d.env("RESET_E2E_TERMINAL"), "--screen"); err == nil {
		text += "\n--- the terminal screen now (diagnosis only) ---\n" + string(scr) + "\n"
	}
	if err := os.WriteFile(out, []byte(text), 0o600); err != nil {
		return ""
	}
	return "; what the agent did is in " + out
}
