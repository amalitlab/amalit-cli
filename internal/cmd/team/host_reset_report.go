package team

// `amalit team host reset-report` (amalit-cli#4577): counts what the reset logs of this host's worktrees say, by
// outcome, by step and by agent version, with the rate that ended cleared. Read-only and local: it reads files beside
// each worktree's binding and sends nothing (no GraphQL, no HTTP, no chat). It prints worker names and codes only.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostfacts"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// resetReportUnreadable is a log that exists and cannot be read.
const resetReportUnreadable = "LOG_UNREADABLE"

type resetReportWorkerDTO struct {
	Worker    string         `json:"worker"`
	Entries   int            `json:"entries"`
	Cleared   int            `json:"cleared"`
	ByOutcome map[string]int `json:"byOutcome"`
}

type resetReportUnreadableDTO struct {
	Worker string `json:"worker"`
	Code   string `json:"code"`
}

// resetReportDTO is the report's --json: counts, worker names and codes, never a path or screen text.
type resetReportDTO struct {
	Since        string                     `json:"since"`
	Worktrees    int                        `json:"worktrees"`
	Entries      int                        `json:"entries"`
	BeforeIDs    int                        `json:"beforeIds"`
	Cleared      int                        `json:"cleared"`
	ClearedRate  float64                    `json:"clearedRate"`
	ByOutcome    map[string]int             `json:"byOutcome"`
	ByStep       map[string]int             `json:"byStep"`
	ByAgent      map[string]int             `json:"byAgent"`
	Workers      []resetReportWorkerDTO     `json:"workers"`
	SkippedLines int                        `json:"skippedLines"`
	Unreadable   []resetReportUnreadableDTO `json:"unreadable"`
}

// resetReportWorktrees lists the worktrees whose logs the report reads: those of --config's host file, else those
// Orca lists on this machine (a local call). A variable only so a test names the worktrees.
var resetReportWorktrees = defaultResetReportWorktrees

// SetResetReportWorktreesForTest replaces the worktree list and returns a restore func. TESTS ONLY.
func SetResetReportWorktreesForTest(fn func(ctx context.Context, configPath string) ([]string, error)) func() {
	old := resetReportWorktrees
	resetReportWorktrees = fn
	return func() { resetReportWorktrees = old }
}

func defaultResetReportWorktrees(ctx context.Context, configPath string) ([]string, error) {
	if configPath != "" {
		cfg, err := hostpoller.LoadConfig(configPath)
		if err != nil {
			return nil, exitcode.New(exitcode.Usage, err)
		}
		state, err := hostpoller.LoadState(cfg.StateFile)
		if err != nil {
			return nil, exitcode.Newf(exitcode.Error, "cannot read host state")
		}
		created, _ := state.Snapshot()
		var out []string
		for _, ref := range cfg.WorkerRefs() {
			for _, tree := range append(append([]string{}, cfg.Workers[ref].Worktrees...), created[ref]...) {
				out = append(out, cfg.WorktreePath(tree))
			}
		}
		return out, nil
	}
	facts := hostfacts.New(nil)
	bin, miss := facts.OrcaBin()
	if miss != nil {
		return nil, exitcode.Newf(exitcode.OrcaUnreachable, "Orca is not found on this machine: pass --config <host.yaml> to name the worktrees")
	}
	facts.Run = hostfacts.ProductionRunner(bin)
	trees, miss := facts.Worktrees(ctx)
	if miss != nil {
		return nil, exitcode.Newf(exitcode.OrcaUnreachable, "Orca did not list its worktrees: pass --config <host.yaml> to name them")
	}
	var out []string
	for _, t := range trees {
		if !t.Archived {
			out = append(out, t.Path)
		}
	}
	return out, nil
}

// worktreeBindingDir is where a worktree's binding files live: its git directory (through a worktree's .git
// pointer), or the plain directory's cache. ok false when there is neither.
func worktreeBindingDir(worktree string) (string, bool) {
	gitDir := filepath.Join(worktree, ".git")
	info, err := os.Stat(gitDir)
	if err != nil {
		plain := filepath.Join(worktree, plainDirCacheName)
		if st, perr := os.Stat(plain); perr == nil && st.IsDir() && checkPlainCacheTrust(plain, true) == nil {
			return plain, true
		}
		return "", false
	}
	if info.IsDir() {
		return gitDir, true
	}
	raw, err := os.ReadFile(gitDir) // #nosec G304 -- a worktree's own .git pointer
	if err != nil {
		return "", false
	}
	pointer, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
	if !ok {
		return "", false
	}
	pointer = strings.TrimSpace(pointer)
	if !filepath.IsAbs(pointer) {
		pointer = filepath.Join(worktree, pointer)
	}
	return pointer, true
}

