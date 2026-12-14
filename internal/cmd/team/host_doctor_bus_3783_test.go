//go:build linux

package team

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/output"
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

// Run from a shell that has a user bus, doctor still judges the poller's own
// environment: the m1-qa poller was a system unit with none.
func TestDoctorFlagsAPollerWithNoUserBus3783(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ -z \"$XDG_RUNTIME_DIR$DBUS_SESSION_BUS_ADDRESS\" ]; then echo 'Failed to connect to bus: No medium found' >&2; exit 1; fi\necho 'orca-daemon-one.scope loaded active running Orca'\n"
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	pid := pollerWithoutBus3783(t)

	streams, out, _ := output.Test()
	c := newCmdTeamHostDoctor(&cmdutil.Factory{IOStreams: streams, JSON: true})
	c.SilenceErrors, c.SilenceUsage = true, true
	c.SetArgs([]string{})
	if err := c.Execute(); err == nil {
		t.Fatal("a poller with no user bus must not exit 0")
	}
	var d doctorDTO
	if err := json.Unmarshal(out.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	facts := map[string]doctorFact{}
	for _, f := range d.Facts {
		facts[f.Fact] = f
	}
	bus := facts["user bus"]
	if bus.Status != "MISSING" || bus.Reason == nil || !strings.Contains(*bus.Reason, strconv.Itoa(pid)) || bus.Fix == nil || !strings.Contains(*bus.Fix, "XDG_RUNTIME_DIR") {
		t.Fatalf("user bus fact = %+v", bus)
	}
	if _, ok := facts["orca daemon scope"]; !ok {
		t.Fatalf("no daemon scope fact: %+v", d.Facts)
	}
}
