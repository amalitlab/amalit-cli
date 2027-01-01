package team

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/filterreport"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// Linker-overridable only for compiled fake-/proc QA; no runtime input changes
// the production /proc source. The diagnostic has no process-control interface.
var findFilteredProcRoot = "/proc"

const findFilteredHostRefusal = "Orca-hosted workers only: an Orca CLI and reachable server are required; nothing was queued or changed"

// filteredWorkerDTO is the command-owned stable JSON contract, independent of
// generated API types and the scanner's internal observations.
type filteredWorkerDTO struct {
	Worker         string `json:"worker"`
	Worktree       string `json:"worktree"`
	Terminal       string `json:"terminal"`
	Classification string `json:"classification"`
	AgentTree      string `json:"agent_tree"`
	Note           string `json:"note"`
	// UntrustedSeen is additive: present (true) only on a named worker's no_terminal row when a terminal with an untrusted binding
	// was seen; every other row's JSON is unchanged.
	UntrustedSeen bool `json:"untrusted_binding_seen,omitempty"`
}

type filterSources struct {
	runner   func() (orcaterm.Runner, bool)
	targets  func(context.Context, string, []string) ([]filterreport.Target, error)
	procRoot string
}

func newCmdWorkerFindFiltered(f *cmdutil.Factory) *cobra.Command {
	return newCmdWorkerFindFilteredWithSources(f, filterSources{
		runner: func() (orcaterm.Runner, bool) {
			bin, err := exec.LookPath("orca")
			if err != nil {
				return nil, false
			}
			return orcaterm.Exec(bin, 10*time.Second), true
		},
		targets: func(ctx context.Context, app string, args []string) ([]filterreport.Target, error) {
			return findFilteredTargets(ctx, f, app, args)
		}, procRoot: findFilteredProcRoot,
	})
}

func newCmdWorkerFindFilteredWithSources(f *cmdutil.Factory, source filterSources) *cobra.Command {
	return &cobra.Command{
		Use: "find-filtered [worker]", Short: "Report provider filter notices on local worker terminals",
		Long: `Find workers whose terminal is stuck on a model provider's content-filter
notice, so an operator can spot workers that have silently stopped. Read-only,
operator-run and report-only: it inspects this team's Orca terminals (the
terminal app that hosts local workers) on this computer.
A full idle provider notice is BLOCKED; incomplete evidence or a running turn
is AMBIGUOUS. Other screens are NOT_BLOCKED; unreadable screens are UNREADABLE.
Sign in with a credential that can read the selected team App first.
No screen or draft text is printed. The agent_tree column is diagnostic context,
never authority to act; its codes are conservative — cwd_outside_worktree also
reports a wrapper working below the worktree root or a wrapper-agent edge
crossing the worktree boundary, and no_wrapper also reports an agent that is
not the wrapper's child — and it is empty when no terminal was scanned, as for
a named worker with no terminal. Process checks require /proc and the invoking
uid; a symlinked worktree path is compared in resolved form.

Only Orca terminal list/read are used. Nothing is signalled, written, delivered,
restarted or changed. The team comes from --app, the App context, or this
worktree's local binding. A named worker must belong to that team. A binding
identifies a worker, not a live session; local terminals of retired workers
remain diagnostic rows. Unbound or unreadable local worktrees cannot be
attributed and are omitted; multiple terminals for one worker are AMBIGUOUS,
and when they sit in more than one worktree neither the worktree nor the tree
is guessed. Exit 0 means the scan ran, including when BLOCKED rows exist; an
unreachable or refusing Orca refuses with exit 2, a failed scan 1 — including
a malformed terminal-list answer.
--json returns an array of worker/worktree/terminal/classification/agent_tree/note
objects, including an empty array when there are no local workers. A named
worker's no_terminal row also carries untrusted_binding_seen: true when any
terminal on this computer has a session binding that is not trusted: the flag is
about the whole scan, not about that worker, and the text view says so.`,
		Example: "  amalit team worker find-filtered --app acme.com:eng-team\n  amalit team worker find-filtered Iris --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// #953 ruling 6975717606: a local context check, then terminal list;
			// never reuse onboard's status preflight or git-based binding lookup.
			runner, available := source.runner()
			if !available {
				return exitcode.Newf(exitcode.Usage, findFilteredHostRefusal)
			}
			client := orcaterm.NewReadOnlyClient(runner)
			terms, err := client.List(cmd.Context())
			if err != nil {
				// An Orca that answered ok but not with a trustworthy list is
				// a failed scan, not an absent host (cli#2483 F12); every
				// other list failure keeps the documented exit-2 refusal.
				if errors.Is(err, orcaterm.ErrMalformedList) {
					return exitcode.Newf(exitcode.Error, "terminal_list_malformed")
				}
				return exitcode.Newf(exitcode.Usage, findFilteredHostRefusal)
			}
			app, err := f.App()
			if err != nil {
				return exitcode.Newf(exitcode.Error, "app_context_unreadable")
			}
			if app == "" {
				cwd, e := os.Getwd()
				if e != nil {
					return exitcode.Newf(exitcode.Error, "worktree_unreadable")
				}
				b, e := filterreport.ReadNearestBinding(cwd)
				if errors.Is(e, filterreport.ErrBindingNotTrusted) {
					return exitcode.Newf(exitcode.Usage, "the worktree's session binding is not trusted (owned by another user, writable by others, or not a regular file); pass --app or fix the binding")
				}
				if errors.Is(e, filterreport.ErrParentPlainBoundary) {
					return exitcode.Newf(exitcode.Usage, "the nearest session binding is an enclosing directory's cache, which is not read; run this from the worker's own directory or pass --app")
				}
				if e != nil || b.AppID == "" {
					return exitcode.Newf(exitcode.Usage, "no team App; pass --app or run from a bound worktree")
				}
				app = b.AppID
			}
			targets, err := source.targets(cmd.Context(), app, args)
			if err != nil {
				// A coded error already carries its fixed, redacted reason
				// (unauthenticated, unreachable, unreadable); anything else
				// collapses to the unreadable code (cli#2483 F11).
				var coded *exitcode.CodedError
				if errors.As(err, &coded) {
					return err
				}
				return exitcode.Newf(exitcode.Error, "team_roster_unreadable")
			}
			if len(args) > 0 && len(targets) == 0 {
				return exitcode.Newf(exitcode.Error, "worker_not_in_team")
			}
			server, err := f.Server()
			if err != nil {
				return exitcode.Newf(exitcode.Error, "server_context_unreadable")
			}
			report, err := filterreport.ScanReport(cmd.Context(), client, terms, targets, server, source.procRoot, os.Getuid())
			if err != nil {
				return exitcode.Newf(exitcode.Error, "filter_scan_failed")
			}
			rows := report.Rows
			if len(args) > 0 {
				rows = withNamedWorkerRow(rows, targets[0].Name, report.UntrustedSeen)
			}
			dto := []filteredWorkerDTO{}
			for _, r := range rows {
				dto = append(dto, filteredDTO(r))
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				table := output.NewTable(w, "WORKER", "WORKTREE", "TERMINAL", "CLASSIFICATION", "AGENT TREE", "NOTE")
				blocked := false
				for _, r := range rows {
					table.Row(r.Worker, r.Worktree, r.Terminal, r.Classification, r.AgentTree, filteredNoteText(r))
					blocked = blocked || r.Classification == "BLOCKED"
				}
				if err := table.Flush(); err != nil {
					return err
				}
				if blocked {
					_, err := fmt.Fprintln(w, "The block is the provider's. Daybreak access or Claude capacity is the human's route.")
					return err
				}
				return nil
			})
		},
	}
}

