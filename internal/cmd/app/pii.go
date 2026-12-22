package app

// `amalit app pii list|set|reviewers list|reviewers set|record` (hadron-cli#3979,
// hadron-server#6321): an App's personal-data access list, the people it names to
// read the access record, and the record itself. The harness hook that writes the
// record is `team session record-pii-access` (cli#3792).
//
// The governing rule is the drafted pii-access-record spec (the corpus has no
// citation for it yet): writing the list, naming the reviewers and reading the record are
// a person's own acts, never a worker's, not even when its holder tells it to. A
// worker running this CLI on its holder's login is the holder to the server unless
// the request carries its session, so every command here but `list` SENDS the bound
// worktree's worker session (cmdutil.PersonOnlyWriteSession, the Agent-management
// writes' resolver) and lets the server refuse. A binding that cannot be trusted
// stops the command before any request; outside a bound worktree nothing is sent and
// the person acts as themselves. `list` is open to a worker session, with or without
// one, because the hook matches against it.
//
// Eligibility of a reviewer and every limit on the list are the server's: the CLI
// carries no rule of its own for them, so a server change (hadron-server#6737)
// reaches this client as a refusal it already shows.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

const (
	piiSessionSubject = "an App's personal-data access list, reviewers or record"
	piiSessionRemedy  = "These are a person's own acts: run it outside a worker's worktree to act as yourself"
	piiBoundRecovery  = "Run it outside a bound worktree to act as yourself"
	// maxPiiFileBytes bounds --file: a list is at most 200 short entries.
	maxPiiFileBytes = 1 << 20
	piiPageMax      = 200
)

type piiEntryDTO struct {
	Kind    string `json:"kind"`
	Pattern string `json:"pattern"`
}

type piiListDTO struct {
	Revision int           `json:"revision"`
	Entries  []piiEntryDTO `json:"entries"`
}

type piiReviewerDTO struct {
	UserID string `json:"userId"`
	// Name is null when the person has no name or the caller may not see it.
	Name *string `json:"name"`
}

type piiReviewersDTO struct {
	Reviewers []piiReviewerDTO `json:"reviewers"`
}

type piiActorDTO struct {
	ID     string  `json:"id"`
	Kind   string  `json:"kind"`
	Name   *string `json:"name"`
	Erased bool    `json:"erased"`
}

type piiRecordDTO struct {
	ID              string        `json:"id"`
	Kind            string        `json:"kind"`
	RecordedAt      string        `json:"recordedAt"`
	Actor           *piiActorDTO  `json:"actor"`
	ToolName        *string       `json:"toolName"`
	Harness         *string       `json:"harness"`
	Path            *string       `json:"path"`
	SessionID       *string       `json:"sessionId"`
	ListRevision    *int          `json:"listRevision"`
	MissedCount     *int          `json:"missedCount"`
	GapFirstAt      *string       `json:"gapFirstAt"`
	GapLastAt       *string       `json:"gapLastAt"`
	Entries         []piiEntryDTO `json:"entries"`
	ReviewerUserIDs []string      `json:"reviewerUserIds"`
}

type piiRecordPageDTO struct {
	HasMore   bool           `json:"hasMore"`
	EndCursor *string        `json:"endCursor"`
	Items     []piiRecordDTO `json:"items"`
}

