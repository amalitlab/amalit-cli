//go:build linux

package hostpoller

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// cli#4806 items 1 to 4: pins for the reporting sites #4801 made path-free. No production text changes with them.

// censusOutcomes4806 are the four answers the strict census can give, each with the typed code its reported sentence carries and the
// text only the host's own log may hold. The error's text carries a path on purpose.
var censusOutcomes4806 = []struct {
	name   string
	census func() *censusStub
	code   string
	err    string // the probe's error text, which only the local text may carry ("" when there is none)
}{
	{"proved empty", func() *censusStub { return &censusStub{obs: provenEmpty()} }, "", ""},
	{"an agent found", func() *censusStub { return &censusStub{obs: hostrelaunch.Observation{Proven: true, PIDs: []int{4242}}} }, "agent_found", ""},
	{"not proven", func() *censusStub { return &censusStub{obs: hostrelaunch.Observation{PIDs: []int{}}} }, "census_unproven", ""},
	{"the probe failed", func() *censusStub {
		return &censusStub{err: errors.New("open /srv/secret/tree/cwd: permission denied")}
	}, "census_unavailable", "permission denied"},
}

// leaksOf4806 are the strings a reported text must not hold: every directory the census actually received, the error's text, and the
// prefixes a path starts with.
func leaksOf4806(asked []string, errText string) []string {
	leaks := append([]string{"/home/", "/proc/", "/srv/", "/tmp/"}, asked...)
	if errText != "" {
		leaks = append(leaks, errText, "/srv/secret/tree")
	}
	return leaks
}

// Item 1: the sweep's agentless end reports through proof.Detail at three sites (agentlessPresent, agentlessCensusUnproven and the
// APPLIED line). Each outcome runs the sweep and the event's detail holds no directory and no error text, so a site switched to local()
// turns its row red.
func TestAgentlessSweepEventDetailIsPathFree4806(t *testing.T) {
	want := map[string]struct{ outcome, reason string }{
		"proved empty":     {"APPLIED", AgentAbsent},
		"an agent found":   {"SKIPPED", agentlessPresent},
		"not proven":       {"SKIPPED", agentlessCensusUnproven},
		"the probe failed": {"SKIPPED", agentlessCensusUnproven},
	}
	for _, c := range censusOutcomes4806 {
		t.Run(c.name, func(t *testing.T) {
			f := newAgentlessFixture(t, stoppedRow("still-open"))
			f.census = c.census()
			f.p.relaunch.Probe = f.census.probe
			events := eventsOf2816(f.loopFixture2060, "agentless-end")
			f.sweep(t)
			if len(*events) != 1 {
				t.Fatalf("agentless-end events = %+v, want one", *events)
			}
			e := (*events)[0]
			if w := want[c.name]; e.Outcome != w.outcome || e.Reason != w.reason {
				t.Fatalf("event = %s/%s, want %s/%s", e.Outcome, e.Reason, w.outcome, w.reason)
			}
			if !strings.Contains(e.Detail, "census") {
				t.Errorf("the census result is in the detail: %q", e.Detail)
			}
			if len(f.census.asked) == 0 {
				t.Fatal("the census was never asked, so the leak check below checks nothing")
			}
			for _, leak := range leaksOf4806(f.census.asked, c.err) {
				if strings.Contains(e.Detail, leak) {
					t.Errorf("the event's detail %q must not carry %q", e.Detail, leak)
				}
			}
		})
	}
}

// Item 3: the agentless end's event carries proof.Detail, the path-free text, and not the host-only text. It keeps no directory
// locally either: the host's own log line for an agentless end is the same event, so the directory appears only on the worker.end
// path's agent-absent log (pinned below). This test pins the decision.
func TestAgentlessEndEventKeepsNoDirectoryEither4806(t *testing.T) {
	f := newAgentlessFixture(t, stoppedRow("still-open"))
	events := eventsOf2816(f.loopFixture2060, "agentless-end")
	f.sweep(t)
	if len(*events) != 1 {
		t.Fatalf("events = %+v", *events)
	}
	proof := f.p.proveAgentAbsent(t.Context(), f.census.probe, []string{f.census.asked[0]})
	if (*events)[0].Detail == proof.local() || strings.Contains((*events)[0].Detail, f.census.asked[0]) {
		t.Errorf("the event carries %q; it must be the path-free detail, never the local text %q", (*events)[0].Detail, proof.local())
	}
}

// Item 2: local() over the four census outcomes. The detail is path-free and carries its typed code; the local text keeps the
// directory the census received (and the probe's error), so it is host-only by content, not by name; and nothing reported holds a
// directory the stub actually received.
func TestLocalTextOverTheCensusOutcomes4806(t *testing.T) {
	for _, c := range censusOutcomes4806 {
		t.Run(c.name, func(t *testing.T) {
			census := c.census()
			p := &Poller{}
			dirs := []string{"/home/w/tree-one", "/home/w/tree-two"}
			proof := p.proveAgentAbsent(t.Context(), census.probe, dirs)
			if c.code != "" && !strings.Contains(proof.Detail, "("+c.code) {
				t.Errorf("detail %q names no typed code %q", proof.Detail, c.code)
			}
			for _, leak := range leaksOf4806(census.asked, c.err) {
				if strings.Contains(proof.Detail, leak) {
					t.Errorf("detail %q must not carry %q", proof.Detail, leak)
				}
			}
			if len(census.asked) == 0 {
				t.Fatal("the census was never asked")
			}
			if !strings.Contains(proof.local(), census.asked[len(census.asked)-1]) {
				t.Errorf("local %q must keep the directory the census was asked about (%q)", proof.local(), census.asked[len(census.asked)-1])
			}
			if c.err != "" && !strings.Contains(proof.local(), c.err) {
				t.Errorf("local %q must keep the probe's error %q", proof.local(), c.err)
			}
			if proof.local() == proof.Detail {
				t.Errorf("local and detail are the same text %q: the host-only text is not distinct", proof.Detail)
			}
		})
	}
}

