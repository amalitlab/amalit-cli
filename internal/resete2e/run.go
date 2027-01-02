package resete2e

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Env is what a run needs from a live host. cmd/reset-e2e implements it; the tests use a fake.
type Env interface {
	Target() Target
	// Start brings up the disposable worker for the case, shape and tool, with the case's fault plan and switches in place.
	Start(c Case, s Shape, tool Tool) error
	// Reset has the worker run `amalit team session reset-context` and returns what it collected.
	Reset(c Case) (Evidence, error)
	// Cleanup removes the run's terminal and worktree. It runs after every run, a failed one too.
	Cleanup()
}

// Supporter is an Env that can say a case, shape and tool is not one its host can run. Run skips such a combination: it is
// counted as skipped, costs nothing against the cap and posts nothing, so a driver that fills only some cases is not a wall of
// false failures.
type Supporter interface {
	Supports(c Case, s Shape, tool Tool) bool
}

// RunOptions is one harness run: every case in Cases for every shape in Shapes.
type RunOptions struct {
	Env    Env
	Cases  []Case
	Shapes []Shape
	Tool   Tool
	// Post sends one line to team chat. It is called once for each failure, and once when a tool's version changed.
	Post func(string)
	// RealPaths are the operator's own instruction and settings files; a run that changes one fails.
	RealPaths []string
	// Versions and PrevVersions: a change between them is posted once at the start of the run, whether it then passes or fails.
	Versions, PrevVersions Versions
	// Allow, when set, is asked with the case before each run starts; a run it refuses is reported and not started (the daily cap).
	Allow func(Case) bool
}

// Result is one case on one shape.
type Result struct {
	Case    string
	Shape   Shape
	Reasons []Reason
}

// RunResult is a whole run.
type RunResult struct {
	Passed, Failed int
	Skipped        int // combinations the Env does not support (Supporter)
	Results        []Result
}

// FailureLine is the one line a failure posts: the case, the shape, the tool and the reason codes. Never screen text.
func FailureLine(caseID string, s Shape, tool Tool, reasons []Reason) string {
	var rs []string
	for _, r := range reasons {
		rs = append(rs, string(r))
	}
	return fmt.Sprintf("reset-e2e FAIL case=%s shape=%s tool=%s reasons=%s", caseID, s, tool, strings.Join(rs, ","))
}

// Run runs every case on every shape. A target that is not disposable fails every run before anything starts.
func Run(o RunOptions) RunResult {
	var out RunResult
	if ch := o.Versions.Changed(o.PrevVersions); len(ch) > 0 {
		o.Post("reset-e2e VERSIONS-CHANGED: " + strings.Join(ch, "; "))
	}
	snap, _ := SnapshotFiles(o.RealPaths)
	record := func(c Case, s Shape, rs []Reason, started bool) {
		if started && len(snap.Changed(o.RealPaths)) > 0 {
			rs = append(rs, ReasonRealConfigTouched)
		}
		out.Results = append(out.Results, Result{Case: c.ID, Shape: s, Reasons: rs})
		if len(rs) == 0 {
			out.Passed++
			return
		}
		out.Failed++
		o.Post(FailureLine(c.ID, s, o.Tool, rs))
	}
	for _, c := range o.Cases {
		for _, s := range o.Shapes {
			func() {
				if sp, ok := o.Env.(Supporter); ok && !sp.Supports(c, s, o.Tool) {
					out.Skipped++
					return
				}
				if err := o.Env.Target().Check(); err != nil {
					record(c, s, []Reason{ReasonNotDisposable}, false)
					return
				}
				if o.Allow != nil && !o.Allow(c) {
					record(c, s, []Reason{ReasonDailyCapReached}, false)
					return
				}
				defer o.Env.Cleanup()
				if err := o.Env.Start(c, s, o.Tool); err != nil {
					record(c, s, []Reason{ReasonRunFailed}, true)
					return
				}
				e, err := o.Env.Reset(c)
				if err != nil {
					record(c, s, []Reason{ReasonRunFailed}, true)
					return
				}
				record(c, s, c.Check(e), true)
			}()
		}
	}
	return out
}

// Versions are the versions of the tools a run used, recorded so the next run after any of them changes is reported.
type Versions map[string]string

// Changed lists what differs from prev, sorted. A first run (no prev) has nothing to compare.
func (v Versions) Changed(prev Versions) []string {
	if len(prev) == 0 {
		return nil
	}
	var out []string
	for k, now := range v {
		if was, ok := prev[k]; ok && was != now {
			out = append(out, fmt.Sprintf("%s: %s -> %s", k, was, now))
		}
	}
	sort.Strings(out)
	return out
}

// HookQuestion is one row of the hook table: recorded as facts for the plan, never a pass or a fail of a pull request.
type HookQuestion struct {
	Question string
	Claude   string // what the documentation says for Claude Code
	Codex    string // what it says for Codex
}

// HookQuestions are the table's three questions with the documented answers.
func HookQuestions() []HookQuestion {
	return []HookQuestion{
		{"does the clear command fire the session-start hook, and with which source", "fired:clear", "undocumented"},
		{"does a hook added after launch fire without a restart", "fires", "unknown"},
		{"does the host allow the hook at all", "per-host", "per-host"},
	}
}

// HookFact is what a run observed for a question and a tool.
type HookFact struct {
	Question string
	Tool     Tool
	Observed string
}

// Differs reports whether the observation contradicts a DOCUMENTED answer. A failed row changes the plan. An answer the
// documentation does not give ("undocumented", "unknown", "per-host") is only recorded.
func (f HookFact) Differs(q HookQuestion) bool {
	want := q.Claude
	if f.Tool == ToolCodex {
		want = q.Codex
	}
	if slices.Contains([]string{"undocumented", "unknown", "per-host"}, want) {
		return false
	}
	return f.Observed != want
}