func newCmdPii(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pii",
		Short: "Read and set an App's personal-data access list, its reviewers and its access record",
		Long: `An App's managers list the file paths and tools that hold personal data. When an
agent harness's hook observes a read of a listed path or a run of a listed tool,
it posts one row to the App's append-only access record, kept 13 months. The
managers, and the security reviewers they name, read that record (for a deleted or
uninstalled App the readers differ: see ` + "`pii record --help`" + `). The record holds
no file content.

The record shows what the hooks observed and could post. It is not a complete
audit: a harness with no hook is not covered, a shell command that reads a listed
file is not recorded, a directory with no bound worker session records nothing,
and a post that fails is retried only by a later hook call. A gap row can report
the misses when it is delivered, but some misses may not be represented at all.

  pii list <app>                 the watched paths and tools, and the list's revision
  pii set <app> --file <path>    replace the whole list
  pii reviewers list <app>       who may read the record (besides the managers)
  pii reviewers set <app> ...    replace the whole set of reviewers
  pii record <app>               read the record, newest first, in pages
  pii deleted                    deleted Apps that still have a record

Writing the list, naming the reviewers and reading the record are a person's own
acts, never a worker's, not even when its holder tells it to. Run them outside a
worker's worktree. In a bound worktree these commands send the worker session and
the server refuses it, as APP_NOT_FOUND (the answer for an App the caller cannot
see). ` + "`list`" + ` is open to workers, because the hook matches against it.

Pass an App ID, hrn:app:<root>:<slug>, or the <root>:<slug> short form. For a
deleted App, ` + "`record`" + ` takes its App ID, as ` + "`pii deleted`" + ` lists it;
` + "`list`, `set`" + ` and ` + "`reviewers`" + ` do not work on a deleted App.`,
	}
	cmd.AddCommand(newCmdPiiList(f), newCmdPiiSet(f), newCmdPiiReviewers(f), newCmdPiiRecord(f), newCmdPiiDeleted(f))
	return cmd
}

// piiContext resolves this worktree's worker session for a command that is a
// person's own act, before any request, and returns the guard to call right
// before the request. sent says whether the session rides on the request, so a
// refusal can say why the App looks missing.
func piiContext(ctx context.Context, f *cmdutil.Factory) (cmdutil.WorkerWriteContext, error) {
	return cmdutil.PersonOnlyWriteSession(ctx, f, piiSessionSubject, piiSessionRemedy, piiBoundRecovery)
}

// piiNoReply: the server answered without the field the operation selects. Nothing
// is shown, because an empty list or record would read as a fact about the App.
func piiNoReply() error {
	return exitcode.Newf(exitcode.Unavailable, "the server's reply held no data for this request; nothing is shown")
}

func piiAppRef(args []string) (string, error) {
	return requiredReadAppRef(args[0])
}

// piiError maps a server refusal. Each code the gate names is said in words, the
// server's own text kept. APP_NOT_FOUND is the server's answer to a worker
// session, and is the same as for a missing App, so when the request carried a
// session the CLI adds why.
func piiError(err error, sessionSent bool) error {
	mapped := api.MapErrorKeepingCode(err)
	var extra string
	switch {
	case api.HasErrorCode(err, "PII_ACCESS_LIST_EMPTY"):
		extra = "An App's list can be shortened but can never be emptied: keep at least one entry."
	case api.HasErrorCode(err, "PII_ACCESS_LIST_TOO_LARGE"):
		extra = "A list holds at most 200 entries and 32,768 characters of patterns together."
	case api.HasErrorCode(err, "PII_ACCESS_PATTERN_INVALID"):
		extra = "An entry's pattern is not valid: a path pattern is at most 1,024 characters and a tool name at most 128; * matches within one segment, ** any number of whole segments, ? one character; no braces, classes, negation or escapes."
	case api.HasErrorCode(err, "SECURITY_REVIEWER_NOT_ELIGIBLE"):
		extra = "That person cannot be named a reviewer for this App. The server gives one answer for an outsider, a former member or an unknown person."
	case sessionSent && api.HasErrorCode(err, "APP_NOT_FOUND"):
		extra = "This is the server's answer to a worker session. The list, the reviewers and the record are a person's own acts: run this outside the worker's worktree."
	}
	if extra == "" {
		return mapped
	}
	return api.WithServerCode(exitcode.Newf(exitcode.FromError(mapped), "%s\n%s", mapped.Error(), extra), err)
}

