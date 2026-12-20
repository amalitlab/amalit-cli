//go:build !windows

package team

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// clearSupported: the clear path runs where a helper can detach.
const clearSupported = true

// helperEnvAllow is what the detached helper inherits, and nothing else: it talks to Orca's CLI and reads local
// files, so no token, key or agent variable of this agent's environment reaches it. ORCA_* is for the Orca CLI's
// own discovery of its running app.
var helperEnvExact = map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "TMPDIR": true, "LANG": true, GitDirEnv: true}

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
func spawnClearHelper(_ context.Context, _ clearRequest) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "team", "session", "reset-context", "--clear-helper") // #nosec G204 -- this binary, fixed arguments
	cmd.Env = helperEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