// rosterReadError keeps the roster codes honest about the error kind instead
// of collapsing every failure into "unreachable", using the CLI's one
// transport-vs-opinion rule (api.TransportCause): unreachable is exactly the
// class where the request never got a server-formed answer — a transport
// failure, or any 5xx whose body is not a GraphQL envelope (gateway or not).
// Everything else DID get an answer that is not a usable roster — a 4xx from
// the server or a proxy, a 200 carrying a GraphQL errors envelope, a 5xx
// carrying one — and is unreadable. Both codes are fixed strings; the
// backend's text never reaches the operator (cli#2483 F11).
func rosterReadError(err error) error {
	if _, transport := api.TransportCause(err); transport {
		return exitcode.Newf(exitcode.Error, "team_roster_unreachable")
	}
	return exitcode.Newf(exitcode.Error, "team_roster_unreadable")
}

// PublicGraphQLClient preserves credentials and transport security without the
// authored-write snapshot hook (that hook reads the binding through git even
// for a query). Require authentication here: this is a private team read, not
// anonymous access. No write operation is called by this reader.
//
// Failures carry distinct fixed codes, never backend text (cli#2483 F11):
// team_roster_unauthenticated (no credential), team_roster_unreachable (the
// call never got a server-formed answer: refused, reset, timed out, or any
// 5xx with no GraphQL body) and team_roster_unreadable (any answered
// refusal — every other HTTP status, or any answer carrying GraphQL errors;
// the roster never arrived in usable form). The split is the CLI's own
// load-bearing transport-vs-opinion classification, so the codes follow what
// actually happened, not the first error shape a caller happens to hit.
func findFilteredTargets(ctx context.Context, f *cmdutil.Factory, app string, args []string) ([]filterreport.Target, error) {
	app, err := cmdutil.CanonicalAppRef("selected App", app)
	if err != nil || app == "" {
		return nil, exitcode.Newf(exitcode.Error, "team_roster_unreadable")
	}
	gql, authenticated, err := f.PublicGraphQLClient()
	if err != nil {
		return nil, err
	}
	if !authenticated {
		return nil, exitcode.Newf(exitcode.Error, "team_roster_unauthenticated")
	}
	targets := []filterreport.Target{}
	if len(args) > 0 {
		response, err := gen.FilteredWorkerTarget953(ctx, gql, app, args[0])
		if err != nil {
			return nil, rosterReadError(err)
		}
		w := response.Worker
		if w == nil {
			return targets, nil
		}
		// Verify returned App identity for every input spelling. In particular,
		// legacy worker URNs also override appRef on the server; recognizing a
		// subset of direct reference shapes must not bypass this scope check.
		if w.Id == "" || w.DisplayName == "" || w.AppId == "" {
			return nil, exitcode.Newf(exitcode.Error, "team_roster_unreadable")
		}
		if w.AppId != app {
			if w.AppUrn == nil || *w.AppUrn == "" {
				return nil, exitcode.Newf(exitcode.Error, "worker_app_unavailable")
			}
			returnedApp, e := cmdutil.CanonicalAppRef("returned App", *w.AppUrn)
			if e != nil {
				return nil, exitcode.Newf(exitcode.Error, "worker_app_unavailable")
			}
			if returnedApp != app {
				return targets, nil
			}
		}
		return []filterreport.Target{{Name: w.DisplayName, ID: w.Id}}, nil
	}
	seen := map[string]bool{}
	// rosterPageLimit bounds the offset pager (cli#2483 F14): a server that
	// continually raises its total, or streams duplicates, can never be paged
	// to exhaustion, and the read fails closed at the budget instead of
	// looping. 64 pages of workerPageSize rows bound a roster at 12,800.
	// Concurrent offset paging has its own limit — rows that shift between
	// pages can duplicate (skipped by id) or be missed (a short page fails
	// closed) — so the budget is this reader's honesty limit, not a total.
	const rosterPageLimit = 64
	for offset, pages := 0, 0; ; {
		response, err := gen.FilteredWorkerRoster953(ctx, gql, app, workerPageSize, offset)
		if err != nil {
			return nil, rosterReadError(err)
		}
		page := response.Workers
		if page == nil || page.Items == nil || page.Total < 0 {
			return nil, exitcode.Newf(exitcode.Error, "team_roster_unreadable")
		}
		pages++
		if pages > rosterPageLimit {
			return nil, exitcode.Newf(exitcode.Error, "team_roster_unreadable")
		}
		for _, w := range page.Items {
			if w == nil || w.Id == "" || w.DisplayName == "" {
				return nil, exitcode.Newf(exitcode.Error, "team_roster_unreadable")
			}
			if !seen[w.Id] {
				targets = append(targets, filterreport.Target{Name: w.DisplayName, ID: w.Id})
				seen[w.Id] = true
			}
		}
		offset += len(page.Items)
		if offset >= page.Total {
			return targets, nil
		}
		if len(page.Items) == 0 {
			return nil, exitcode.Newf(exitcode.Error, "team_roster_unreadable")
		}
	}
}