func newCmdPiiList(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "list <app-ref>",
		Aliases: []string{"ls"},
		Short:   "Show an App's personal-data access list",
		Long: `Show the paths and tools an App's managers watch, and the list's revision. An App
with no list has revision 0 and no entries: it records nothing.

--json is {"revision", "entries": [{"kind": "PATH"|"TOOL", "pattern"}]}.

This read is open to every participant and worker session of the App, because
the hook matches against it. Pass an App ID, hrn:app:<root>:<slug>, or the
<root>:<slug> short form.`,
		Example: `  amalit app pii list acme.com:support
  amalit app pii list acme.com:support --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := piiAppRef(args)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.AppPiiAccessList(cmd.Context(), client, ref)
			if err != nil {
				return piiError(err, false)
			}
			if resp.AppPiiAccessList == nil {
				return piiNoReply()
			}
			dto := piiListDTO{Revision: resp.AppPiiAccessList.Revision, Entries: []piiEntryDTO{}}
			for _, e := range resp.AppPiiAccessList.Entries {
				if e != nil {
					dto.Entries = append(dto.Entries, piiEntryDTO{Kind: string(e.Kind), Pattern: e.Pattern})
				}
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writePiiList(w, dto) })
		},
	}
}

func writePiiList(w io.Writer, dto piiListDTO) error {
	_, _ = fmt.Fprintf(w, "revision %d, %d entries\n", dto.Revision, len(dto.Entries))
	if len(dto.Entries) == 0 {
		return nil
	}
	table := output.NewTable(w, "KIND", "PATTERN")
	for _, e := range dto.Entries {
		table.Row(e.Kind, output.SafeCell(e.Pattern))
	}
	return table.Flush()
}

func newCmdPiiSet(f *cmdutil.Factory) *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "set <app-ref> --file <path>|-",
		Short: "Replace an App's whole personal-data access list",
		Long: `Replace the App's whole list with the entries in --file (or "-" for stdin): one JSON
array of {"kind": "PATH"|"TOOL", "pattern": "..."}. A PATH pattern is a glob
(* within one segment, ** any number of whole segments, ? one character); a TOOL
entry is a tool name, and the hadron_ and amalit_ spellings of a Hadron tool
count as one, until the alias window ends (when every client repo has shipped the
rename): hadron_get_node matches a call to amalit_get_node, and the other way
round. The MCP server segment of mcp__<server>__<tool> is not normalised today, so
mcp__hadron__x and mcp__amalit__x are different tools. The server checks the syntax and
the limits (1 to 200 entries) and says which one failed.

This replaces the whole list. There is no expected revision, so the last save
wins: read it first with ` + "`pii list`" + `, and put back what you keep. Each replace is
itself a row of the record, holding the whole new list. A list can be shortened
but never emptied.

Only a person who manages the App writes the list. It is refused from a worker
session; run it outside a worker's worktree. Prints the stored list: --json is
{"revision", "entries"}.`,
		Example: `  amalit app pii set acme.com:support --file pii.json
  echo '[{"kind":"PATH","pattern":"customers/**"},{"kind":"TOOL","pattern":"Read"}]' | amalit app pii set acme.com:support --file -`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := piiAppRef(args)
			if err != nil {
				return err
			}
			if file == "" {
				return exitcode.Newf(exitcode.Usage, "--file is required: a JSON array of {\"kind\", \"pattern\"} entries, or - for stdin")
			}
			entries, err := readPiiEntries(f, file)
			if err != nil {
				return err
			}
			guard, err := piiContext(cmd.Context(), f)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(f.IOStreams.ErrOut, "This replaces the whole list for the App; there is no expected revision, so the last save wins. A list can be shortened but never emptied.")
			ctx, err := guard(cmd.Context())
			if err != nil {
				return err
			}
			resp, err := gen.SetAppPiiAccessList(ctx, client, ref, entries)
			if err != nil {
				return piiError(err, api.SessionIn(ctx) != "")
			}
			if resp.SetAppPiiAccessList == nil {
				return piiNoReply()
			}
			dto := piiListDTO{Revision: resp.SetAppPiiAccessList.Revision, Entries: []piiEntryDTO{}}
			for _, e := range resp.SetAppPiiAccessList.Entries {
				if e != nil {
					dto.Entries = append(dto.Entries, piiEntryDTO{Kind: string(e.Kind), Pattern: e.Pattern})
				}
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writePiiList(w, dto) })
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "a JSON array of {\"kind\": \"PATH\"|\"TOOL\", \"pattern\"} entries replacing the whole list; - reads stdin")
	return cmd
}

// readPiiEntries reads the replacement list: exactly one JSON array of entries
// with a kind of PATH or TOOL and a non-empty pattern. Anything else is a usage
// error before any request (a loud refusal, not a permissive parse); the limits and
// the pattern syntax stay the server's.
func readPiiEntries(f *cmdutil.Factory, path string) ([]*gen.PiiAccessListEntryInput, error) {
	var r io.Reader
	if path == "-" {
		r = f.IOStreams.In
	} else {
		fh, err := os.Open(path)
		if err != nil {
			return nil, exitcode.Newf(exitcode.Usage, "cannot read --file")
		}
		defer func() { _ = fh.Close() }()
		r = fh
	}
	data, err := io.ReadAll(io.LimitReader(r, maxPiiFileBytes+1))
	if err != nil {
		return nil, exitcode.Newf(exitcode.Usage, "cannot read --file")
	}
	if len(data) > maxPiiFileBytes {
		return nil, exitcode.Newf(exitcode.Usage, "--file is larger than %d bytes", maxPiiFileBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw []struct {
		Kind    *string `json:"kind"`
		Pattern *string `json:"pattern"`
	}
	if err := dec.Decode(&raw); err != nil {
		return nil, exitcode.Newf(exitcode.Usage, "--file must be one JSON array of {\"kind\": \"PATH\"|\"TOOL\", \"pattern\"} entries: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, exitcode.Newf(exitcode.Usage, "--file must hold exactly one JSON array, with nothing after it")
	}
	if raw == nil {
		return nil, exitcode.Newf(exitcode.Usage, "--file must be a JSON array, not null")
	}
	if len(raw) == 0 {
		// The generated input drops an empty list from the request, so the server would
		// answer with a schema error instead of its own words; the refusal is the same.
		return nil, exitcode.Newf(exitcode.Usage, "--file holds no entries: a list can be shortened but can never be emptied; keep at least one entry")
	}
	out := make([]*gen.PiiAccessListEntryInput, 0, len(raw))
	for i, e := range raw {
		if e.Kind == nil || e.Pattern == nil {
			return nil, exitcode.Newf(exitcode.Usage, "--file entry %d needs both \"kind\" and \"pattern\"", i+1)
		}
		var kind gen.PiiAccessListEntryKind
		switch *e.Kind {
		case "PATH":
			kind = gen.PiiAccessListEntryKindPath
		case "TOOL":
			kind = gen.PiiAccessListEntryKindTool
		default:
			return nil, exitcode.Newf(exitcode.Usage, "--file entry %d: kind must be exactly PATH or TOOL, got %q", i+1, *e.Kind)
		}
		if *e.Pattern == "" {
			return nil, exitcode.Newf(exitcode.Usage, "--file entry %d: pattern is empty", i+1)
		}
		out = append(out, &gen.PiiAccessListEntryInput{Kind: kind, Pattern: *e.Pattern})
	}
	return out, nil
}

func newCmdPiiReviewers(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reviewers",
		Short: "Show or replace who may read an App's access record",
		Long: `The security reviewers an App's managers name may read its access record, besides
the managers, while the App is live and installed. Only managers see who is
named. Naming is a person's own act: it is refused from a worker session, so run
it outside a worker's worktree.`,
	}
	cmd.AddCommand(newCmdPiiReviewersList(f), newCmdPiiReviewersSet(f))
	return cmd
}

