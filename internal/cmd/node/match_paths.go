package node

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// maxMatchPaths is the server's cap on one matchPaths call.
const maxMatchPaths = 1000

// matchPathsDTO is the stable --json shape of `node match-paths` (cli#3928).
type matchPathsDTO struct {
	Matches []matchPathDTO        `json:"matches"`
	Skipped []matchPathSkippedDTO `json:"skipped"`
}

type matchPathDTO struct {
	URN           string                `json:"urn"`
	Loc           string                `json:"loc"`
	Name          string                `json:"name"`
	Patterns      []string              `json:"patterns"`
	AppliesWhen   json.RawMessage       `json:"appliesWhen"`
	InheritedFrom *listInheritedFromDTO `json:"inheritedFrom,omitempty"`
}

type matchPathSkippedDTO struct {
	URN    string `json:"urn"`
	Loc    string `json:"loc"`
	Reason string `json:"reason"`
}

func newCmdMatchPaths(f *cmdutil.Factory) *cobra.Command {
	var memory, parent string
	cmd := &cobra.Command{
		Use:   "match-paths <path>... | -",
		Short: "Find nodes whose path patterns match files",
		Long: `List the nodes of a memory whose stored file path patterns,
properties.appliesWhen.changedPathGlobs, match any of the paths, in loc order,
with the patterns that matched. Paths are relative to the repository root. Give
them as arguments, or "-" to read them from stdin, one per line (blank lines are
ignored; with "-" on a terminal a hint on stderr says to end with Ctrl-D).
Write a path without a leading "/" or "./".

In a pattern "*" matches within one "/" segment, "**" as a whole segment matches
any number of segments, "?" matches one character other than "/", and every
other character matches itself, case-sensitive over the whole path. Only the
patterns are judged: --json returns appliesWhen exactly as stored.

-m names the memory (an id or a fully qualified memory URN) and is required.
--parent <loc or node URN> limits the search to that node and its subtree; an
empty value is refused (omit --parent to search the whole memory). A node whose stored
patterns are unusable is listed as skipped, with the reason, and does not fail
the call. A memory you cannot read is answered like one that does not exist.

An empty list and more than 1000 paths are refused here (exit 2). The server
refuses a path that is empty, longer than 1024 characters or starts with "/" or
"./", more than 1000 nodes carrying patterns in the searched scope, and patterns
too costly to match.

The text table shows each match's URN: an inherited row keeps its base
address. --json prints {matches: [{urn, loc, name, patterns, appliesWhen,
inheritedFrom?}], skipped: [{urn, loc, reason}]}.`,
		Example: `  amalit node match-paths -m hrn:mem:acme.com:kb lib/a/b.dart
  git diff --name-only | amalit node match-paths -m acme.com:kb --parent review -`,
		RunE: func(cmd *cobra.Command, args []string) error {
			memory = strings.TrimSpace(cmdutil.MemoryOrActive(f, cmd, memory))
			if memory == "" {
				return exitcode.Newf(exitcode.Usage, "-m/--memory is required")
			}
			if cmd.Flags().Changed("parent") && strings.TrimSpace(parent) == "" {
				return exitcode.Newf(exitcode.Usage, "--parent must name a node (a loc or a node URN); omit --parent to search the whole memory")
			}
			paths, err := matchPathArgs(f.IOStreams, args)
			if err != nil {
				return err
			}
			if len(paths) == 0 {
				return exitcode.Newf(exitcode.Usage, `give at least one path, as arguments or with "-" on stdin`)
			}
			if len(paths) > maxMatchPaths {
				return exitcode.Newf(exitcode.Usage, "one call takes at most %d paths", maxMatchPaths)
			}
			var parentPtr *string
			if cmd.Flags().Changed("parent") {
				parentPtr = &parent
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.MatchPaths(cmd.Context(), client, cmdutil.CanonicalMemoryRef(memory), parentPtr, paths)
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || resp.MatchPaths == nil {
				return exitcode.Newf(exitcode.Error, "server returned no match result")
			}
			dto := matchPathsDTO{Matches: []matchPathDTO{}, Skipped: []matchPathSkippedDTO{}}
			for _, m := range resp.MatchPaths.Matches {
				if m == nil {
					return exitcode.Newf(exitcode.Error, "server returned an incomplete match")
				}
				row := matchPathDTO{URN: m.Urn, Loc: m.Loc, Name: m.Name, Patterns: append([]string{}, m.Patterns...), AppliesWhen: m.AppliesWhen}
				if from := m.InheritedFrom; from != nil {
					row.InheritedFrom = &listInheritedFromDTO{AgentID: from.AgentId, AgentURN: from.AgentUrn}
				}
				dto.Matches = append(dto.Matches, row)
			}
			for _, s := range resp.MatchPaths.Skipped {
				if s == nil {
					return exitcode.Newf(exitcode.Error, "server returned an incomplete skipped node")
				}
				dto.Skipped = append(dto.Skipped, matchPathSkippedDTO{URN: s.Urn, Loc: s.Loc, Reason: s.Reason})
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return renderMatchPaths(w, dto) })
		},
	}
	cmd.Flags().StringVarP(&memory, "memory", "m", "", "the memory to search: an id or a fully qualified memory URN; defaults to the active memory (memory set-active)")
	cmd.Flags().StringVar(&parent, "parent", "", "search only this node and its subtree: a loc or a node URN of the same memory")
	return cmd
}

