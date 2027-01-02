package hostpoller

import (
	"context"
	"strings"
	"unicode"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/modelreport"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// Host is everything the poller does to the machine: git worktrees and agent
// processes. The real one shells out to git and execs the configured argv;
// tests fake it.
type Host interface {
	// CreateWorktree adds a worktree at path on a new branch from base.
	CreateWorktree(ctx context.Context, repoPath, path, branch, base string) error
	// Inspect reads a worktree's state; Exists is false for a missing path.
	Inspect(ctx context.Context, path string) (WorktreeState, error)
	// CheckDirectory is nil when path is a directory here; DirectoryAbsent
	// reads its error.
	CheckDirectory(path string) error
	// RemoveWorktree removes a clean worktree.
	RemoveWorktree(ctx context.Context, path string) error
	// Prompt runs a short command (worker.end's prompt) to completion.
	Prompt(ctx context.Context, argv []string, dir string, env []string) error
	// Occupied names a process (other than the poller) working inside path,
	// or "" when none is seen. Where the host cannot tell (no /proc, or
	// Windows) it returns an error, and worktree.remove refuses on it
	// (hadron-cli#4142, #4166).
	Occupied(ctx context.Context, path string) (string, error)
	// OccupiedForStart is Occupied for worker.start (#3752): the same scan,
	// except the idle shell Orca opens beside a worktree is not an occupant.
	// worktree.remove keeps using Occupied. Where Occupied errors (no /proc, or Windows), this is not the same: on
	// Windows it still reports none, so worker.start keeps working there (hadron-cli#4166).
	OccupiedForStart(ctx context.Context, path string) (string, error)
	// Alive reports whether a process id is still running.
	Alive(pid int) bool
	// ResetWorkspace brings an existing worktree back to a clean base at task
	// start (hadron-cli#2057 C2b): refused when dirty or when HEAD is on no
	// remote branch, rescue refs kept, nothing created or removed. A directory
	// with no Git is left alone (Reset false, no refusal).
	ResetWorkspace(ctx context.Context, path string) (ResetOutcome, error)
	// StopAgents stops every agent process working inside path that this
	// host did not launch itself (hadron-cli#2057 C2a: an agent started from
	// a terminal is not the poller's child), each with its process group:
	// SIGTERM, a grace, then SIGKILL. One entry per agent found; none when
	// no agent works there. An error means the host cannot tell (no /proc,
	// no pidfd — the stop is Linux-only) and nothing was signalled.
	// authorize is asked before EVERY signal (after the agent is pinned and
	// its group pinned): it answers whether the stop is still authorized
	// (the worktree's session binding has not moved on to another session)
	// and, when it is, returns a release that the caller calls right after
	// that one signal — the binding is held unchanged from the check
	// through the signal (hadron-cli#2068) and released before any grace
	// wait. A refusal signals nothing and says so; a nil authorize always
	// allows.
	StopAgents(ctx context.Context, path string, authorize Authorize) ([]AgentStop, error)
}

// AgentStop is one agent process StopAgents handled.
type AgentStop struct {
	PID int
	// Stopped is true only when everything that was signalled is observed
	// gone.
	Stopped bool
	// Detail names the process (its pid and its program's name) and what happened to it. It is REPORTED to the server, so it holds
	// no path, no argument and no command line (cli#4809, QAUJ = B).
	Detail string
	// Local is the same result with the process's rendered, redacted, bounded command line (#1474), for this host's own log and
	// terminal only. It is never reported. Empty means Detail.
	Local string
}

// HostText is the text for this host's own log and terminal: Local when there is one, else Detail.
func (s AgentStop) HostText() string {
	if s.Local != "" {
		return s.Local
	}
	return s.Detail
}

// maxProgramName bounds the program name a reported stop detail carries.
const maxProgramName = 32

// isProgramNameChar reports whether r may appear in a reported program name: a letter, a digit, or one of . _ + -.
func isProgramNameChar(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return r == '.' || r == '_' || r == '+' || r == '-'
}

// reportedProgram is the program's name as a reported stop detail may carry it (cli#4809): the executable's base name, and nothing
// else. The input is a base name (WorktreeAgent.Base, which the scan takes from a closed set), so anything that is not one is not
// guessed at: a value holding whitespace or a control character (an argument, a path with a space in it) reads "unnamed", as does a
// value with a character outside letters, digits and . _ + - after its directory part is dropped, or with nothing left. The result is
// at most maxProgramName bytes.
func reportedProgram(base string) string {
	for _, r := range base {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "unnamed"
		}
	}
	base = strings.ReplaceAll(base, "\\", "/")
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if base == "" {
		return "unnamed"
	}
	for _, r := range base {
		if !isProgramNameChar(r) {
			return "unnamed"
		}
	}
	if len(base) > maxProgramName {
		base = base[:maxProgramName]
	}
	return base
}