var sinceRe = regexp.MustCompile(`^([1-9][0-9]{0,4})([dhm])$`)

// parseSince reads 7d, 24h or 90m.
func parseSince(s string) (time.Duration, error) {
	m := sinceRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, exitcode.Newf(exitcode.Usage, "--since is a positive whole number of days, hours or minutes, like 7d, 24h or 90m")
	}
	n, _ := strconv.Atoi(m[1])
	unit := map[string]time.Duration{"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute}[m[2]]
	return time.Duration(n) * unit, nil
}

func newCmdTeamHostResetReport(f *cmdutil.Factory) *cobra.Command {
	var since, configPath string
	cmd := &cobra.Command{
		Use:   "reset-report [--since 7d] [--config <host.yaml>]",
		Short: "Count this host's context resets by outcome, step and agent version (read-only)",
		Long: `Read the reset logs of this host's worktrees and count the attempts: by outcome,
by step reached and by agent tool and version, with how many ended cleared.
Each worktree's log is hadron-team-reset-log.jsonl beside its session binding;
` + "`session reset-context`" + ` writes one entry per reset and per refusal.

The worktrees are those of --config's host file, else those Orca lists on this
machine; with neither (no --config, and Orca not found or not answering) it
refuses with exit 10. The command reads files and sends nothing: no request to the server,
no chat. It prints worker names and codes only, never a path, a screen line or a
session's text.

Entries without a reset ID (written before resets carried one) are counted as
"before reset IDs". A log that exists and cannot be read is listed by worker
with the code LOG_UNREADABLE; a line that does not parse is counted as skipped.

--json prints {since, worktrees, entries, beforeIds, cleared, clearedRate,
byOutcome, byStep, byAgent, workers: [{worker, entries, cleared, byOutcome}],
skippedLines, unreadable: [{worker, code}]}.`,
		Example: `  amalit team host reset-report
  amalit team host reset-report --since 24h --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			window, err := parseSince(since)
			if err != nil {
				return err
			}
			trees, err := resetReportWorktrees(cmd.Context(), strings.TrimSpace(configPath))
			if err != nil {
				return err
			}
			cutoff := time.Now().UTC().Add(-window)
			d := buildResetReport(trees, cutoff)
			return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error { return writeResetReport(w, d) })
		},
	}
	cmd.Flags().StringVar(&since, "since", "7d", "count attempts started within this window: days, hours or minutes, like 7d, 24h or 90m")
	cmd.Flags().StringVar(&configPath, "config", "", "host configuration file (YAML) naming the worktrees; leave it out to read the worktrees Orca lists")
	return cmd
}

// buildResetReport reads every worktree's log once (a worktree named twice is read once) and counts its entries
// since cutoff.
func buildResetReport(trees []string, cutoff time.Time) resetReportDTO {
	d := resetReportDTO{
		Since: cutoff.Format(time.RFC3339), ByOutcome: map[string]int{}, ByStep: map[string]int{}, ByAgent: map[string]int{},
		Workers: []resetReportWorkerDTO{}, Unreadable: []resetReportUnreadableDTO{},
	}
	workers := map[string]*resetReportWorkerDTO{}
	seen := map[string]bool{}
	for _, tree := range trees {
		dir, ok := worktreeBindingDir(tree)
		if !ok || seen[dir] {
			continue
		}
		seen[dir] = true
		owner := clipReportKey(bindingWorkerName(dir))
		entries, skipped, err := readResetLog(dir)
		if err != nil {
			d.Unreadable = append(d.Unreadable, resetReportUnreadableDTO{Worker: owner, Code: resetReportUnreadable})
			continue
		}
		if _, serr := os.Stat(filepath.Join(dir, resetLogFile)); errors.Is(serr, fs.ErrNotExist) {
			continue
		}
		d.Worktrees++
		d.SkippedLines += skipped
		for _, e := range entries {
			if e.StartedAt.Before(cutoff) {
				continue
			}
			name := clipReportKey(e.Worker) // free text: clipped; equal names add up
			if name == "" {
				name = owner
			}
			wk := workers[name]
			if wk == nil {
				wk = &resetReportWorkerDTO{Worker: name, ByOutcome: map[string]int{}}
				workers[name] = wk
			}
			d.Entries++
			wk.Entries++
			if e.ResetID == "" {
				d.BeforeIDs++
			}
			outcome := codeOrUnknown(e.Outcome)
			d.ByOutcome[outcome]++
			wk.ByOutcome[outcome]++
			d.ByStep[codeOrUnknown(e.Step)]++
			d.ByAgent[reportAgentKey(e.Agent)]++
			if e.Outcome == resetCleared {
				d.Cleared++
				wk.Cleared++
			}
		}
	}
	if d.Entries > 0 {
		d.ClearedRate = float64(d.Cleared) / float64(d.Entries)
	}
	for _, wk := range workers {
		d.Workers = append(d.Workers, *wk)
	}
	sort.Slice(d.Workers, func(i, j int) bool { return d.Workers[i].Worker < d.Workers[j].Worker })
	sort.Slice(d.Unreadable, func(i, j int) bool { return d.Unreadable[i].Worker < d.Unreadable[j].Worker })
	return d
}

// bindingWorkerName is the bound worker's name, "unbound" when no binding names one.
func bindingWorkerName(dir string) string {
	// A plain directory's cache is named by its directory: it is read as every plain cache is. (A linked worktree's git dir so named would be read as plain, and refused on mode or owner; this only labels a report.)
	if b, err := readBindingIn(bindingLoc{dir: dir, plain: filepath.Base(dir) == plainDirCacheName}, true); err == nil && b != nil && b.WorkerName != "" {
		return b.WorkerName
	}
	return "unbound"
}

// resetReportKeyMax bounds a worker name in the report, on text and --json alike (the text cell bound, cli#4670).
const resetReportKeyMax = 256

// clipReportKey cuts a free-text key to resetReportKeyMax runes. The text writer neutralises it for the terminal.
func clipReportKey(s string) string {
	if r := []rune(s); len(r) > resetReportKeyMax {
		return string(r[:resetReportKeyMax])
	}
	return s
}

// reportAgentKey is "<tool> <version>" when both have the shape resetAgentFrom accepts (the version may be absent),
// else "unknown": a log's agent is never printed as it stands.
func reportAgentKey(a resetAgent) string {
	if !agentToolRe.MatchString(a.Tool) || (a.Version != "" && !agentVersionRe.MatchString(a.Version)) {
		return "unknown"
	}
	return strings.TrimSpace(a.Tool + " " + a.Version)
}

func writeResetReport(w io.Writer, d resetReportDTO) error {
	var b strings.Builder
	fmt.Fprintf(&b, "reset report since %s: %d attempts in %d worktrees (%d before reset IDs)\n", d.Since, d.Entries, d.Worktrees, d.BeforeIDs)
	pct := 0
	if d.Entries > 0 {
		pct = int(d.ClearedRate*100 + 0.5)
	}
	fmt.Fprintf(&b, "cleared %d of %d (%d%%)\n", d.Cleared, d.Entries, pct)
	for _, part := range []struct {
		name string
		m    map[string]int
	}{{"outcome", d.ByOutcome}, {"step", d.ByStep}, {"agent", d.ByAgent}} {
		if len(part.m) > 0 {
			fmt.Fprintf(&b, "by %s: %s\n", part.name, countList(part.m))
		}
	}
	for _, wk := range d.Workers {
		fmt.Fprintf(&b, "  %s: %d attempts, %d cleared\n", output.SafeCell(wk.Worker), wk.Entries, wk.Cleared)
	}
	if d.SkippedLines > 0 {
		fmt.Fprintf(&b, "skipped lines: %d\n", d.SkippedLines)
	}
	for _, u := range d.Unreadable {
		fmt.Fprintf(&b, "unreadable: %s (%s)\n", output.SafeCell(u.Worker), u.Code)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// countList is "a 3, b 2", largest first, then by name.
func countList(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", output.SafeCell(k), m[k])
	}
	return strings.Join(parts, ", ")
}

// StagedReset is one entry a test stages in a log. TESTS ONLY.
type StagedReset struct {
	Worker, Outcome, Step, AgentTool, AgentVersion, ResetID string
	At                                                      time.Time
}

// StageResetLogForTest appends one entry to the log in dir, through the real writer. TESTS ONLY.
func StageResetLogForTest(dir string, s StagedReset) error {
	e := newResetLogEntry(s.At, s.Worker, "", "", s.ResetID, resetAgent{Tool: s.AgentTool, Version: s.AgentVersion})
	e.Step, e.Outcome, e.FinishedAt = s.Step, s.Outcome, s.At
	return appendResetLog(bindingLoc{dir: dir}, e, "", time.Now())
}
