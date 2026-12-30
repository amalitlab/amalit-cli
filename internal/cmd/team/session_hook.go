package team

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4578 part 1: `amalit team session hook`, the command Claude Code runs on SessionStart, UserPromptSubmit and
// Stop. A reset clears the agent by typing /clear from a detached helper, and a fixed wait after that proves nothing;
// the tool itself reports the moment (a SessionStart with source "clear", documented at
// code.claude.com/docs/en/hooks). This command turns that event into a stamp beside the binding, which the helper reads.
//
// The hook is a report, never a control, and it is the most-run command in a session, so its contract is narrow: local
// only (no network, no credentials), one line of output at most (SessionStart, when a recover file exists), exit 0 in
// every case, nothing at all in a directory with no session binding, and under a second whatever it is given.

const (
	// resetSignalFile is the hook's stamps for the pending reset, beside the binding (0600, under its lock).
	resetSignalFile = "hadron-team-reset-signal.json"
	// hookSeenFile says the hook has fired in this session: until it has, the reset treats the hook as absent.
	hookSeenFile = "hadron-team-hook-seen.json"

	// hookBudget is the whole life of one hook run. The agent tool also bounds it; this keeps the command itself fast.
	hookBudget = 800 * time.Millisecond
	// hookMaxInput bounds what is read of the event on stdin.
	hookMaxInput = 64 << 10

	// recoverFileRel is the recover file a reset leaves in the worktree (cli#4576). The hook points the fresh
	// conversation at it when it exists; nothing else about it is this command's.
	recoverFileRel = ".amalit/recover.md"
	recoverLine    = "Your context was cleared or restarted. Read .amalit/recover.md first: it says what you were doing and what to run next."
)

// hookEvent is the part of the tool's event this command reads. Unknown fields are ignored.
type hookEvent struct {
	Name   string `json:"hook_event_name"`
	Source string `json:"source"`
	Cwd    string `json:"cwd"`
}

// resetSignal is what the hook stamped for one reset: no screen text, no prompt text, no path.
type resetSignal struct {
	Version   int    `json:"version"`
	ResetID   string `json:"resetId"`
	SessionID string `json:"sessionId"`
	// TurnStoppedAt: the turn that asked for the reset has ended (a Stop after the reset was requested).
	TurnStoppedAt *time.Time `json:"turnStoppedAt,omitempty"`
	// ClearFinishedAt: a SessionStart with source "clear" after the helper typed /clear: the clear has taken effect.
	ClearFinishedAt *time.Time `json:"clearFinishedAt,omitempty"`
	// PromptSubmittedAt: a prompt went into the fresh conversation before the recovery line was typed.
	PromptSubmittedAt *time.Time `json:"promptSubmittedAt,omitempty"`
	// PointerPrintedAt: the hook printed the pointer line into the fresh conversation. Only then does a prompt that came
	// first mean the conversation already holds the way back; a prompt with no pointer printed is not recovery.
	PointerPrintedAt *time.Time `json:"pointerPrintedAt,omitempty"`
}

// hookSeenRecord is the first time the hook ran in a session.
type hookSeenRecord struct {
	Version   int       `json:"version"`
	SessionID string    `json:"sessionId"`
	FirstAt   time.Time `json:"firstAt"`
	LastEvent string    `json:"lastEvent"`
}

// hookNow is the hook's clock; a variable only so a test fixes it.
var hookNow = time.Now

// stampResetSignal applies one event to the pending reset's stamps. It is the whole of the hook's judgement, kept pure
// so the rules are tested without a process:
//
//   - Stop stamps the turn as ended only before the clear was typed, and only if it came after the reset was requested
//     (an earlier turn's Stop proves nothing about this one).
//   - A prompt submitted after that Stop, before the clear, takes the stamp back: a queued message starts a new turn
//     right after the old one stops, and the NEWEST stamp decides (Victor's read of cor:agt:050:27 part 3).
//   - SessionStart with source "clear" stamps the clear finished only if the helper has typed /clear and the event is
//     not older than that: a /clear a person typed on their own, before the helper's, is not this reset's.
//   - UserPromptSubmit stamps a prompt only after the clear finished: before it, the prompt went to the old context.
func stampResetSignal(req clearRequest, sig resetSignal, ev hookEvent, now time.Time) (resetSignal, bool) {
	if req.ResetID == "" {
		return sig, false
	}
	if sig.ResetID != req.ResetID || sig.SessionID != req.SessionID {
		sig = resetSignal{Version: 1, ResetID: req.ResetID, SessionID: req.SessionID}
	}
	changed := false
	set := func(p **time.Time) {
		t := now.UTC()
		*p = &t
		changed = true
	}
	switch ev.Name {
	case "Stop":
		if req.ClearTypedAt == nil && !now.Before(req.StartedAt) {
			set(&sig.TurnStoppedAt)
		}
	case "SessionStart":
		if ev.Source == "clear" && req.ClearTypedAt != nil && !now.Before(*req.ClearTypedAt) && sig.ClearFinishedAt == nil {
			set(&sig.ClearFinishedAt)
		}
	case "UserPromptSubmit":
		switch {
		case req.ClearTypedAt == nil && sig.TurnStoppedAt != nil && !now.Before(req.StartedAt):
			sig.TurnStoppedAt = nil // a new turn began after the stop
			changed = true
		case sig.ClearFinishedAt != nil && sig.PromptSubmittedAt == nil:
			set(&sig.PromptSubmittedAt)
		}
	}
	return sig, changed
}

