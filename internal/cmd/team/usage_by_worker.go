package team

// `team usage show --by-worker` (amalit-cli#4387): a VIEW of the server's accountUseByWorker
// (amalit-server#7987, built in #8139): where an App's use went, grouped by account, worker and task.
// The grouping, the order, the attribution and its two limits are the server's; nothing here
// re-groups, re-orders or infers a task. A null part stays null and a row with no task is shown
// as it is (taskAmbiguousEvents counts the use of a worker that held several tasks), never given one.

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

// defaultUseWindow is how far back --by-worker looks when --since is not given. The server allows at most 31 days.
const defaultUseWindow = 7 * 24 * time.Hour

// byWorkerPageSize is the largest page the server allows (1 to 200).
const byWorkerPageSize = 200

type useWorkerDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type useTaskDTO struct {
	ID     string  `json:"id"`
	Handle *string `json:"handle"`
	Title  string  `json:"title"`
}

// useRowDTO is one group, field for field the server's AccountUseRow. A part the server leaves null is null.
type useRowDTO struct {
	Account             *string       `json:"account"`
	Worker              *useWorkerDTO `json:"worker"`
	Task                *useTaskDTO   `json:"task"`
	Events              int           `json:"events"`
	TaskAmbiguousEvents int           `json:"taskAmbiguousEvents"`
	TokensIn            string        `json:"tokensIn"`
	TokensOut           string        `json:"tokensOut"`
}

type useByWorkerDTO struct {
	App string `json:"app"`
	// From and To are the window asked for; Since is the start of the App's earliest session that recorded
	// an account (null when none has): use before it carries no account.
	From  string      `json:"from"`
	To    string      `json:"to"`
	Since *string     `json:"since"`
	Rows  []useRowDTO `json:"rows"`
}