// Item 2: the worker.end path logs the host-only text under agent-absent and agent-absent-unproven, and reports the path-free one.
func TestWorkerEndLogsLocalAndReportsDetail4806(t *testing.T) {
	for _, c := range censusOutcomes4806 {
		t.Run(c.name, func(t *testing.T) {
			p, srv, _ := agentlessEndPoller(t, c.census())
			var logged []Event
			p.emit = func(e Event) { logged = append(logged, e) }
			step(t, p)
			r := only(t, srv)
			dir := p.startCfg.WorktreePath("repo/iris")
			kind := "agent-absent-unproven"
			if c.code == "" {
				kind = "agent-absent"
			}
			var seen *Event
			for i := range logged {
				if logged[i].Kind == kind {
					seen = &logged[i]
				}
			}
			if seen == nil {
				t.Fatalf("no %q log line among %+v", kind, logged)
			}
			if !strings.Contains(seen.Detail, dir) {
				t.Errorf("the host's own %q line %q keeps the directory %q", kind, seen.Detail, dir)
			}
			if strings.Contains(r.reason, dir) {
				t.Errorf("the reported reason %q carries the directory", r.reason)
			}
		})
	}
}

// Item 4: the four errText call sites of stopAgentGroupWith each report the errno's words, never the error's own text (a PathError
// names a path), and a non-errno error reads "an error".
func TestStopAgentGroupErrorsAreErrnoWordsNeverAPath4806(t *testing.T) {
	const secret = "/srv/secret/tree/x"
	pathErr := func(e error) error { return &os.PathError{Op: "open", Path: secret, Err: e} }
	check := func(t *testing.T, s AgentStop, wantPart, wantErr string) {
		t.Helper()
		if s.Stopped {
			t.Fatalf("stop = %+v: a failed one is never reported stopped", s)
		}
		if !strings.Contains(s.Detail, wantPart) || !strings.Contains(s.Detail, wantErr) {
			t.Errorf("detail %q must hold %q and %q", s.Detail, wantPart, wantErr)
		}
		for _, leak := range []string{secret, "/srv/", "open "} {
			if strings.Contains(s.Detail, leak) {
				t.Errorf("detail %q must not carry %q", s.Detail, leak)
			}
		}
	}
	root := t.TempDir()
	c := spawnAgent(t, root, "#!/bin/sh\nwhile :; do sleep 1; done\n")
	a := WorktreeAgent{PID: c.Process.Pid, Display: "claude", StartTicks: startTicksOf4806(t, c.Process.Pid)}

	t.Run("the boot clock cannot be read", func(t *testing.T) {
		orig := stopBootClock
		t.Cleanup(func() { stopBootClock = orig })
		stopBootClock = func() (time.Duration, error) { return 0, pathErr(syscall.EIO) }
		check(t, stopAgentGroupWith(a, root, time.Second, nil, func(int) (ProcessHandle, error) { return nil, syscall.ESRCH }), "was not touched", syscall.EIO.Error())
		stopBootClock = func() (time.Duration, error) { return 0, errors.New("clock at /srv/secret/tree/x") }
		check(t, stopAgentGroupWith(a, root, time.Second, nil, func(int) (ProcessHandle, error) { return nil, syscall.ESRCH }), "was not touched", "an error")
	})
	t.Run("the process cannot be pinned", func(t *testing.T) {
		deny := func(int) (ProcessHandle, error) { return nil, pathErr(syscall.EPERM) }
		check(t, stopAgentGroupWith(a, root, time.Second, nil, deny), "could not be pinned", syscall.EPERM.Error())
	})
	t.Run("SIGTERM fails", func(t *testing.T) {
		h := sigHandle4806{id: ProcessIdentity{PID: a.PID, StartTime: itoa4806(a.StartTicks)}, term: pathErr(syscall.EPERM)}
		check(t, stopAgentGroupWith(a, root, 50*time.Millisecond, nil, func(int) (ProcessHandle, error) { return h, nil }), "could not be stopped", syscall.EPERM.Error())
	})
	t.Run("SIGKILL fails", func(t *testing.T) {
		h := sigHandle4806{id: ProcessIdentity{PID: a.PID, StartTime: itoa4806(a.StartTicks)}, kill: pathErr(syscall.EPERM)}
		check(t, stopAgentGroupWith(a, root, 50*time.Millisecond, nil, func(int) (ProcessHandle, error) { return h, nil }), "SIGKILL failed", syscall.EPERM.Error())
	})
}

// sigHandle4806 answers each signal with its own error: term for SIGTERM, kill for SIGKILL; the liveness probe (signal 0) says alive.
type sigHandle4806 struct {
	id         ProcessIdentity
	term, kill error
}

func (h sigHandle4806) Identity() ProcessIdentity { return h.id }
func (h sigHandle4806) SignalWithin(sig syscall.Signal, _ time.Duration, _ time.Duration, _ func() (time.Duration, error)) (time.Duration, error) {
	switch sig {
	case syscall.SIGTERM:
		return 0, h.term
	case syscall.SIGKILL:
		return 0, h.kill
	}
	return 0, nil
}
func (h sigHandle4806) Close() {}

func startTicksOf4806(t *testing.T, pid int) int64 {
	t.Helper()
	_, start, ok := statOf(pid)
	if !ok {
		t.Fatalf("no stat for pid %d", pid)
	}
	return start
}

func itoa4806(n int64) string { return strconv.FormatInt(n, 10) }