// WorktreeState is what worktree.create and worktree.remove decide on.
type WorktreeState struct {
	Exists bool
	// IsWorktree is false for a path that exists but is not a git worktree.
	IsWorktree bool
	Branch     string
	// Dirty is uncommitted or untracked changes.
	Dirty bool
	// Upstream is the branch's upstream, empty when it has none.
	Upstream string
	// Ahead counts commits not on the upstream.
	Ahead int
}

// Environment variables a launched agent must never inherit: the host key's
// own channel, and the CLI token channel the host process might carry. The
// agent binds on its holder's own stored token (#1883, option A), and the
// grant is the only launch credential it gets.
// delivery.AgentPIDEnv is the poller's OWN agent pid when it runs inside an
// Orca agent's tree (Rook's §10 P2 on #2167): that pid is an ancestor of
// every agent it launches, so passing it on could let a launched agent end
// the poller's own host agent. An Orca launch sets its own.
// LaunchedWorkerEnvVar and LaunchedServerEnvVar likewise name the poller's own
// agent, never a child (#3785); a relaunch sets the child's.
// The HADRON_ names are the same credentials as this CLI named them before
// v2.0.0 (#4130): an environment that still carries one never passes it on.
var scrubbedEnv = []string{HostKeyEnv, "AMALIT_TOKEN", "AMALIT_LAUNCH_GRANT", "AMALIT_RELAUNCH_GRANT", sessioncred.EnvCredential, sessioncred.EnvSession, sessioncred.EnvHostID, StartSettingsAppliedEnvVar, delivery.AgentPIDEnv, modelreport.RecordTranscriptEnv,
	LaunchedWorkerEnvVar, LaunchedServerEnvVar, LaunchFamilyEnvVar, "HADRON_HOST_KEY", "HADRON_TOKEN", "HADRON_LAUNCH_GRANT",
	"HADRON_START_SETTINGS_APPLIED", "HADRON_AGENT_PID", "HADRON_RECORD_TRANSCRIPT", "HADRON_LAUNCHED_WORKER", "HADRON_LAUNCHED_SERVER", "HADRON_LAUNCH_FAMILY"}

// agentEnv builds a launched agent's environment from the poller's: every
// variable but the scrubbed ones and any whose value carries the host key,
// plus the given additions.
func agentEnv(parent []string, hostKey string, add ...string) []string {
	return agentEnvKeys(parent, []string{hostKey}, add...)
}

// agentEnvKeys is agentEnv for a process that holds several host keys (hadron-cli#3237: one poller per stored
// credential, in one process): a value carrying ANY of them is dropped, not only the poller's own.
func agentEnvKeys(parent []string, hostKeys []string, add ...string) []string {
	out := make([]string, 0, len(parent)+len(add))
next:
	for _, kv := range parent {
		name, value, _ := strings.Cut(kv, "=")
		if isScrubbed(name) {
			continue
		}
		for _, k := range hostKeys {
			if k != "" && strings.Contains(value, k) {
				continue next
			}
		}
		out = append(out, kv)
	}
	return append(out, add...)
}

// Agent is a launched agent process. Every worker launches through Orca
// (cli#2914); OrcaAgent is the one implementation.
type Agent interface {
	// Done is closed when the process exits.
	Done() <-chan struct{}
	// ExitDetail describes how it exited, once Done is closed.
	ExitDetail() string
	// PID is its process id (0 when unknown).
	PID() int
	// Terminate stops the agent and everything it started — the Orca
	// terminal's whole per-terminal scope — and reports whether the stop is
	// CONFIRMED: the pinned process observed gone, not only the terminal
	// closed. stopped=false means it could not be confirmed, and the caller
	// must then keep every record of the agent, or the
	// one-agent-per-worktree guard loses a process it knows is running
	// (#1474).
	Terminate() (stopped bool, detail string)
}

// ScrubbedEnv is parent without the credential variables and any variable
// whose value carries hostKey: the environment for a child that must not see
// the host's credentials (the Orca CLI a status read runs).
func ScrubbedEnv(parent []string, hostKey string) []string { return agentEnv(parent, hostKey) }

func isScrubbed(name string) bool {
	for _, s := range scrubbedEnv {
		if name == s {
			return true
		}
	}
	return false
}

// Authorize is the host's check before one signal: ok means the stop is still
// authorized, and release must then be called right after the action, the one
// signal syscall it authorized. Not ok means nothing is signalled. The
// poller's implementation holds the worktree's session-binding lock between
// the check and the release.
type Authorize func() (release func(), ok bool)

// allow is the Authorize that always permits and holds nothing.
func allow() (func(), bool) { return func() {}, true }