func writePiiReviewers(w io.Writer, dto piiReviewersDTO) error {
	if len(dto.Reviewers) == 0 {
		_, _ = fmt.Fprintln(w, "no reviewers named")
		return nil
	}
	table := output.NewTable(w, "USER", "NAME")
	for _, r := range dto.Reviewers {
		table.Row(output.SafeCell(r.UserID), derefStr(r.Name))
	}
	return table.Flush()
}

func newCmdPiiReviewersList(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "list <app-ref>",
		Aliases: []string{"ls"},
		Short:   "Show the reviewers an App's managers named",
		Long: `Show who the App's managers named to read its access record. --json is
{"reviewers": [{"userId", "name"}]} (name is null when the person has no name
or you may not see it); no reviewers is [].

Only a person who manages the App sees this. It is refused from a worker
session, so a bound worktree sends its session and the server answers
APP_NOT_FOUND; run it outside the worker's worktree.`,
		Example: `  amalit app pii reviewers list acme.com:support`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := piiAppRef(args)
			if err != nil {
				return err
			}
			guard, err := piiContext(cmd.Context(), f)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			ctx, err := guard(cmd.Context())
			if err != nil {
				return err
			}
			resp, err := gen.AppSecurityReviewers(ctx, client, ref)
			if err != nil {
				return piiError(err, api.SessionIn(ctx) != "")
			}
			dto := piiReviewersDTO{Reviewers: []piiReviewerDTO{}}
			for _, r := range resp.AppSecurityReviewers {
				if r == nil {
					continue
				}
				dto.Reviewers = append(dto.Reviewers, piiReviewerDTO{UserID: r.UserId, Name: r.Name})
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writePiiReviewers(w, dto) })
		},
	}
}

