//go:build !windows

package team

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// clearSupported: the clear path runs where a helper can detach.
const clearSupported = true

// helperEnvAllow is what the detached helper inherits, and nothing else: it talks to Orca's CLI and reads local
// files, so no token, key or agent variable of this agent's environment reaches it. ORCA_* is for the Orca CLI's
// own discovery of its running app.
var helperEnvExact = map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "TMPDIR": true, "LANG": true, GitDirEnv: true,
	// The alert to the host manager (cli#4576) is posted by the helper as the bound worker, from the credential store: it
	// needs to find that store and the server the binding names. None of these is a secret; the token is still not passed.
	"AMALIT_SERVER": true, "AMALIT_CONFIG_DIR": true, "AMALIT_ACCOUNT_LABEL": true}

func helperEnv(environ []string) []string {
	var out []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if k == OrcaTerminalHandleEnv {
			continue // the terminal comes from the request the parent wrote, never from this environment
		}
		if helperEnvExact[k] || strings.HasPrefix(k, "LC_") || strings.HasPrefix(k, "XDG_") || strings.HasPrefix(k, "ORCA_") {
			out = append(out, kv)
		}
	}
	return out
}

// spawnClearHelper re-executes this CLI as the hidden helper, in its own session (it must outlive the agent's turn
// and any signal to the agent's process group), with no input or output and the allowlisted environment. The
// request is already beside the binding; nothing about it is on the command line.
func spawnClearHelper(_ context.Context, _ clearRequest) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(exe, "team", "session", "reset-context", "--clear-helper") // #nosec G204 -- this binary, fixed arguments
	cmd.Env = helperEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	return pid, cmd.Process.Release()
}

// pidAlive: the pid names a running process (a process of another user still exists, so EPERM counts; a zombie does
// not where /proc says so). On macOS, which has no /proc, an unreaped zombie still reads as alive until the age rule:
// helperStands (reset_context_clear.go) calls a helper dead once its request is older than clearHelperDeadline
// (15 minutes), whatever the process table says.
func pidAlive(pid int) bool { return pidAliveIn(pid, "/proc") }

// pidAliveIn is pidAlive with the process table's root named, so a test can stand in for /proc.
func pidAliveIn(pid int, procRoot string) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	// A process that has exited but not been reaped (no init that reaps, as in a container) still answers kill(0):
	// where /proc says it has exited, it is not a running helper.
	if raw, rerr := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat")); rerr == nil { // #nosec G304 -- /proc/<pid>/stat
		if procStateIsDead(procStateOf(string(raw))) {
			return false
		}
	}
	return true
}

// procStartToken is a value that changes when a pid is reused: field 22 of /proc/<pid>/stat on Linux (clock ticks
// since boot), `ps -o lstart=` elsewhere (macOS). An error means the token cannot be read, never "dead".
func procStartToken(pid int) (string, error) {
	return startTokenFrom(pid, "/proc", func(pid int) ([]byte, error) { return psStartCommand(pid).Output() })
}

// psStartCommand is `ps -o lstart= -p <pid>`. lstart is LOCAL time in the locale's format, so the token would change
// with the caller's TZ or LC_ALL and read a live helper as dead (a second helper, the trigger typed twice): the
// command runs with a fixed locale and zone.
func psStartCommand(pid int) *exec.Cmd {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid)) // #nosec G204 -- fixed arguments, a pid
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "TZ=UTC")
	return cmd
}

// startTokenFrom reads the Linux form under procRoot when it exists, and runs ps otherwise.
func startTokenFrom(pid int, procRoot string, ps func(int) ([]byte, error)) (string, error) {
	raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat")) // #nosec G304 -- /proc/<pid>/stat
	if err == nil {
		// The command name (field 2) is parenthesised and may hold spaces and parentheses: fields count from the LAST ")".
		s := string(raw)
		i := strings.LastIndex(s, ")")
		if i < 0 {
			return "", errors.New("unexpected /proc stat format")
		}
		fields := strings.Fields(s[i+1:]) // field 3 onward
		if len(fields) < 20 {
			return "", errors.New("unexpected /proc stat format")
		}
		return "proc:" + fields[19], nil // field 22 is index 19 after fields 1 and 2
	}
	out, perr := ps(pid)
	if perr != nil {
		return "", perr
	}
	tok := strings.TrimSpace(string(out))
	if tok == "" {
		return "", errors.New("ps printed no start time")
	}
	return "ps:" + tok, nil
}

// procStateOf is the process state letter of a /proc/<pid>/stat line (field 3, after the last ")"), 0 when unreadable.
func procStateOf(stat string) byte {
	i := strings.LastIndex(stat, ")")
	if i < 0 {
		return 0
	}
	f := strings.Fields(stat[i+1:])
	if len(f) == 0 || len(f[0]) != 1 {
		return 0
	}
	return f[0][0]
}

// procStateIsDead: the process has exited (Z zombie, X dead; x is the pre-3.14 kernels' dead).
func procStateIsDead(st byte) bool { return st == 'Z' || st == 'X' || st == 'x' }
