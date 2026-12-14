package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3804: host move refuses a poller that runs from the platform. A process
// scan that failed shows none, and must refuse before any write.
func TestHostMoveRefusesWhenTheProcessScanFails3804(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	source.registered(t, "orca1")
	// The real scan, not seamMove's fake, over a process root that is a file.
	scan := hostMovePlatformPollers
	procs := seamMove(t, source.tree, stepIdle)
	hostMovePlatformPollers = scan
	root, was := filepath.Join(t.TempDir(), "proc"), DoctorProcRoot
	if err := os.WriteFile(root, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	DoctorProcRoot = root
	t.Cleanup(func() { DoctorProcRoot = was })

	_, err := runMove(t, srv.URL, "--config", source.config, "--to", "m1", "--yes")
	if err == nil || exitcode.FromError(err) != exitcode.Error || !strings.Contains(err.Error(), "running host pollers could not be looked for") {
		t.Fatalf("exit %d err %v", exitcode.FromError(err), err)
	}
	if len(platform.writes()) != 0 || len(procs.stopped) != 0 {
		t.Fatalf("wrote %v, stopped %v", platform.writes(), procs.stopped)
	}
}