// parseUseSince reads --since: an RFC 3339 time, or a duration back from now (7d, 48h, 90m).
func parseUseSince(s string, now time.Time) (time.Time, error) {
	bad := exitcode.Newf(exitcode.Usage, "--since must be an RFC 3339 time (2026-12-01T00:00:00Z) or a duration back from now such as 7d, 48h or 90m")
	if s == "" {
		return now.Add(-defaultUseWindow), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	var d time.Duration
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n > 3650 { // far past the server's 31 days; refuses an overflow rather than wrapping
			return time.Time{}, bad
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil {
			return time.Time{}, bad
		}
	}
	if d <= 0 {
		return time.Time{}, bad
	}
	return now.Add(-d), nil
}

func runUsageByWorker(cmd *cobra.Command, f *cmdutil.Factory, since, account, worker string) error {
	for _, name := range []string{"config", "memory", "limit"} {
		if cmd.Flags().Changed(name) {
			return exitcode.Newf(exitcode.Usage, "--%s reads the recorded account-usage objects; --by-worker reads the App's attributed use: use one or the other", name)
		}
	}
	// An ordered slice, not a map: with both empty the error names --account, every time (cli#4469).
	for _, fl := range []struct{ name, v string }{{"account", account}, {"worker", worker}} {
		if cmd.Flags().Changed(fl.name) && strings.TrimSpace(fl.v) == "" {
			return exitcode.Newf(exitcode.Usage, "--%s must not be empty; omit it for no filter", fl.name)
		}
	}
	ctx := cmd.Context()
	now := usageNow().UTC()
	from, err := parseUseSince(since, now)
	if err != nil {
		return err
	}
	b, err := readBindingOrNilWithApp(ctx, f)
	if err != nil {
		return err
	}
	scope, err := resolveTeamAppScope(ctx, f, b)
	if err != nil {
		return err
	}
	if scope.Ref == "" {
		return exitcode.Newf(exitcode.Usage, "no team App: pass --app, set an App context, or bind a worker session")
	}
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	dto := useByWorkerDTO{App: scope.Ref, From: from.Format(time.RFC3339), To: now.Format(time.RFC3339), Rows: []useRowDTO{}}
	var acct, wrk, after *string
	if account != "" {
		acct = &account
	}
	if worker != "" {
		wrk = &worker
	}
	first := byWorkerPageSize
	seen := map[string]bool{}
	nulls := 0
	for {
		resp, err := gen.AccountUseByWorker(ctx, client, scope.Ref, dto.From, dto.To, acct, wrk, &first, after)
		if err != nil {
			return mapTooOld(err, "accountUseByWorker", "this hadron-server is too old to show attributed account use (no accountUseByWorker field; needs amalit-server #8139) — upgrade the server")
		}
		page := resp.AccountUseByWorker
		if page == nil {
			return exitcode.Newf(exitcode.Error, "server returned no account-use answer")
		}
		dto.Since = page.Since
		for _, r := range page.Rows {
			if r == nil {
				// A row the server sent as null is use we cannot show; dropping it would under-count without a word (cli#4469).
				nulls++
				continue
			}
			dto.Rows = append(dto.Rows, useRowFrom(*r))
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		if seen[*page.NextCursor] {
			return exitcode.Newf(exitcode.Error, "the server repeated a page cursor; stopping with %d rows read", len(dto.Rows))
		}
		seen[*page.NextCursor] = true
		after = page.NextCursor
	}
	if nulls > 0 {
		return exitcode.Newf(exitcode.Error, "the server returned %d empty row(s) in the answer; refusing to show a count that would be short", nulls)
	}
	if !f.JSON {
		if err := useSinceNote(f.IOStreams.ErrOut, dto, from); err != nil {
			return err
		}
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		t := output.NewTable(w, "ACCOUNT", "WORKER", "TASK", "EVENTS", "AMBIGUOUS", "TOKENS IN", "TOKENS OUT")
		for _, r := range dto.Rows {
			t.Row(dashStr(r.Account), useWorkerCell(r.Worker), useTaskCell(r.Task), strconv.Itoa(r.Events), strconv.Itoa(r.TaskAmbiguousEvents), output.SafeCell(r.TokensIn), output.SafeCell(r.TokensOut))
		}
		return t.Flush()
	})
}

func useRowFrom(r gen.AccountUseByWorkerAccountUseByWorkerAccountUseByWorkerPageRowsAccountUseRow) useRowDTO {
	row := useRowDTO{Account: r.Account, Events: r.Events, TaskAmbiguousEvents: r.TaskAmbiguousEvents, TokensIn: r.TokensIn, TokensOut: r.TokensOut}
	if r.Worker != nil {
		row.Worker = &useWorkerDTO{ID: r.Worker.Id, Name: r.Worker.Name}
	}
	if r.Task != nil {
		row.Task = &useTaskDTO{ID: r.Task.Id, Handle: r.Task.Handle, Title: r.Task.Title}
	}
	return row
}

// useSinceNote says what a window that starts before the first recorded account means: the account is
// recorded on the session at its start and never backfilled, so earlier use has none.
func useSinceNote(w io.Writer, d useByWorkerDTO, from time.Time) error {
	if d.Since == nil {
		_, err := fmt.Fprintln(w, "note: no session of this App has recorded an account yet, so every row has no account")
		return err
	}
	if s, err := time.Parse(time.RFC3339, *d.Since); err == nil && from.Before(s) {
		_, err := fmt.Fprintf(w, "note: no account was recorded before %s; use before it is shown with no account\n", output.SafeCell(*d.Since))
		return err
	}
	return nil
}

func dashStr(s *string) string {
	if s == nil || *s == "" {
		return "—"
	}
	return output.SafeCell(*s)
}

func useWorkerCell(w *useWorkerDTO) string {
	if w == nil {
		return "—"
	}
	return output.SafeCell(w.Name)
}

// useTaskCell is the task's handle (else its title); a row with no task is a dash, not a guess.
func useTaskCell(t *useTaskDTO) string {
	if t == nil {
		return "—"
	}
	if t.Handle != nil && *t.Handle != "" {
		return output.SafeCell(*t.Handle)
	}
	return output.SafeCell(t.Title)
}
