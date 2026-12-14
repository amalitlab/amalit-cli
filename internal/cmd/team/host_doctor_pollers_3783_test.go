//go:build linux

package team

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestRunningHostPollersReadsOnlyPollers3783(t *testing.T) {
	proc := t.TempDir()
	write := func(pid int, cmdline, environ string) {
		dir := filepath.Join(proc, strconv.Itoa(pid))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o600); err != nil {
			t.Fatal(err)
		}
		if environ != "" {
			if err := os.WriteFile(filepath.Join(dir, "environ"), []byte(environ), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(2, "/usr/local/bin/hadron\x00--server\x00x\x00team\x00host\x00run\x00", "A=1\x00XDG_RUNTIME_DIR=/r\x00")
	write(3, "hadron\x00team\x00host\x00run\x00", "") // environment unreadable
	write(4, "hadron\x00team\x00host\x00doctor\x00", "A=1\x00")
	write(5, "vim\x00team\x00host\x00run\x00", "A=1\x00")
	write(6, "", "")
	write(os.Getpid(), "hadron\x00team\x00host\x00run\x00", "A=1\x00")

	// 7 has no cmdline to read: that one entry is skipped, the scan still succeeds.
	if err := os.MkdirAll(filepath.Join(proc, "7"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := runningHostPollers(proc)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].PID != 2 || got[1].PID != 3 || got[1].Env != nil ||
		!slices.Equal(got[0].Env, []string{"A=1", "XDG_RUNTIME_DIR=/r"}) {
		t.Fatalf("pollers = %+v", got)
	}
}

// cli#3784: host move refuses on a poller that runs from the platform, told apart by its command line.
func TestRunningHostPollersMarksOneWithNoConfig3784(t *testing.T) {
	proc := t.TempDir()
	for pid, cmdline := range map[int]string{
		2: "hadron\x00team\x00host\x00run\x00",
		3: "hadron\x00team\x00host\x00run\x00--config\x00/h.yaml\x00",
		4: "hadron\x00team\x00host\x00run\x00--config=/h.yaml\x00",
	} {
		dir := filepath.Join(proc, strconv.Itoa(pid))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := map[int]bool{}
	found, err := runningHostPollers(proc)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range found {
		got[p.PID] = p.NoConfig
	}
	if want := map[int]bool{2: true, 3: false, 4: false}; !maps.Equal(got, want) {
		t.Fatalf("NoConfig = %v, want %v", got, want)
	}
}

// The poller's bus variables replace the shell's, including by their absence.
func TestWithBusOfTakesOnlyTheBusFromThePoller3783(t *testing.T) {
	got := withBusOf([]string{"PATH=/bin", "XDG_RUNTIME_DIR=/shell", "DBUS_SESSION_BUS_ADDRESS=shell"}, []string{"HOME=/h", "XDG_RUNTIME_DIR=/poller"})
	if want := []string{"PATH=/bin", "XDG_RUNTIME_DIR=/poller"}; !slices.Equal(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
}
