//go:build linux

package hostpoller

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// missing3783 is a readiness error that names its missing proof, as the
// daemon probe does.
type missing3783 struct{ condition string }

func (e missing3783) Error() string             { return "proof unavailable" }
func (e missing3783) RelaunchCondition() string { return e.condition }

func unprovenLines3783(f *loopFixture2060) *[]string {
	lines := &[]string{}
	f.p.emit = func(e Event) {
		if strings.HasPrefix(e.Detail, "RELAUNCH_UNPROVEN") {
			*lines = append(*lines, e.WorkerID+" "+e.Detail)
		}
	}
	return lines
}

func passes3783(t *testing.T, f *loopFixture2060, n int) {
	t.Helper()
	for range n {
		if err := f.p.Step(context.Background()); err != nil {
			t.Fatal(err)
		}
		f.p.Wait()
	}
}

func wantLines3783(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("unproven lines = %q, want %q", got, want)
	}
}

func TestMissingDaemonProofIsNamedOnceAndAgainOnlyWhenItChanges3783(t *testing.T) {
	f := newLoopFixture2060(t)
	var ready error = missing3783{"RELAUNCH_UNPROVEN_USER_BUS"}
	f.p.relaunch.Ready = func(context.Context) error { return ready }
	lines := unprovenLines3783(f)
	passes3783(t, f, 3)
	wantLines3783(t, *lines, " RELAUNCH_UNPROVEN_USER_BUS")
	ready = missing3783{"RELAUNCH_UNPROVEN_DAEMON_SCOPE"}
	passes3783(t, f, 2)
	wantLines3783(t, *lines, " RELAUNCH_UNPROVEN_USER_BUS", " RELAUNCH_UNPROVEN_DAEMON_SCOPE")
	// Recovery ends the episode: the same outage later is announced again.
	ready = nil
	passes3783(t, f, 1)
	ready = missing3783{"RELAUNCH_UNPROVEN_DAEMON_SCOPE"}
	passes3783(t, f, 2)
	wantLines3783(t, *lines, " RELAUNCH_UNPROVEN_USER_BUS", " RELAUNCH_UNPROVEN_DAEMON_SCOPE", " RELAUNCH_UNPROVEN_DAEMON_SCOPE")
}

func TestUnusableBindingIsNamedOncePerWorker3783(t *testing.T) {
	f := newLoopFixture2060(t)
	usable := false
	bound := f.p.relaunch.Binding
	f.p.relaunch.Binding = func(target hostrelaunch.Target) (hostrelaunch.Binding, error) {
		b, err := bound(target)
		b.Usable = usable
		return b, err
	}
	lines := unprovenLines3783(f)
	passes3783(t, f, 3)
	wantLines3783(t, *lines, "id-iris RELAUNCH_UNPROVEN_BINDING")
	usable = true
	passes3783(t, f, 1)
	usable = false
	passes3783(t, f, 2)
	wantLines3783(t, *lines, "id-iris RELAUNCH_UNPROVEN_BINDING", "id-iris RELAUNCH_UNPROVEN_BINDING")
}

func TestUnprovenProcessCensusAndWorktreeAreNamed3783(t *testing.T) {
	f := newLoopFixture2060(t)
	f.p.relaunch.Probe = func(context.Context, hostrelaunch.Target) (hostrelaunch.Observation, error) {
		return hostrelaunch.Observation{}, nil
	}
	lines := unprovenLines3783(f)
	passes3783(t, f, 3)
	wantLines3783(t, *lines, "id-iris RELAUNCH_UNPROVEN_PROCESS")

	f.source.snapshot.Workers[0].Worktrees = []string{"repo/iris", "repo/unknown"} // not exactly one tree: a resolution failure, not a mismatch (cli#4425)
	passes3783(t, f, 2)
	wantLines3783(t, *lines, "id-iris RELAUNCH_UNPROVEN_PROCESS", "id-iris RELAUNCH_UNPROVEN_WORKTREE")
}

func TestFailedHostReadIsNamedOnce3783(t *testing.T) {
	f := newLoopFixture2060(t)
	f.source.err = errors.New("source unavailable")
	lines := unprovenLines3783(f)
	passes3783(t, f, 3)
	wantLines3783(t, *lines, " RELAUNCH_UNPROVEN_HOST_READ")
}

// A host-wide outage ends every worker's episode: after it each is named anew.
func TestAHostOutageReopensEveryWorkersEpisode3783(t *testing.T) {
	p := &Poller{}
	if !p.sayUnproven("w", "s", hostrelaunch.UnprovenBinding) || p.sayUnproven("w", "s", hostrelaunch.UnprovenBinding) {
		t.Fatal("a worker's proof is said once")
	}
	p.logHostUnproven(hostrelaunch.UnprovenUserBus)
	if !p.sayUnproven("w", "s", hostrelaunch.UnprovenBinding) {
		t.Fatal("after a host outage the worker's missing proof is news")
	}
}
