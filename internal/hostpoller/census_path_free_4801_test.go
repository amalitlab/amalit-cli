package hostpoller

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// cli#4801 item 5: the census sentence of a reason reported to the server names no worktree directory and no home prefix, whatever
// the census answered, on the end path and on the stop path (names and typed codes, never a path, as #4577). The decision is the
// same as before: the reasons differ in their text only.
func TestReportedCensusReasonIsPathFree4801(t *testing.T) {
	cases := map[string]*censusStub{
		"proved empty":       {obs: provenEmpty()},
		"proved, foreign":    {obs: hostrelaunch.Observation{Proven: true, PIDs: []int{}, ForeignUIDSkipped: 2}},
		"an agent found":     {obs: hostrelaunch.Observation{Proven: true, PIDs: []int{4242}}},
		"not proven":         {obs: hostrelaunch.Observation{PIDs: []int{}}},
		"census errored":     {err: errors.New("open /proc/123/cwd: permission denied")},
		"census unavailable": {err: hostrelaunch.ErrCensusUnavailable},
	}
	wantCode := map[string]string{"an agent found": "agent_found", "not proven": "census_unproven", "census errored": "census_unavailable", "census unavailable": "census_unavailable"}
	for name, census := range cases {
		for _, stop := range []bool{false, true} {
			p, srv, _ := agentlessEndPoller(t, census)
			dir := p.startCfg.WorktreePath("repo/iris")
			if stop {
				withStop(p, StopOnEndAlways)
				srv.batches = [][]Operation{{stopOp(IssuedByUser)}}
			}
			step(t, p)
			r := only(t, srv)
			if !strings.Contains(r.reason, "census") {
				t.Errorf("%s (stop=%v): the census result is in the reason: %q", name, stop, r.reason)
			}
			for _, leak := range []string{dir, "/home/", "/proc/", "permission denied"} {
				if strings.Contains(r.reason, leak) {
					t.Errorf("%s (stop=%v): the reported reason %q must not carry %q", name, stop, r.reason, leak)
				}
			}
			if code := wantCode[name]; code != "" && !strings.Contains(r.reason, "("+code) {
				t.Errorf("%s (stop=%v): the reason %q names no typed code %q", name, stop, r.reason, code)
			}
		}
	}
}

// The host's own log keeps the directory (the operator's terminal may); only the report loses it.
func TestCensusProofKeepsTheDirectoryLocally4801(t *testing.T) {
	p := &Poller{}
	probe := func(_ context.Context, _ hostrelaunch.Target) (hostrelaunch.Observation, error) {
		return hostrelaunch.Observation{Proven: true, PIDs: []int{7}}, nil
	}
	proof := p.proveAgentAbsent(context.Background(), probe, []string{"/home/w/tree"})
	if strings.Contains(proof.Detail, "/home/w/tree") || !strings.Contains(proof.local(), "/home/w/tree") {
		t.Errorf("detail %q must be path-free and local %q must keep the directory", proof.Detail, proof.local())
	}
}

// cli#4801 (LOCAL P2): the clause after the census sentence is reported too. A stop that cannot resolve the worktree answers a
// PathError naming its directory; the reported reason says a typed word and the host's own log keeps the error.
func TestReportedStopReasonIsPathFreeWhenTheStopCannotLook4801(t *testing.T) {
	p, srv, host := agentlessEndPoller(t, &censusStub{obs: hostrelaunch.Observation{Proven: true, PIDs: []int{4242}}})
	withStop(p, StopOnEndAlways)
	srv.batches = [][]Operation{{stopOp(IssuedByUser)}}
	dir := p.startCfg.WorktreePath("repo/iris")
	host.stopErr = &os.PathError{Op: "lstat", Path: dir, Err: syscall.ENOENT}
	var logged []string
	p.emit = func(e Event) { logged = append(logged, e.Detail) }
	step(t, p)
	r := only(t, srv)
	if !strings.Contains(r.reason, "could not look for agent processes") || !strings.Contains(r.reason, "(stop_unavailable)") {
		t.Fatalf("the stop's own clause is in the reason with its typed code: %q", r.reason)
	}
	for _, leak := range []string{dir, "no such file"} {
		if strings.Contains(r.reason, leak) {
			t.Errorf("the reported reason %q must not carry %q", r.reason, leak)
		}
	}
	if !strings.Contains(strings.Join(logged, "\n"), dir) {
		t.Errorf("the host's own log keeps the directory and the error: %q", logged)
	}
}

func TestErrTextIsTheErrnoWordsNeverAPath4801(t *testing.T) {
	pe := &os.PathError{Op: "open", Path: "/home/w/tree/x", Err: syscall.EACCES}
	if got := errText(pe); got != syscall.EACCES.Error() || strings.Contains(got, "/home") {
		t.Errorf("errText(PathError) = %q", got)
	}
	if got := errText(errors.New("open /home/w/tree: boom")); got != "an error" {
		t.Errorf("errText(non-errno) = %q", got)
	}
}
