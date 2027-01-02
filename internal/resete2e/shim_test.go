package resete2e

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var errFake = errors.New("fake")

type fakeEnv struct {
	evidence map[string]Evidence
	runErr   map[string]error
	target   Target
	started  int
	cleaned  int
	// startedCases lists the cases Start was called for; onReset runs inside Reset (a run's own side effects).
	startedCases []string
	onReset      func()
}

func (f *fakeEnv) Target() Target {
	if f.target.Worker != "" {
		return f.target
	}
	return Target{Worker: "e2e-disposable-t1", App: "hrn:app:example.com:e2e-test", TestApp: "hrn:app:example.com:e2e-test", Worktree: "/tmp/reset-e2e/wt", ScratchRoot: "/tmp/reset-e2e"}
}
func (f *fakeEnv) Start(c Case, _ Shape, _ Tool) error {
	f.started++
	f.startedCases = append(f.startedCases, c.ID)
	return nil
}
func (f *fakeEnv) Reset(c Case) (Evidence, error) {
	if f.onReset != nil {
		f.onReset()
	}
	if err := f.runErr[c.ID]; err != nil {
		return Evidence{}, err
	}
	return f.evidence[c.ID], nil
}
func (f *fakeEnv) Cleanup() { f.cleaned++ }

// The fault runner stands between the CLI and orca: it drops, delays or refuses a call by plan, and passes every other call
// through to the real orca.

func realOrca(calls *[][]string) func([]string) (int, string, string) {
	return func(argv []string) (int, string, string) {
		*calls = append(*calls, argv)
		return 0, "real-out", ""
	}
}

func TestAnUnplannedCallGoesThroughUnchanged(t *testing.T) {
	var calls [][]string
	s := &Shim{Plan: Plan{}, Real: realOrca(&calls), Sleep: func(time.Duration) {}}
	code, out, _ := s.Handle([]string{"terminal", "list"})
	if code != 0 || out != "real-out" || len(calls) != 1 {
		t.Fatalf("code %d out %q calls %d", code, out, len(calls))
	}
}

func TestDropRunsTheCallAndLosesTheReply(t *testing.T) {
	var calls [][]string
	s := &Shim{Plan: Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultDrop}}}, Real: realOrca(&calls), Sleep: func(time.Duration) {}}
	code, out, errOut := s.Handle([]string{"terminal", "send", "--text", "/clear"})
	if len(calls) != 1 {
		t.Fatal("a dropped reply still reached orca: the clear ran, only its answer is lost")
	}
	if code == 0 || out != "" || !strings.Contains(errOut, "dropped") {
		t.Fatalf("code %d out %q err %q", code, out, errOut)
	}
}

func TestRefuseNeverReachesOrca(t *testing.T) {
	var calls [][]string
	s := &Shim{Plan: Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultRefuse}}}, Real: realOrca(&calls), Sleep: func(time.Duration) {}}
	code, _, _ := s.Handle([]string{"terminal", "send", "--text", "/clear"})
	if len(calls) != 0 || code == 0 {
		t.Fatalf("code %d calls %d", code, len(calls))
	}
}

func TestDelayWaitsThenPassesThrough(t *testing.T) {
	var calls [][]string
	var slept time.Duration
	s := &Shim{Plan: Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultDelay, Delay: 7 * time.Second}}}, Real: realOrca(&calls), Sleep: func(d time.Duration) { slept += d }}
	code, out, _ := s.Handle([]string{"terminal", "send"})
	if slept != 7*time.Second || code != 0 || out != "real-out" || len(calls) != 1 {
		t.Fatalf("slept %v code %d calls %d", slept, code, len(calls))
	}
}

func TestARuleFiresForItsNthMatchOnly(t *testing.T) {
	var calls [][]string
	s := &Shim{Plan: Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultRefuse, Nth: 2}}}, Real: realOrca(&calls), Sleep: func(time.Duration) {}}
	first, _, _ := s.Handle([]string{"terminal", "send"})
	second, _, _ := s.Handle([]string{"terminal", "send"})
	third, _, _ := s.Handle([]string{"terminal", "send"})
	if first != 0 || second == 0 || third != 0 {
		t.Fatalf("codes %d %d %d", first, second, third)
	}
}

func TestAMatchIsAPrefixOfTheArgumentsNeverAFragmentOfTheText(t *testing.T) {
	var calls [][]string
	s := &Shim{Plan: Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultRefuse}}}, Real: realOrca(&calls), Sleep: func(time.Duration) {}}
	if code, _, _ := s.Handle([]string{"terminal", "read", "terminal", "send"}); code != 0 {
		t.Fatal("a rule matched the middle of the arguments")
	}
}

func TestThePlanRoundTripsThroughTheEnvironment(t *testing.T) {
	p := Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultDelay, Delay: 3 * time.Second, Nth: 1}}}
	env, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodePlan(env)
	if err != nil || len(got.Rules) != 1 || got.Rules[0].Delay != 3*time.Second || got.Rules[0].Fault != FaultDelay {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := DecodePlan(`{"rules":[{"match":["x"],"fault":"explode"}]}`); err == nil {
		t.Fatal("an unknown fault was accepted")
	}
	if _, err := DecodePlan(`{"rules":[{"match":[],"fault":"drop"}]}`); err == nil {
		t.Fatal("a rule matching everything was accepted")
	}
}

func TestTheShimLogsCallsWithoutArgumentText(t *testing.T) {
	var calls [][]string
	s := &Shim{Plan: Plan{Rules: []Rule{{Match: []string{"terminal", "send"}, Fault: FaultDrop}}}, Real: realOrca(&calls), Sleep: func(time.Duration) {}}
	s.Handle([]string{"terminal", "send", "--text", "my private draft"})
	for _, l := range s.Log {
		if strings.Contains(l.String(), "private") {
			t.Fatalf("the log carries argument text: %s", l)
		}
	}
	if len(s.Log) != 1 || s.Log[0].Verb != "terminal send" || s.Log[0].Fault != FaultDrop {
		t.Fatalf("%+v", s.Log)
	}
}
