package resete2e

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Fault is what the runner that stands between the CLI and `orca` does to a call.
type Fault string

const (
	FaultDrop   Fault = "drop"   // the call runs and its reply is lost
	FaultDelay  Fault = "delay"  // the call waits, then runs
	FaultRefuse Fault = "refuse" // the call never reaches orca and fails
)

// Rule faults the calls whose arguments start with Match. Nth, when set, faults only that match (1-based); 0 faults every match.
type Rule struct {
	Match []string      `json:"match"`
	Fault Fault         `json:"fault"`
	Delay time.Duration `json:"delay,omitempty"`
	Nth   int           `json:"nth,omitempty"`
}

// Plan is the faults for one run. It travels in an environment variable to the shim `orca`.
type Plan struct {
	Rules []Rule `json:"rules"`
}

// PlanEnv names the environment variable carrying the plan.
const PlanEnv = "RESET_E2E_FAULTS"

// Encode is the value for PlanEnv.
func (p Plan) Encode() (string, error) {
	b, err := json.Marshal(p)
	return string(b), err
}

// DecodePlan reads a plan, refusing an unknown fault and a rule that would match every call.
func DecodePlan(s string) (Plan, error) {
	var p Plan
	if s == "" {
		return p, nil
	}
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return Plan{}, fmt.Errorf("fault plan: %w", err)
	}
	for i, r := range p.Rules {
		if len(r.Match) == 0 {
			return Plan{}, fmt.Errorf("fault plan: rule %d matches every call", i)
		}
		if !slices.Contains([]Fault{FaultDrop, FaultDelay, FaultRefuse}, r.Fault) {
			return Plan{}, fmt.Errorf("fault plan: rule %d has an unknown fault %q", i, r.Fault)
		}
	}
	return p, nil
}

// CallLog is one call the shim saw: its verb (the first two arguments) and the fault it applied, never the arguments' text.
type CallLog struct {
	Verb  string
	Fault Fault
}

func (c CallLog) String() string { return strings.TrimSpace(c.Verb + " " + string(c.Fault)) }

// Shim is the runner that stands between the CLI and orca: dropping, delaying or refusing a call by plan, and passing every
// other call through. No fault is ever injected into a real worker's terminal: the plan is built for a disposable target.
type Shim struct {
	Plan  Plan
	Real  func(argv []string) (code int, stdout, stderr string)
	Sleep func(time.Duration)
	Log   []CallLog
	// Count returns how many calls matched rule i so far, this one included. The default counts in this process; RunShim
	// counts in a file, because every `orca` call is a process of its own and "the Nth call" must span them.
	Count func(i int) int

	seen map[int]int
}

func hasPrefix(argv, prefix []string) bool {
	return len(argv) >= len(prefix) && slices.Equal(argv[:len(prefix)], prefix)
}

// Handle runs one call.
func (s *Shim) Handle(argv []string) (int, string, string) {
	verb := strings.Join(argv[:min(2, len(argv))], " ")
	if s.seen == nil {
		s.seen = map[int]int{}
	}
	count := s.Count
	if count == nil {
		count = func(i int) int { s.seen[i]++; return s.seen[i] }
	}
	for i, r := range s.Plan.Rules {
		if !hasPrefix(argv, r.Match) {
			continue
		}
		if n := count(i); r.Nth != 0 && n != r.Nth {
			continue
		}
		s.Log = append(s.Log, CallLog{Verb: verb, Fault: r.Fault})
		switch r.Fault {
		case FaultRefuse:
			return 1, "", "refused by the fault runner"
		case FaultDrop:
			s.Real(argv)
			return 1, "", "reply dropped by the fault runner"
		case FaultDelay:
			s.Sleep(r.Delay)
			return s.Real(argv)
		}
	}
	s.Log = append(s.Log, CallLog{Verb: verb})
	return s.Real(argv)
}
