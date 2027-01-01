package filterreport

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// Row is the entire public report. No screen, draft, argv or process path is
// included beyond the terminal's already-known worktree.
type Row struct {
	Worker         string
	Worktree       string
	Terminal       string
	Classification string
	AgentTree      string
	Note           string
	// UntrustedSeen is set on a named worker's no_terminal row when a terminal with a binding that was found and not believed was
	// seen in the same scan: which worker it names is unknown, so this is only a flag, a code with no path or handle (cli#4785).
	UntrustedSeen bool
}

// NoteBindingNotTrusted is the note of a row for a terminal whose binding was found and not believed (no worker is attributed).
const NoteBindingNotTrusted = "binding_not_trusted"

// NoteNoTerminal is the note of the row that says no terminal was scanned for a named worker.
const NoteNoTerminal = "no_terminal"

// Report is a scan's rows and the one fact about them a row cannot carry: whether any terminal's binding was found and not
// believed (so it is in the rows with no worker), which the named-worker view states on the worker's own row.
type Report struct {
	Rows          []Row
	UntrustedSeen bool
}

type Target struct{ Name, ID string }

// Scan joins local bindings to an authoritative team roster. Missing/unreadable
// bindings are never guessed from terminal titles or agentIdentity. One worker
// with several terminals is explicitly ambiguous rather than picked by luck.
//
// Scan is the rows-only entry point the tests use; the command calls ScanReport, which also returns the scan-wide fact.
func Scan(ctx context.Context, c *orcaterm.Client, terms []orcaterm.Terminal, targets []Target, server, procRoot string, uid int) ([]Row, error) {
	r, err := ScanReport(ctx, c, terms, targets, server, procRoot, uid)
	return r.Rows, err
}

// ScanReport is Scan with the scan-wide fact the rows alone would make a caller infer from their display fields.
func ScanReport(ctx context.Context, c *orcaterm.Client, terms []orcaterm.Terminal, targets []Target, server, procRoot string, uid int) (Report, error) {
	processes, err := readProcesses(procRoot, uid)
	if err != nil {
		return Report{}, err
	}
	candidates := map[string][]orcaterm.Terminal{}
	untrusted := []Row{}
	for _, t := range terms {
		if t.WorktreePath == "" {
			continue
		}
		b, e := ReadBinding(t.WorktreePath)
		if errors.Is(e, ErrBindingNotTrusted) {
			// Found and not believed: which worker it names is unknown, so the terminal is reported as it is, never as no binding
			// and never attributed to a worker (cli#4771).
			untrusted = append(untrusted, Row{Worktree: output.SafeLine(t.WorktreePath, 4096), Terminal: output.SafeLine(t.Handle, 256), Classification: "UNREADABLE", Note: NoteBindingNotTrusted})
			continue
		}
		if e != nil || !serverOriginEqual(b.Server, server) {
			continue
		}
		candidates[b.WorkerID] = append(candidates[b.WorkerID], t)
	}
	rows := []Row{}
	for _, worker := range targets {
		local := candidates[worker.ID]
		if len(local) == 0 {
			continue
		}
		sort.Slice(local, func(i, j int) bool { return local[i].Handle < local[j].Handle })
		row := Row{Worker: output.SafeLine(worker.Name, 256), Worktree: output.SafeLine(local[0].WorktreePath, 4096), Terminal: output.SafeLine(local[0].Handle, 256)}
		sharedWorktree := true
		for _, t := range local[1:] {
			if t.WorktreePath != local[0].WorktreePath {
				sharedWorktree = false
				break
			}
		}
		if len(local) > 1 {
			row.Classification = "AMBIGUOUS"
			row.Note = "multiple_terminals"
			row.Terminal = ""
			// Terminals in more than one worktree: which worktree — and so
			// which process tree — is as ambiguous as the terminal, and both
			// stay empty instead of showing the handle-sorted first
			// (cli#2483 F10). Terminals sharing one worktree keep it: the
			// worktree, and the tree state derived from it, are shared facts.
			if sharedWorktree {
				row.AgentTree = treeState(processes, local[0].WorktreePath)
			} else {
				row.Worktree = ""
			}
		} else {
			row.AgentTree = treeState(processes, local[0].WorktreePath)
			row.Classification, row.Note = orcaterm.FilterProof(c.ReadScreen(ctx, local[0].Handle))
		}
		rows = append(rows, row)
	}
	sort.Slice(untrusted, func(i, j int) bool { return untrusted[i].Terminal < untrusted[j].Terminal })
	rows = append(rows, untrusted...)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Worker < rows[j].Worker })
	return Report{Rows: rows, UntrustedSeen: len(untrusted) > 0}, nil
}

// serverOriginEqual is the conservative binding↔server match: scheme and
// host compare case-insensitively, the scheme's default port is elided, and
// trailing slashes are trimmed on both sides. A query or fragment is
// origin-irrelevant (an origin is scheme, host, port and — as this CLI
// configures servers — path) and dropped on both sides. Anything else — a
// different host or port, a path difference, credentials, an empty or
// unparsable origin — never matches: deployment isolation fails closed, and
// a mismatch with no safe canonical form stays a mismatch (cli#2483 F15).
func serverOriginEqual(binding, server string) bool {
	b, s := canonicalOrigin(binding), canonicalOrigin(server)
	return b != "" && s != "" && b == s
}

// canonicalOrigin reduces one server URL to its comparable form, or "" when
// the URL must not be compared loosely (unparsable, scheme- or hostless, or
// carrying credentials).
func canonicalOrigin(raw string) string {
	raw = strings.TrimRight(raw, "/")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	// net/url strips the brackets in Hostname(), so an IPv6 literal must be
	// re-bracketed before the port is appended — otherwise http://[::1]:8080
	// (host ::1, port 8080) and http://[::1:8080] (the address ::1:8080, no
	// port) both canonicalize to http://::1:8080 and two different origins
	// compare equal (cli#2483 F15).
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" && (scheme != "https" || port != "443") && (scheme != "http" || port != "80") {
		host += ":" + port
	}
	return scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/")
}
