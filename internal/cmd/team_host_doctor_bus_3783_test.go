//go:build linux

package cmd

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// pollerWithoutBus3783 starts a process whose command line is a host poller's
// and whose environment names no user bus.
func pollerWithoutBus3783(t *testing.T) int {
	t.Helper()
	c := &exec.Cmd{Path: "/bin/sh", Args: []string{"hadron", "-c", "read x", "team", "host", "run"}, Env: []string{"PATH=/bin:/usr/bin"}}
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = c.Wait() })
	return c.Process.Pid
}

func facts3783(t *testing.T, out string) map[string]map[string]any {
	t.Helper()
	facts := map[string]map[string]any{}
	for _, raw := range doctorJSON3236(t, out)["facts"].([]any) {
		f := raw.(map[string]any)
		facts[f["fact"].(string)] = f
	}
	return facts
}

// Run from a shell that has a user bus, doctor still judges the poller's own
// environment: the m1-qa poller was a system unit with none.
func TestDoctorFlagsAPollerWithNoUserBus3783(t *testing.T) {
	h := newDoctorHost3236(t, true, "claude", "codex")
	writeSystemctl3236(t, h.bin, "#!/bin/sh\nif [ -z \"$XDG_RUNTIME_DIR$DBUS_SESSION_BUS_ADDRESS\" ]; then echo 'Failed to connect to bus: No medium found' >&2; exit 1; fi\necho 'orca-daemon-one.scope loaded active running Orca'\n")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if err := os.Unsetenv("DBUS_SESSION_BUS_ADDRESS"); err != nil {
		t.Fatal(err)
	}
	// This one reads a real process from the real /proc.
	team.DoctorProcRoot = "/proc"
	pid := pollerWithoutBus3783(t)

	out, code, _ := doctor3236(t, nil, "--json")
	if code != exitcode.Conflict {
		t.Fatalf("exit %d, want 5\n%s", code, out)
	}
	facts := facts3783(t, out)
	bus := facts["user bus"]
	reason, _ := bus["reason"].(string)
	fix, _ := bus["fix"].(string)
	if bus["status"] != "MISSING" || !strings.Contains(reason, strconv.Itoa(pid)) || !strings.Contains(fix, "XDG_RUNTIME_DIR") {
		t.Fatalf("user bus fact = %v", bus)
	}
	if facts["orca daemon scope"] == nil {
		t.Fatalf("no daemon scope fact\n%s", out)
	}
}

func TestDoctorRequiresExactlyOneDaemonScope3783(t *testing.T) {
	one := "orca-daemon-one.scope loaded active running Orca"
	for name, tc := range map[string]struct{ script, status string }{
		"one":  {"#!/bin/sh\necho '" + one + "'\n", "FOUND"},
		"none": {"#!/bin/sh\n", "MISSING"},
		"two":  {"#!/bin/sh\necho '" + one + "'\necho '" + one + "'\n", "MISSING"},
		"fail": {"#!/bin/sh\necho 'Access denied' >&2; exit 1\n", "MISSING"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDoctorHost3236(t, true, "claude", "codex")
			writeSystemctl3236(t, h.bin, tc.script)
			t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
			out, code, _ := doctor3236(t, nil, "--json")
			scope := facts3783(t, out)["orca daemon scope"]
			if scope["status"] != tc.status || (code == 0) != (tc.status == "FOUND") {
				t.Fatalf("exit %d, scope = %v", code, scope)
			}
			// A listing that failed for another reason does not show the bus works.
			wantBus := "FOUND"
			if name == "fail" {
				wantBus = "UNKNOWN"
			}
			if bus := facts3783(t, out)["user bus"]; bus["status"] != wantBus {
				t.Fatalf("user bus = %v, want %s", bus, wantBus)
			}
		})
	}
}

// A doctor test judges its fixture, never the pollers of the machine it runs on.
func TestDoctorTestsDoNotReadThisMachinesPollers3783(t *testing.T) {
	h := newDoctorHost3236(t, true, "claude", "codex")
	writeSystemctl3236(t, h.bin, "#!/bin/sh\nif [ -z \"$XDG_RUNTIME_DIR$DBUS_SESSION_BUS_ADDRESS\" ]; then echo 'Failed to connect to bus: No medium found' >&2; exit 1; fi\necho 'orca-daemon-one.scope loaded active running Orca'\n")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	pollerWithoutBus3783(t)

	if out, code, _ := doctor3236(t, nil, "--json"); code != 0 {
		t.Fatalf("exit %d: the fixture read a process of this machine\n%s", code, out)
	}
}

// With no Orca the two facts are UNKNOWN and the exit stays Orca's own 10.
func TestDoctorWithoutOrcaDoesNotJudgeTheRelaunchFacts3783(t *testing.T) {
	newDoctorHost3236(t, false, "claude")
	out, code, _ := doctor3236(t, nil, "--json")
	if code != exitcode.OrcaUnreachable {
		t.Fatalf("exit %d, want 10\n%s", code, out)
	}
	for _, name := range []string{"user bus", "orca daemon scope"} {
		if f := facts3783(t, out)[name]; f["status"] != "UNKNOWN" {
			t.Errorf("%s = %v", name, f)
		}
	}
}