// handleHookEvent is one run of the hook for a bound session: it stamps, and returns the one line to print ("" for none).
func handleHookEvent(ctx context.Context, raw []byte) string {
	var ev hookEvent
	if json.Unmarshal(raw, &ev) != nil || ev.Name == "" {
		return "" // not an event of this tool: nothing is recorded, nothing is said
	}
	loc, err := locateBinding(ctx, false)
	if err != nil {
		return ""
	}
	b, err := readBindingAt(filepath.Join(loc.dir, bindingFileName))
	if err != nil || b == nil || b.SessionID == "" {
		return ""
	}
	now := hookNow()
	// The pointer is for THE conversation this reset's clear started, and no other (Victor, cor:agt:050:27 part 3): a
	// pending reset of the bound session whose /clear has been typed, and a SessionStart no older than that. A
	// compaction, a start or a resume prints nothing, and neither does the conversation that asked for the reset (a
	// reset that is still waiting has typed nothing), whose one-time checkpoint it would otherwise use up. (The recover
	// file carries the reset it was written for once cli#4576 lands; the match on that id joins this test then.)
	printLine := false
	// The recover file is looked for BEFORE the binding lock is taken: finding it can run git (clearWorktree), and a slow
	// git must not hold the lock every other command of this worker waits on (cli#4601). Only a SessionStart that follows
	// a /clear can print the pointer, so no other event pays for the probe.
	recoverExists := ev.Name == "SessionStart" && ev.Source == "clear" && recoverProbe(ctx, ev.Cwd)
	_ = withBindingLockAt(loc, func(h cacheHandle) error {
		if seen, ok := readHookSeen(h); !ok || seen.SessionID != b.SessionID {
			_ = writeHandleJSON(h, hookSeenFile, hookSeenRecord{Version: 1, SessionID: b.SessionID, FirstAt: now.UTC(), LastEvent: ev.Name})
		}
		req, ok, _ := h.readClearRequest()
		if !ok || req.SessionID != b.SessionID {
			return nil
		}
		pointsAtRecover := ev.Name == "SessionStart" && ev.Source == "clear" && req.ResetID != "" && req.ClearTypedAt != nil && !now.Before(*req.ClearTypedAt)
		var sig resetSignal
		if raw, rerr := h.readFile(resetSignalFile); rerr == nil {
			_ = json.Unmarshal(raw, &sig)
		}
		next, changed := stampResetSignal(req, sig, ev, now)
		ptr := pointsAtRecover && recoverExists
		if ptr {
			t := now.UTC()
			next.PointerPrintedAt, changed = &t, true
		}
		if changed {
			if err := writeHandleJSON(h, resetSignalFile, next); err != nil {
				return err // nothing recorded, so nothing printed: the helper would read a pointer that was never stamped
			}
		}
		printLine = ptr
		return nil
	})
	if printLine {
		return recoverLine
	}
	return ""
}

// recoverProbe is recoverFileExists; a test replaces it to see what the caller holds while it runs.
var recoverProbe = recoverFileExists