// matchPathArgs expands a "-" argument to the lines of stdin. It stops reading
// once the list is over the cap, which the caller refuses.
// A blank line is skipped; any other line is kept exactly as read. A line over
// the scanner's limit is the caller's input (exit 2); any other read error is
// not (exit 1). On a terminal a one-line hint on stderr says what is awaited.
func matchPathArgs(streams *output.IOStreams, args []string) ([]string, error) {
	paths := []string{}
	readStdin := false
	for _, a := range args {
		if a != "-" {
			paths = append(paths, a)
			continue
		}
		if readStdin {
			return nil, exitcode.Newf(exitcode.Usage, `"-" reads stdin and may be given once`)
		}
		readStdin = true
		if streams.IsInputTerminal() {
			fmt.Fprintln(streams.ErrOut, "reading paths from stdin, one per line; end with Ctrl-D")
		}
		sc := bufio.NewScanner(streams.In)
		for sc.Scan() && len(paths) <= maxMatchPaths {
			// ScanLines already drops a trailing "\r".
			if line := sc.Text(); strings.TrimSpace(line) != "" {
				paths = append(paths, line)
			}
		}
		if err := sc.Err(); err != nil {
			if errors.Is(err, bufio.ErrTooLong) {
				return nil, exitcode.Newf(exitcode.Usage, "reading paths from stdin: a line is longer than 64 KB")
			}
			return nil, exitcode.Newf(exitcode.Error, "reading paths from stdin: %v", err)
		}
	}
	return paths, nil
}

func renderMatchPaths(w io.Writer, d matchPathsDTO) error {
	if len(d.Matches) == 0 {
		if _, err := fmt.Fprintln(w, "no matching nodes"); err != nil {
			return err
		}
	} else {
		t := output.NewTable(w, "LOC", "NAME", "URN", "PATTERNS", "INHERITED FROM")
		for _, m := range d.Matches {
			from := "-"
			if m.InheritedFrom != nil {
				from = m.InheritedFrom.AgentURN
			}
			t.Row(output.SafeCell(m.Loc), output.SafeCell(m.Name), output.SafeCell(m.URN), output.SafeCell(strings.Join(m.Patterns, ", ")), output.SafeCell(from))
		}
		if err := t.Flush(); err != nil {
			return err
		}
	}
	if len(d.Skipped) == 0 {
		return nil
	}
	if _, err := fmt.Fprintf(w, "\nskipped, unusable patterns (%d):\n", len(d.Skipped)); err != nil {
		return err
	}
	for _, s := range d.Skipped {
		if _, err := fmt.Fprintf(w, "  %s: %s\n", output.SafeCell(s.Loc), output.SafeCell(s.Reason)); err != nil {
			return err
		}
	}
	return nil
}