func newCmdPiiReviewersSet(f *cmdutil.Factory) *cobra.Command {
	var users []string
	var none bool
	cmd := &cobra.Command{
		Use:   "set <app-ref> (--user <ref> ... | --none)",
		Short: "Replace the whole set of reviewers an App names",
		Long: `Replace the App's whole set of security reviewers with the people named by --user
(repeat it), or with nobody (--none). This replaces the whole set; there is no
expected revision, so the last save wins: read it first with ` + "`pii reviewers list`" + `.
Each replace is itself a row of the record. At most 20 people.

Who may be named is the server's rule; a person it does not accept is refused as
SECURITY_REVIEWER_NOT_ELIGIBLE, with one answer for an outsider, a former member
or an unknown person. It is asked again at every read, so a reviewer who has left
reads nothing even while still named.

Naming is a person's own act: it is refused from a worker session. Run it outside
a worker's worktree. Prints the stored set: --json is {"reviewers": [...]}.`,
		Example: `  amalit app pii reviewers set acme.com:support --user usr_123 --user usr_456
  amalit app pii reviewers set acme.com:support --none`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := piiAppRef(args)
			if err != nil {
				return err
			}
			refs, err := piiUserRefs(users, none)
			if err != nil {
				return err
			}
			guard, err := piiContext(cmd.Context(), f)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(f.IOStreams.ErrOut, "This replaces the whole set of reviewers; there is no expected revision, so the last save wins.")
			ctx, err := guard(cmd.Context())
			if err != nil {
				return err
			}
			resp, err := gen.SetAppSecurityReviewers(ctx, client, ref, refs)
			if err != nil {
				return piiError(err, api.SessionIn(ctx) != "")
			}
			dto := piiReviewersDTO{Reviewers: []piiReviewerDTO{}}
			for _, r := range resp.SetAppSecurityReviewers {
				if r == nil {
					continue
				}
				dto.Reviewers = append(dto.Reviewers, piiReviewerDTO{UserID: r.UserId, Name: r.Name})
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writePiiReviewers(w, dto) })
		},
	}
	cmd.Flags().StringArrayVar(&users, "user", nil, "a person to name as a reviewer (repeat for several); replaces the whole set")
	cmd.Flags().BoolVar(&none, "none", false, "name nobody: clear the set of reviewers")
	return cmd
}

