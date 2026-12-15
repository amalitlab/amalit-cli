package team

// The review findings on `team host move` (hadron-cli#3805, LOCAL and BLIND at
// 13b841b1), each pinned at the command.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

func moveReceipt() string {
	return fmt.Sprintf(`{"version":2,"sourceAssigned":true,"appId":"app1","workerId":"wkr1","sessionId":"s1","from":"orca1","to":"m1","stoppedAt":%q}`, time.Now().UTC().Format(time.RFC3339))
}

// onTarget is a --to host ready to launch: assigned, registered as m1.
func onTarget(t *testing.T, platform *movePlatform) (string, moveMachine, *moveProcs) {
	t.Helper()
	srv := platform.serve(t)
	target := newMoveMachine(t)
	target.registered(t, "m1")
	procs := seamMove(t, target.tree, stepIdle)
	procs.agents = 0
	procs.bindAs = func() { target.bind(t) }
	return srv.URL, target, procs
}

// onSource is a --from host whose worker is idle and can be moved.
func onSource(t *testing.T, platform *movePlatform, screen []string) (string, moveMachine, *moveProcs) {
	t.Helper()
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	return srv.URL, source, seamMove(t, source.tree, screen)
}

// takeoverPlatform is what a source run leaves the target run: both hosts
// assigned, the worker held, the source host reporting.
func takeoverPlatform() *movePlatform {
	return &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true}, live: true, held: true, heldReason: backHoldReason("orca1", "s1")}
}

func movablePlatform() *movePlatform {
	return &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
}

// Two target runs at once launch one agent, not two.
func TestHostMoveTwoTargetRunsLaunchOnce3784(t *testing.T) {
	url, target, procs := onTarget(t, takeoverPlatform())
	args := []string{"--config", target.config, "--receipt", moveReceipt(), "--bind-timeout", "50ms", "--yes"}
	launches := 0
	var second error
	hostMoveLaunch = func(context.Context, *hostpoller.Config, hostpoller.OrcaLaunchSpec) error {
		// The second run arrives while the first is launching: nothing is
		// bound yet and no agent process is visible.
		if launches++; launches == 1 {
			_, second = runMove(t, url, args...)
			procs.bindAs()
		}
		return nil
	}
	if _, err := runMove(t, url, args...); err != nil {
		t.Fatal(err)
	}
	if launches != 1 || exitcode.FromError(second) != exitcode.Conflict {
		t.Fatalf("launched %d times; the second run said %v", launches, second)
	}
}

// A third machine with the same config entry and worktree is not the target.
func TestHostMoveTargetMustBeTheToHost3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"m1": true}}
	url, target, procs := onTarget(t, platform)
	target.registered(t, "m9")
	_, err := runMove(t, url, "--config", target.config, "--receipt", moveReceipt(), "--yes")
	if exitcode.FromError(err) != exitcode.NotFound || len(procs.launched) != 0 || len(platform.writes()) != 0 {
		t.Fatalf("err %v launched %d writes %v", err, len(procs.launched), platform.writes())
	}
}

// An assignment that fails leaves the source assigned, so the same command
// finishes the move.
func TestHostMoveCanBeRunAgainAfterAFailedAssign3784(t *testing.T) {
	platform := movablePlatform()
	platform.failAssigns = 1
	url, source, procs := onSource(t, platform, stepIdle)
	if _, err := runMove(t, url, "--config", source.config, "--yes"); err == nil || len(procs.stopped) != 0 {
		t.Fatalf("the first run: err %v stopped %v", err, procs.stopped)
	}
	if !platform.assigned["orca1"] {
		t.Fatal("the failed run left the worker assigned to neither host")
	}
	if _, err := runMove(t, url, "--config", source.config, "--yes"); err != nil {
		t.Fatalf("the second run: %v (%s)", err, platform.log())
	}
	if !platform.assigned["orca1"] || !platform.assigned["m1"] || !platform.held || len(procs.stopped) != 1 {
		t.Fatalf("assigned %v stopped %v", platform.assigned, procs.stopped)
	}
}