// recoverFileExists reports whether the worktree has a recover file: under the event's cwd, else the working directory,
// else its Git root. A name a person put there that is not a regular file is not one.
func recoverFileExists(ctx context.Context, cwd string) bool {
	dirs := []string{cwd}
	if wd, err := workingDir(); err == nil {
		dirs = append(dirs, wd)
	}
	if root, err := clearWorktree(ctx); err == nil {
		dirs = append(dirs, root)
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if st, err := os.Stat(filepath.Join(d, filepath.FromSlash(recoverFileRel))); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func readHookSeen(h cacheHandle) (hookSeenRecord, bool) {
	raw, err := h.readFile(hookSeenFile)
	if err != nil {
		return hookSeenRecord{}, false
	}
	var r hookSeenRecord
	if json.Unmarshal(raw, &r) != nil {
		return hookSeenRecord{}, false
	}
	return r, true
}

// readHookSeenAt and readResetSignalAt are the helper's reads, outside the lock (a stamp is written whole by an atomic
// rename, so a read sees the old file or the new one).
func readHookSeenAt(loc bindingLoc) (hookSeenRecord, bool) {
	raw, err := os.ReadFile(filepath.Join(loc.dir, hookSeenFile)) // #nosec G304 -- beside the binding
	if err != nil {
		return hookSeenRecord{}, false
	}
	var r hookSeenRecord
	if json.Unmarshal(raw, &r) != nil {
		return hookSeenRecord{}, false
	}
	return r, true
}

func readResetSignalAt(loc bindingLoc) (resetSignal, bool) {
	raw, err := os.ReadFile(filepath.Join(loc.dir, resetSignalFile)) // #nosec G304 -- beside the binding
	if err != nil {
		return resetSignal{}, false
	}
	var s resetSignal
	if json.Unmarshal(raw, &s) != nil {
		return resetSignal{}, false
	}
	return s, true
}

// hookFiredIn says the hook has run in this session.
func hookFiredIn(loc bindingLoc, sessionID string) bool {
	r, ok := readHookSeenAt(loc)
	return ok && r.SessionID == sessionID && sessionID != ""
}

// ---- the command ----

// sessionHookCheckDTO is the stable --json shape of `session hook --check`.
type sessionHookCheckDTO struct {
	Tool      string `json:"tool"`
	File      string `json:"file"`
	Installed bool   `json:"installed"`
	// Fired: the hook has run in this session. Until it has, the reset treats the hook as absent.
	Fired        bool    `json:"fired"`
	FirstFiredAt *string `json:"firstFiredAt"`
	// Usable: installed and fired, so a reset waits on its signal.
	Usable bool `json:"usable"`
	// OtherBinary is the path another binary's hook runs, when this worktree has such a live hook and none for this
	// build (cli#4678); null otherwise.
	OtherBinary *string `json:"otherBinary"`
	Note        string  `json:"note"`
}

func newCmdSessionHook(f *cmdutil.Factory) *cobra.Command {
	var check, install bool
	cmd := &cobra.Command{
		Use:   "hook [--check] [--install]",
		Short: "The agent tool's session hook: tells a reset that the clear has finished",
		Long: `Run by Claude Code on SessionStart, UserPromptSubmit and Stop, with the event as JSON on stdin.
It is how a reset (` + "`team session reset-context`" + `) learns that the clear it typed has finished, so the line
that boots the cleared conversation is typed on the tool's own signal and not after a guess.

The command is local only: no network call, no credentials. It prints nothing, except on SessionStart in a worktree
that has a .amalit/recover.md, where it prints one line pointing the fresh conversation at that file. It exits 0 in
every case, and does nothing in a directory with no session binding. It records only times and a reset id beside
the session binding, never text from the screen or a prompt.

` + "`team session start`" + ` adds the hook to .claude/settings.local.json in this worktree for Claude Code. It only adds:
other hooks and settings stay, and a second run changes nothing. An agent that is already running reloads hooks from a
changed settings file; until the hook has fired once in the session, a reset treats it as absent and uses the full
screen check, as it did before the hook existed.

  --check    say whether the hook is installed in this worktree and whether it has fired in this session
  --install  add the hook (what ` + "`session start`" + ` does) for a session started without --tool

Where an organization's settings do not allow hooks (a managed Claude plan may restrict them), --check says installed
and not fired, and a reset keeps using the screen check. Codex has no hook here: a reset of a Codex agent has no signal.`,
		Example: `  amalit team session hook --check
  amalit team session hook --install --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if check || install {
				return runSessionHookCommand(cmd.Context(), f, check, install)
			}
			runSessionHookEvent(cmd.Context(), f)
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "say whether the hook is installed here and has fired in this session")
	cmd.Flags().BoolVar(&install, "install", false, "add the hook to this worktree's .claude/settings.local.json")
	return cmd
}

// runSessionHookEvent is the hook proper. It cannot fail: whatever goes wrong, it prints nothing and the caller exits 0.
func runSessionHookEvent(ctx context.Context, f *cmdutil.Factory) {
	defer func() { _ = recover() }()
	ctx, cancel := context.WithTimeout(ctx, hookBudget)
	defer cancel()
	in := f.IOStreams.In
	if in == nil || f.IOStreams.IsInputTerminal() {
		return // a person ran it: there is no event to read
	}
	type result struct{ line string }
	done := make(chan result, 1)
	go func() {
		defer func() {
			if recover() != nil {
				done <- result{}
			}
		}()
		raw, _ := io.ReadAll(io.LimitReader(in, hookMaxInput))
		done <- result{handleHookEvent(ctx, raw)}
	}()
	select {
	case r := <-done:
		if r.line != "" {
			_, _ = fmt.Fprintln(f.IOStreams.Out, r.line)
		}
	case <-ctx.Done():
	}
}

func runSessionHookCommand(ctx context.Context, f *cmdutil.Factory, check, install bool) error {
	b, _, err := readBindingFile(ctx)
	if err != nil {
		return err
	}
	if b == nil || b.SessionID == "" {
		return exitcode.Newf(exitcode.NotFound, "no active session in this worktree — start one first; the hook stamps nothing without one")
	}
	loc, err := locateBinding(ctx, false)
	if err != nil {
		return err
	}
	_, plain, _ := piiBinding(ctx)
	root, err := worktreeRoot(ctx, plain)
	if err != nil {
		return exitcode.Newf(exitcode.Error, "finding where the hook goes: %v", err)
	}
	file := hostpoller.SessionHookFile(root)
	exe, accept, exeErr := runningHookBinaries()
	if install {
		if exeErr != nil {
			return exitcode.Newf(exitcode.Error, "the hook runs this binary by its full path, which cannot be found: %v", exeErr)
		}
		if tool := piiToolOf(b.Tool); tool != "" && tool != "claude" {
			return exitcode.Newf(exitcode.Usage, "this session runs in %s: only Claude Code has the session hook (Codex has no signal for a reset yet)", b.Tool)
		}
		wrote, ierr := hostpoller.InstallSessionHook(ctx, root, exe, accept...)
		if ierr != nil {
			return exitcode.Newf(exitcode.Error, "the hook was not installed in %s: %v", file, ierr)
		}
		if !check {
			return output.Write(f.IOStreams, f.JSON, struct {
				File    string `json:"file"`
				Changed bool   `json:"changed"`
			}{file, wrote}, func(w io.Writer) error {
				text := "✓ added the session hook to " + file
				if !wrote {
					text = "the session hook is already in " + file
				}
				_, e := fmt.Fprintln(w, text)
				return e
			})
		}
	}
	dto := sessionHookCheckDTO{Tool: piiToolOf(b.Tool), File: file}
	if exeErr == nil {
		// The hook runs this binary by its full path: a path that is gone (an upgrade removed it) is not installed, so
		// only forms still on disk are asked after.
		var live []string
		for _, p := range append([]string{exe}, accept...) {
			if _, serr := os.Stat(p); serr == nil {
				live = append(live, p)
			}
		}
		if len(live) > 0 {
			if has, herr := hostpoller.HasSessionHook(root, live...); herr == nil {
				dto.Installed = has
			}
		}
	}
	if seen, ok := readHookSeenAt(loc); ok && seen.SessionID == b.SessionID {
		dto.Fired = true
		s := seen.FirstAt.UTC().Format(time.RFC3339)
		dto.FirstFiredAt = &s
	}
	dto.Usable = dto.Installed && dto.Fired
	if !dto.Installed && exeErr == nil {
		// A hook for another binary that can still run: this build is not what it runs (cli#4678). The temp folder is
		// passed as empty so a hook inside it counts too: the question here is only whether another binary's hook is there.
		if other, ok := hostpoller.LiveForeignSessionHook(root, exe, "", accept...); ok {
			dto.OtherBinary = &other
		}
	}
	switch {
	case dto.Tool != "" && dto.Tool != "claude":
		dto.Note = "this tool has no session hook here: a reset has no signal and uses the screen check"
	case !dto.Installed && dto.OtherBinary != nil:
		dto.Note = "a hook for another binary is installed (" + *dto.OtherBinary + "): it does not run this build. `amalit team session hook --install` makes it run this one"
	case !dto.Installed:
		dto.Note = "not installed: run `amalit team session hook --install`; until then a reset uses the screen check"
	case !dto.Fired:
		dto.Note = "installed, but it has not fired in this session: a reset uses the screen check. A running agent reloads changed settings; if it never fires, the organization's settings may not allow hooks"
	default:
		dto.Note = "installed and fired: a reset waits on the tool's own signal"
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		_, e := fmt.Fprintf(w, "session hook: installed=%t fired=%t (%s)\n", dto.Installed, dto.Fired, dto.Note)
		return e
	})
}

// runningBinary is the full path the hook runs this binary by: the stable link the user ran when there is one (see
// stableBinary), else the binary's own path.
func runningBinary() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return stableBinary(exe, os.Args[0], exec.LookPath), nil
}

// stableBinary is the path the hook bakes in (cli#4601, choice (a)). A package manager's stable link (Homebrew's, say)
// survives an upgrade, its versioned target does not, and on Linux os.Executable already returns the resolved target,
// so the hook would name a path the next upgrade removes. When the name the user ran (arg0: a path as typed, else a
// lookup on PATH) is a link to this very binary, that name, made absolute and never resolved, is what the hook runs.
// Anything else (another binary under that name, no PATH hit, no arg0) keeps exe.
func stableBinary(exe, arg0 string, lookPath func(string) (string, error)) string {
	if arg0 == "" {
		return exe
	}
	cand := arg0
	if !strings.ContainsRune(arg0, filepath.Separator) {
		if lookPath == nil {
			return exe
		}
		p, err := lookPath(arg0)
		if err != nil {
			return exe
		}
		cand = p
	}
	abs, err := filepath.Abs(cand)
	if err != nil {
		return exe
	}
	got, err1 := filepath.EvalSymlinks(abs)
	want, err2 := filepath.EvalSymlinks(exe)
	if err1 != nil || err2 != nil || got != want {
		return exe
	}
	return abs
}

// hookBinaries is the path the hook is installed with and the other forms of this same binary a hook may already run
// by: the resolved target an earlier release baked in. `--check` accepts either (a hook installed before this change is
// not "not installed"), and the installer leaves either alone, so the file never holds both.
func hookBinaries() (exe string, accept []string, err error) {
	exe, err = runningBinary()
	if err != nil {
		return "", nil, err
	}
	if self, serr := os.Executable(); serr == nil {
		if r, rerr := filepath.EvalSymlinks(self); rerr == nil && r != exe {
			accept = append(accept, r)
		}
	}
	return exe, accept, nil
}

// runningHookBinaries is hookBinaries, a variable only so a test names the running build (cli#4698): the suite's own
// binary sits wherever `go test` put it, which a test must not depend on.
var runningHookBinaries = hookBinaries

// hookTempDir is the temp folder a build running from it is judged against; a variable only so a test sets it.
var hookTempDir = os.TempDir

// sessionHookInstaller is the one write `session start` makes, a variable only so a test of some other command does not
// write a hook into the checkout the suite runs in.
var sessionHookInstaller = hostpoller.InstallSessionHook

// SetSessionHookInstaller replaces that write for a test and returns the function that puts it back.
func SetSessionHookInstaller(fn func(ctx context.Context, root, exe string) (bool, error)) (restore func()) {
	old := sessionHookInstaller
	sessionHookInstaller = func(ctx context.Context, root, exe string, _ ...string) (bool, error) { return fn(ctx, root, exe) }
	return func() { sessionHookInstaller = old }
}

// installSessionHookAtStart adds the hook when a session starts or resumes, for Claude Code only (the tool is what
// the start was told: --tool, or what the host's launch passes). Best effort: a failure is one stderr line, never a
// refusal, because the reset works without the hook. Nothing is printed when it is there already.
func installSessionHookAtStart(ctx context.Context, f *cmdutil.Factory, tool string) {
	if t := piiToolOf(tool); t != "claude" {
		return
	}
	_, plain, _ := piiBinding(ctx)
	root, err := worktreeRoot(ctx, plain)
	if err != nil {
		return
	}
	exe, accept, err := runningHookBinaries()
	if err != nil {
		return
	}
	// A build running from the temp folder (a scratch or dev build) does not take over a live hook of a binary that
	// stays: if the scratch build is deleted, the hook would silently do nothing (cli#4678). `session hook --install`
	// still replaces it, and a hook whose binary is gone is replaced as before.
	if hostpoller.UnderDir(exe, hookTempDir()) {
		if other, ok := hostpoller.LiveForeignSessionHook(root, exe, hookTempDir(), accept...); ok {
			_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: left the reset session hook in %s as it is: it runs %s, and this build runs from the temp folder (%s). `amalit team session hook --install` makes it run this build\n", hostpoller.SessionHookFile(root), other, exe)
			return
		}
	}
	wrote, err := sessionHookInstaller(ctx, root, exe, accept...)
	switch {
	case err != nil:
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: the reset session hook was not installed in %s (%v): a reset will use the screen check\n", hostpoller.SessionHookFile(root), err)
	case wrote:
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: added the reset session hook to %s; a running agent picks it up from the changed file (`amalit team session hook --check` shows whether it has fired)\n", hostpoller.SessionHookFile(root))
	}
}