// piiUserRefs is the replacement set: the --user values, or nobody for --none.
// Naming neither, both, a blank value or the same person twice is a usage error
// before any request: an empty replace must be asked for, never an accident.
func piiUserRefs(users []string, none bool) ([]string, error) {
	switch {
	case none && len(users) > 0:
		return nil, exitcode.Newf(exitcode.Usage, "--none and --user are exclusive: name the reviewers, or name nobody")
	case !none && len(users) == 0:
		return nil, exitcode.Newf(exitcode.Usage, "name the reviewers with --user (repeat it), or pass --none to name nobody")
	}
	refs := make([]string, 0, len(users))
	seen := map[string]bool{}
	for _, u := range users {
		u = strings.TrimSpace(u)
		if u == "" {
			return nil, exitcode.Newf(exitcode.Usage, "--user was given a blank value")
		}
		if seen[u] {
			return nil, exitcode.Newf(exitcode.Usage, "--user names %q twice", u)
		}
		seen[u] = true
		refs = append(refs, u)
	}
	return refs, nil
}

func newCmdPiiRecord(f *cmdutil.Factory) *cobra.Command {
	var limit int
	var after string
	cmd := &cobra.Command{
		Use:   "record <app-ref>",
		Short: "Read an App's personal-data access record, newest first",
		Long: `Read one page of the App's access record, newest first: 20 rows by default, at
most 200 (--limit). Rows are accesses a harness recorded, gaps (accesses a hook
could not post, with a count and a time range), and changes to the list or the
reviewers.

--json is {"hasMore", "endCursor", "items": [...]}. When hasMore is true, pass
endCursor as --after for the next page.

A page is never a complete audit. A row still being written while you page can
land above your cursor, and your later pages leave it out; so a complete read
starts again from the top, and the newest row seen is not a mark that everything
before it has been read.

The managers of a live App and the reviewers it named read its record. Once the
App is deleted, or while it is uninstalled, only an ADMIN or OWNER of its
organization, or the person who owned or owns it, reads it: pass the App ID, not
a URN, which may name a newer App (` + "`pii deleted`" + ` lists deleted ones).

Reading is refused from a worker session (and so from a bound worktree, as
APP_NOT_FOUND); run it outside a worker's worktree.`,
		Example: `  amalit app pii record acme.com:support
  amalit app pii record acme.com:support --limit 100 --json
  amalit app pii record acme.com:support --after <endCursor>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := piiAppRef(args)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("limit") && (limit < 1 || limit > piiPageMax) {
				return exitcode.Newf(exitcode.Usage, "--limit must be from 1 to %d", piiPageMax)
			}
			if cmd.Flags().Changed("after") && strings.TrimSpace(after) == "" {
				return exitcode.Newf(exitcode.Usage, "--after was given a blank value; pass the endCursor of the previous page")
			}
			guard, err := piiContext(cmd.Context(), f)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			ctx, err := guard(cmd.Context())
			if err != nil {
				return err
			}
			var afterArg *string
			if cmd.Flags().Changed("after") {
				afterArg = &after
			}
			var limitArg *int
			if cmd.Flags().Changed("limit") {
				limitArg = &limit
			}
			resp, err := gen.PiiAccessRecords(ctx, client, ref, afterArg, limitArg)
			if err != nil {
				return piiError(err, api.SessionIn(ctx) != "")
			}
			if resp.PiiAccessRecords == nil {
				return piiNoReply()
			}
			page := piiRecordPageDTO{HasMore: resp.PiiAccessRecords.HasMore, EndCursor: resp.PiiAccessRecords.EndCursor, Items: []piiRecordDTO{}}
			for _, it := range resp.PiiAccessRecords.Items {
				if it == nil {
					continue
				}
				d := piiRecordDTO{
					ID: it.Id, Kind: string(it.Kind), RecordedAt: it.RecordedAt,
					ToolName: it.ToolName, Harness: it.Harness, Path: it.Path, SessionID: it.SessionId,
					ListRevision: it.ListRevision, MissedCount: it.MissedCount, GapFirstAt: it.GapFirstAt, GapLastAt: it.GapLastAt,
					ReviewerUserIDs: it.ReviewerUserIds,
				}
				if it.Actor != nil {
					d.Actor = &piiActorDTO{ID: it.Actor.Id, Kind: string(it.Actor.Kind), Name: it.Actor.Name, Erased: it.Actor.Erased}
				}
				if it.Entries != nil {
					d.Entries = []piiEntryDTO{}
					for _, e := range it.Entries {
						if e != nil {
							d.Entries = append(d.Entries, piiEntryDTO{Kind: string(e.Kind), Pattern: e.Pattern})
						}
					}
				}
				page.Items = append(page.Items, d)
			}
			if page.HasMore && page.EndCursor != nil {
				_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "More rows follow: amalit app pii record %s --after %s\nThis is not a complete audit: a row still being written can land above a cursor and be left out of later pages. Start again from the top for a complete read.\n", piiQuote(args[0]), piiQuote(*page.EndCursor))
			}
			return output.Write(f.IOStreams, f.JSON, page, func(w io.Writer) error { return writePiiRecord(w, page) })
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "rows per page, 1 to 200 (omitted: the server's default, 20)")
	cmd.Flags().StringVar(&after, "after", "", "continue from the endCursor of the previous page (omitted: the newest rows)")
	return cmd
}

// piiQuote makes a value safe to paste into a shell: bare when it is plain, else
// single-quoted, and never carrying a terminal control character.
func piiQuote(v string) string {
	v = output.SafeCell(v)
	if v != "" && strings.Trim(v, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.:/=@%+,-") == "" {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func derefStr(s *string) string {
	if s == nil {
		return "-"
	}
	return output.SafeCell(*s)
}

func writePiiRecord(w io.Writer, page piiRecordPageDTO) error {
	if len(page.Items) == 0 {
		_, _ = fmt.Fprintln(w, "no rows on this page")
		return nil
	}
	table := output.NewTable(w, "TIME", "KIND", "ACTOR", "TOOL", "PATH / DETAIL", "SESSION", "LIST REV")
	for _, r := range page.Items {
		actor := "-"
		if r.Actor != nil {
			// A null name is not an erased account (hadron-server#6837): only
			// `erased` says the account or worker is gone. Otherwise the person
			// has no name, or the caller may not see it, so show the id.
			var name string
			switch {
			case r.Actor.Erased:
				name = "(erased)"
			case r.Actor.Name != nil:
				name = output.SafeCell(*r.Actor.Name)
			default:
				name = output.SafeCell(r.Actor.ID)
			}
			actor = name + " (" + r.Actor.Kind + ")"
		}
		detail := derefStr(r.Path)
		switch r.Kind {
		case "GAP":
			detail = fmt.Sprintf("%d missed, %s to %s", deref0(r.MissedCount), derefStr(r.GapFirstAt), derefStr(r.GapLastAt))
		case "LIST_CHANGE":
			detail = fmt.Sprintf("list replaced, %d entries", len(r.Entries))
		case "REVIEWERS_CHANGE":
			detail = fmt.Sprintf("reviewers replaced, %d named", len(r.ReviewerUserIDs))
		}
		rev := "-"
		if r.ListRevision != nil {
			rev = fmt.Sprint(*r.ListRevision)
		}
		table.Row(output.SafeCell(r.RecordedAt), r.Kind, actor, derefStr(r.ToolName), detail, derefStr(r.SessionID), rev)
	}
	return table.Flush()
}

func deref0(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}
