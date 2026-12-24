package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// cli#2161 (C12): `team session reset-context` (Holger's name, #109658) is the
// shed plus an immediate relaunch: the checkpoint goes under checkpoints:,
// then the claim, then a relaunch stamp beside the binding for the poller,
// then the command ends its own agent (or says to exit).

func runResetContext(t *testing.T, url string, args ...string) (string, error) {
	t.Helper()
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "reset-context", "--server", url}, args...))
	err := root.Execute()
	return out.String(), err
}

type resetContextDTO struct {
	Status   string  `json:"status"`
	Node     *string `json:"node"`
	Claim    string  `json:"claim"`
	Relaunch string  `json:"relaunch"`
	Exit     string  `json:"exit"`
	Reason   *string `json:"reason"`
}

func TestResetContextWritesTheCheckpointThenTheClaimAndNoStamp2161(t *testing.T) {
	bindWorktree(t)
	url, rig := shedServer(t, nil)
	out, err := runResetContext(t, url, "--json")
	if err != nil {
		t.Fatalf("reset-context: %v", err)
	}
	var d resetContextDTO
	if e := json.Unmarshal([]byte(out), &d); e != nil || d.Status != "written" || d.Claim != "written" || d.Node == nil || d.Relaunch != "none" || d.Exit != "clear-pending" {
		t.Fatalf("want written/written/none/clear-pending, got %s (%v)", out, e)
	}
	var in struct {
		Input struct{ Loc string } `json:"input"`
	}
	_ = json.Unmarshal(rig.captured["CreateNode"], &in)
	if !strings.HasPrefix(in.Input.Loc, "checkpoints:") {
		t.Fatalf("the checkpoint goes under checkpoints:, got %q", in.Input.Loc)
	}
	if last := rig.calls[len(rig.calls)-1]; last != "CreateResumeClaim" {
		t.Fatalf("the claim is still the last server call: %v", rig.calls)
	}
	// Nothing exits, so nothing asks a host to relaunch it (hadron-cli#4418).
	if _, err := os.Lstat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(err) {
		t.Fatalf("a reset that ends nothing left a relaunch stamp: %v", err)
	}
}

// A failed checkpoint asks for no relaunch: a fresh agent would have nothing
// to recover from, so no stamp is written and nothing is ended.
func TestResetContextWithoutACheckpointClearsNothing2161(t *testing.T) {
	bindWorktree(t)
	t.Setenv(team.AgentPIDEnv, "")
	url, _ := shedServer(t, map[string]string{"CreateNode": `{"errors":[{"message":"boom"}]}`})
	out, err := runResetContext(t, url, "--json")
	if err != nil {
		t.Fatalf("reset-context: %v", err)
	}
	var d resetContextDTO
	if e := json.Unmarshal([]byte(out), &d); e != nil || d.Status != "failed" || d.Relaunch != "none" || d.Exit != "none" {
		t.Fatalf("want failed/none/none, got %s (%v)", out, e)
	}
	if _, err := os.Lstat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(err) {
		t.Fatalf("a failed checkpoint left a stamp: %v", err)
	}
}

// `shed` keeps its behaviour until C4: no stamp, no exit.
func TestShedStillWritesNoRelaunchStamp2161(t *testing.T) {
	bindWorktree(t)
	url, _ := shedServer(t, nil)
	if _, _, err := runShed(t, url, "--json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(err) {
		t.Fatalf("shed wrote a relaunch stamp: %v", err)
	}
}

// A failed resume claim still clears: recovery does not need the claim (the binding stays, which session recover
// reads), and the clear's trigger names the checkpoint, so nothing is lost.
func TestResetContextWithAFailedClaimStillClearsWithTheCheckpoint2161(t *testing.T) {
	bindWorktree(t)
	url, _ := shedServer(t, map[string]string{"CreateResumeClaim": `{"errors":[{"message":"boom"}]}`})
	out, err := runResetContext(t, url, "--json")
	if err != nil {
		t.Fatalf("reset-context: %v", err)
	}
	var d resetContextDTO
	if e := json.Unmarshal([]byte(out), &d); e != nil || d.Status != "written" || d.Claim != "failed" || d.Exit != "clear-pending" || d.Node == nil {
		t.Fatalf("want written/failed/clear-pending, got %s (%v)", out, e)
	}
	if _, err := os.Lstat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(err) {
		t.Fatalf("no stamp: %v", err)
	}
}