// A busy agent refuses before anything is written.
func TestHostMoveBusyAgentChangesNothing3784(t *testing.T) {
	platform := movablePlatform()
	url, source, procs := onSource(t, platform, stepBusy)
	_, err := runMove(t, url, "--config", source.config, "--idle-timeout", "20ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(platform.writes()) != 0 || len(procs.stopped) != 0 {
		t.Fatalf("err %v writes %v stopped %v", err, platform.writes(), procs.stopped)
	}
}

// A source an older hadron's run unassigned can report no more, so the run is
// refused at once, whatever its agent does, and says how to restore it.
func TestHostMoveRefusesAnUnassignedSource3903(t *testing.T) {
	platform := movablePlatform()
	platform.assigned = map[string]bool{"m1": true}
	platform.held, platform.heldReason = true, "held by `team host move` off host orca1 to host m1 for session s1 (hadron-cli#3826); the source run clears it once the agent is stopped"
	url, source, procs := onSource(t, platform, stepIdle)
	start := time.Now()
	_, err := runMove(t, url, "--config", source.config, "--from-workdir", "repo/iris", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || time.Since(start) > 5*time.Second || len(procs.stopped) != 0 || len(platform.writes()) != 0 || !platform.held {
		t.Fatalf("err %v stopped %v writes %v", err, procs.stopped, platform.writes())
	}
	for _, say := range []string{"leave the leave-alone mark in place", "`hadron team host assign wkr1 --host orca1 --workdir repo/iris --family "} {
		if !strings.Contains(err.Error(), say) {
			t.Errorf("the refusal does not say %q: %v", say, err)
		}
	}
	// Following it finishes the source half, under this version's own mark.
	platform.assigned["orca1"] = true
	if _, err := runMove(t, url, "--config", source.config, "--yes"); err != nil || len(procs.stopped) != 1 {
		t.Fatalf("after the assign: %v (%s)", err, platform.log())
	}
	if platform.heldReason != backHoldReason("orca1", "s1") {
		t.Errorf("no target run would clear the older mark: %q", platform.heldReason)
	}
}

// An older hadron's receipt is refused at once with what to do, not waited on.
func TestHostMoveRefusesAnOldReceipt3903(t *testing.T) {
	platform := takeoverPlatform()
	platform.assigned["orca1"], platform.held, platform.heldReason = false, false, ""
	url, target, procs := onTarget(t, platform)
	old := `{"version":1,"appId":"app1","workerId":"wkr1","sessionId":"s1","from":"orca1","to":"m1","stoppedAt":"2026-12-14T00:00:00Z"}`
	_, err := runMove(t, url, "--config", target.config, "--receipt", old, "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || platform.reports != 0 || len(procs.launched) != 0 || len(platform.writes()) != 0 {
		t.Fatalf("err %v, %d report reads, launched %d", err, platform.reports, len(procs.launched))
	}
	for _, say := range []string{"older hadron", "`hadron team host unassign wkr1 --host m1", "`hadron team host assign wkr1 --host orca1 --workdir '<its-worktree-there>' --family '<its-family>'", "run the source step again"} {
		if !strings.Contains(err.Error(), say) {
			t.Errorf("the refusal does not say %q: %v", say, err)
		}
	}
}

// A target that cannot launch writes no claim.
func TestHostMoveChecksTheLaunchBeforeTheClaim3784(t *testing.T) {
	platform := takeoverPlatform()
	url, target, procs := onTarget(t, platform)
	// --config loads, but the launch cannot be set up: disk_tmp is a file.
	if err := os.WriteFile(filepath.Join(filepath.Dir(target.config), "tmp"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runMove(t, url, "--config", target.config, "--receipt", moveReceipt(), "--yes")
	if exitcode.FromError(err) != exitcode.Usage || len(platform.writes()) != 0 || len(procs.launched) != 0 {
		t.Fatalf("err %v writes %v", err, platform.writes())
	}
}

// A binding with no agent behind it is not a resumed session.
func TestHostMoveBoundWorktreeWithNoAgentIsNotSuccess3784(t *testing.T) {
	url, target, procs := onTarget(t, &movePlatform{source: "SERVER", assigned: map[string]bool{"m1": true}, live: true})
	target.bind(t)
	out, err := runMove(t, url, "--config", target.config, "--receipt", moveReceipt(), "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(procs.launched) != 0 || strings.Contains(out, "sessionId") {
		t.Fatalf("err %v out %s", err, out)
	}
	procs.agents = 1
	if out, err = runMove(t, url, "--config", target.config, "--receipt", moveReceipt(), "--yes"); err != nil || !strings.Contains(out, `"launched": false`) {
		t.Fatalf("with its agent running: err %v out %s", err, out)
	}
}

// The printed next command can be pasted, and help names every exit code.
func TestHostMoveNextCommandAndExitCodes3784(t *testing.T) {
	url, source, _ := onSource(t, movablePlatform(), stepIdle)
	streams, out, _ := output.Test()
	c := newMoveCommandForText(t, streams, url)
	c.SetArgs([]string{moveWorkerURN, "--from", "orca1", "--to", "m1", "--config", source.config, "--yes"})
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--config host.yaml --receipt '{") || strings.Contains(out.String(), "<that") {
		t.Fatalf("out = %s", out.String())
	}
	if !strings.Contains(c.Long, "6 the prompt was declined") {
		t.Fatal("help does not name exit 6")
	}
}

// newMoveCommandForText is the command without --json.
func newMoveCommandForText(t *testing.T, streams *output.IOStreams, server string) *cobra.Command {
	t.Helper()
	t.Setenv("HADRON_TOKEN", "tok")
	t.Setenv("HADRON_CONFIG_DIR", t.TempDir())
	c := newCmdTeamHostMove(&cmdutil.Factory{IOStreams: streams, ServerFlag: server, AppFlag: "hrn:app:example.com:team"})
	c.SetContext(context.Background())
	c.SilenceUsage, c.SilenceErrors = true, true
	return c
}

// A joined host's host.yaml names no key_file (cli#3781). The move takes no
// host key: every request is the signed-in person's, so both runs go through.
func TestHostMoveTakesAHostFileWithNoKeyFile3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true}
	srv := platform.serve(t)
	source, target := newMoveMachine(t), newMoveMachine(t)
	for _, m := range []moveMachine{source, target} {
		raw, err := os.ReadFile(m.config)
		if err != nil {
			t.Fatal(err)
		}
		without := strings.Replace(string(raw), "key_file: key\n", "", 1)
		if without == string(raw) {
			t.Fatal("the fixture no longer names key_file")
		}
		if err := os.WriteFile(m.config, []byte(without), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(filepath.Dir(m.config), "key")); err != nil {
			t.Fatal(err)
		}
	}
	source.bind(t)
	seamMove(t, source.tree, stepIdle)
	receipt := filepath.Join(t.TempDir(), "r.json")
	if _, err := runMove(t, srv.URL, "--config", source.config, "--repo", "owner/repo", "--receipt-out", receipt, "--yes"); err != nil {
		t.Fatalf("source: %v (%s)", err, platform.log())
	}

	platform.ops = nil
	target.registered(t, "m1")
	procs := seamMove(t, target.tree, stepIdle)
	procs.agents = 0
	procs.bindAs = func() { target.bind(t) }
	if _, err := runMove(t, srv.URL, "--config", target.config, "--receipt", receipt, "--yes"); err != nil {
		t.Fatalf("target: %v (%s)", err, platform.log())
	}
	if len(procs.launched) != 1 {
		t.Fatalf("launched = %v", procs.launched)
	}
}