// withNamedWorkerRow makes sure the answer about the named worker is there: when no row carries its name, the row says no terminal
// was scanned for it, so no tree state is claimed (cli#2483 F9). A row that names no worker (a terminal whose binding was found and
// not believed) is about some other terminal and does not answer for the worker (cli#4771).
func withNamedWorkerRow(rows []filterreport.Row, name string, untrustedSeen bool) []filterreport.Row {
	safe := output.SafeLine(name, 256)
	for _, r := range rows {
		if r.Worker == safe {
			return rows
		}
	}
	// Whose refused terminal it is cannot be known (its binding was not believed): only that one was seen, as the scan's flag.
	return append(rows, filterreport.Row{Worker: safe, Classification: "UNREADABLE", Note: filterreport.NoteNoTerminal, UntrustedSeen: untrustedSeen})
}

// filteredDTO is one report row as its JSON shape; the command and its tests share it.
func filteredDTO(r filterreport.Row) filteredWorkerDTO {
	return filteredWorkerDTO{
		Worker: r.Worker, Worktree: r.Worktree, Terminal: r.Terminal, Classification: r.Classification,
		AgentTree: r.AgentTree, Note: r.Note, UntrustedSeen: r.UntrustedSeen,
	}
}

// filteredNoteText is a row's note as the text view shows it: the note code, and on a flagged row that a terminal with an
// untrusted binding was seen, which is not necessarily this worker's (its worker is unknown).
func filteredNoteText(r filterreport.Row) string {
	if r.UntrustedSeen {
		return r.Note + " (a terminal with an untrusted binding was seen, not necessarily this worker's)"
	}
	return r.Note
}
