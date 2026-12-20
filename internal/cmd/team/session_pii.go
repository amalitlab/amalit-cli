package team

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/piihook"
)

// piiPayloadLimit bounds the pre-tool JSON: a Write carries the whole file.
const piiPayloadLimit = 64 << 20

func newCmdSessionRecordPIIAccess(f *cmdutil.Factory) *cobra.Command {
	var tool string
	cmd := &cobra.Command{
		Use:   "record-pii-access --tool claude|codex",
		Short: "Record a tool call that touches listed personal data (pre-tool hook entry)",
		Long: `The pre-tool hook that ` + "`team session install-pii-hook`" + ` installs. You do not
run it by hand. The tool pipes its pre-tool JSON on stdin before each call.

If the call names a path or a tool on the App's personal-data access list, the
hook posts one record for each: the tool, the harness, this worktree's session,
the path as it was matched, and the list revision. It never sends file content,
a command, or any other argument. A path inside the worktree is matched and
recorded relative to its root; a path outside it is absolute.

Covered: Read, Edit, Write, MultiEdit and NotebookEdit in Claude Code; apply_patch
(also when a Codex shell command starts with it, after an optional cd) and view_image
in Codex; and any tool the list names. NOT covered: any other shell command that reads or writes a listed file.

The list is read at the first call of a session and again once it is ` + fmt.Sprint(int(piihook.ListPoll.Minutes())) + ` minutes
old. With no list, or no session bound to this worktree, nothing is recorded, and
one line in the log says so. A record that cannot be posted waits in a private file
for up to ` + fmt.Sprint(int(piihook.MissedRowRetryWindow.Hours())) + ` hours and is sent by a later tool call; one more record then says how many
were late or lost, and from when to when.

It prints nothing and always exits 0: it never stops or changes the tool call. What
it could not do is in hadron-pii-access.log beside the session binding (in a worktree,
its git directory), without the path.`,
		Example: `  # what the installed hook runs
  amalit team session record-pii-access --tool claude >/dev/null 2>&1 || exit 0`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			in := f.IOStreams.In
			// Stdout and stderr of a pre-tool hook can reach the agent or decide the call.
			f.IOStreams.Out, f.IOStreams.ErrOut = io.Discard, io.Discard
			defer func() { _ = recover() }()
			recordPIIAccess(cmd.Context(), f, tool, in)
			return nil
		},
	}
	cmd.Flags().StringVar(&tool, "tool", "", "the tool that runs the hook: claude or codex")
	return cmd
}

func recordPIIAccess(ctx context.Context, f *cmdutil.Factory, tool string, in io.Reader) {
	if f.IOStreams.IsInputTerminal() {
		return
	}
	payload, err := io.ReadAll(io.LimitReader(in, piiPayloadLimit))
	if err != nil {
		return
	}
	// Claude Code runs a hook in the agent's current directory, which may be
	// another worker's worktree by now. Its project directory stays the launched one.
	if dir := os.Getenv("CLAUDE_PROJECT_DIR"); tool == "claude" && dir != "" {
		if err := os.Chdir(dir); err != nil {
			return
		}
	}
	call, err := piihook.ParseCall(tool, payload)
	dir, plain, b := piiBinding(ctx)
	server, serverErr := f.Server()
	switch {
	case err != nil:
		piihook.Notice(dir, "", "payload", "a pre-tool payload could not be read; that call was not checked")
		return
	case b == nil:
		piihook.Notice(dir, call.SessionID, "unbound", "no session is bound to this worktree; nothing is recorded")
		return
	case serverErr != nil || server == "" || b.Server != server:
		// Stricter than bindingServerMatches: a path is not sent on a guess.
		piihook.Notice(dir, b.SessionID, "server", "this worktree's session was started on another server than the current one, or one of them is not known; nothing is recorded")
		return
	}
	root, err := worktreeRoot(ctx, plain)
	if err != nil {
		piihook.Notice(dir, b.SessionID, "root", "this worktree's root could not be found; tool calls are not checked until it can be")
		return
	}
	if call.Cwd == "" {
		call.Cwd = root
	}
	client, clientErr := f.GraphQLClient()
	hook := piihook.Hook{
		Dir: dir, Root: root, Server: server, AppID: b.AppID, WorkerID: b.WorkerID, SessionID: b.SessionID,
		Harness: piiHarness(tool), Now: time.Now,
		List: func(ctx context.Context) (piihook.List, error) {
			if clientErr != nil {
				return piihook.List{}, &piihook.Refusal{Code: "no credential", Retry: true}
			}
			resp, err := gen.AppPiiAccessList(api.WithSession(ctx, b.SessionID), client, b.AppID)
			if err != nil {
				return piihook.List{}, piiRefusal(err)
			}
			if resp.AppPiiAccessList == nil {
				return piihook.List{}, &piihook.Refusal{Code: "no answer", Retry: true}
			}
			l := piihook.List{Revision: resp.AppPiiAccessList.Revision, Entries: []piihook.Entry{}}
			for _, e := range resp.AppPiiAccessList.Entries {
				if e != nil {
					l.Entries = append(l.Entries, piihook.Entry{Kind: string(e.Kind), Pattern: e.Pattern})
				}
			}
			return l, nil
		},
	}
	send := func(ctx context.Context, session string, entry gen.PiiAccessEntryInput) error {
		if clientErr != nil {
			return &piihook.Refusal{Code: "no credential", Retry: true}
		}
		entry.SessionId = &session
		resp, err := gen.RecordPiiAccess(api.WithSession(ctx, session), client, b.AppID, &entry)
		if err != nil {
			return piiRefusal(err)
		}
		if resp.RecordPiiAccess == nil || resp.RecordPiiAccess.Id == "" {
			return &piihook.Refusal{Code: "no receipt", Retry: true}
		}
		return nil
	}
	hook.Access = func(ctx context.Context, r piihook.Row) error {
		entry := gen.PiiAccessEntryInput{Kind: gen.PiiAccessEntryKindAccess, ToolName: &r.Tool, Harness: &r.Harness, ListRevision: &r.Revision}
		if r.Path != "" {
			entry.Path = &r.Path
		}
		return send(ctx, r.SessionID, entry)
	}
	hook.Gap = func(ctx context.Context, g piihook.Gap) error {
		first, last := g.First.UTC().Format(piiTime), g.Last.UTC().Format(piiTime)
		return send(ctx, g.SessionID, gen.PiiAccessEntryInput{Kind: gen.PiiAccessEntryKindGap, Harness: &g.Harness, MissedCount: &g.Count, GapFirstAt: &first, GapLastAt: &last})
	}
	hook.Record(ctx, call)
}

// piiTime is ISO UTC to the millisecond, what the server's DateTime holds.
const piiTime = "2006-01-02T15:04:05.000Z07:00"

// piiBinding is the bound session of the current directory and the directory
// of its file. With none, the directory is where the notice goes. plain says
// that git is not what names the root.
func piiBinding(ctx context.Context) (dir string, plain bool, b *binding) {
	loc, err := locateBinding(ctx, false)
	if err != nil {
		// A plain directory with no session has nowhere of its own.
		if dir, err = config.StateDir(); err == nil {
			err = os.MkdirAll(dir, 0o700)
		}
		if err != nil {
			return "", false, nil
		}
		return dir, false, nil
	}
	plain = loc.plain || os.Getenv(GitDirEnv) != ""
	b, err = readBindingAt(filepath.Join(loc.dir, bindingFileName))
	if err != nil || b == nil || b.SessionID == "" || b.AppID == "" {
		return loc.dir, plain, nil
	}
	return loc.dir, plain, b
}

// worktreeRoot is the current directory's worktree, or for a plain one the
// directory itself (that can be bound too). Git failing in a worktree is an
// error: paths judged from a directory that is not the root would be wrong.
func worktreeRoot(ctx context.Context, plain bool) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output()
	if root := strings.TrimSpace(string(out)); err == nil && root != "" {
		return filepath.FromSlash(root), nil
	}
	if plain {
		return os.Getwd()
	}
	return "", errors.New("git named no worktree root")
}

var harnessRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

// piiHarness is the launched family (glm and kimi run Claude Code), or the tool
// for a session nobody launched.
func piiHarness(tool string) string {
	if fam := os.Getenv(hostpoller.LaunchFamilyEnvVar); harnessRE.MatchString(fam) {
		return fam
	}
	return tool
}

var serverCodeRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// piiRefusal says whether a failed request can succeed later. It keeps the code
// alone: the message may repeat the path.
func piiRefusal(err error) error {
	code := api.ServerCodeOf(err)
	meta := api.RetryMetadata(err, code)
	after, _ := meta["retryAfterSeconds"].(float64)
	retryable, _ := meta["retryable"].(bool)
	r := &piihook.Refusal{Code: code, Retry: retryable}
	if after > 0 {
		r.After = time.Duration(min(after, 24*60*60) * float64(time.Second))
	}
	var httpErr *graphql.HTTPError
	isHTTP := errors.As(err, &httpErr)
	switch code {
	case "RATE_LIMITED", "INTERNAL_SERVER_ERROR", "UNAUTHENTICATED", "AUTH_STORE_BUSY":
		r.Retry = true
	case "":
		var local *exitcode.CodedError
		switch {
		case isHTTP:
			r.Code, r.Retry = fmt.Sprintf("HTTP %d", httpErr.StatusCode), true
		case errors.As(err, &local):
			// This CLI refused before sending: the session is another worktree's
			// than the terminal's (the foreign-binding guard).
			r.Code = "not sent by this CLI; is the session bound to another worktree than this terminal?"
		default:
			r.Code, r.Retry = "no answer", true
		}
	default:
		r.Retry = r.Retry || isHTTP && httpErr.StatusCode >= 500
		if !serverCodeRE.MatchString(code) {
			r.Code = "refused"
		}
	}
	return r
}

// piiHookInstallDTO is the --json shape of `session install-pii-hook`.
type piiHookInstallDTO struct {
	Tool    string `json:"tool"`
	File    string `json:"file"`
	Changed bool   `json:"changed"`
	// NeedsTrust: the tool runs the hook only once a person trusts it. Whether
	// that has been done is not known here.
	NeedsTrust bool `json:"needsTrust"`
}

func newCmdSessionInstallPIIHook(f *cmdutil.Factory) *cobra.Command {
	var tool, codexHome string
	cmd := &cobra.Command{
		Use:   "install-pii-hook [--tool claude|codex] [--codex-home <dir>]",
		Short: "Install the hook that records access to personal data",
		Long: `Add the pre-tool hook ` + "`team session record-pii-access`" + ` to the tool this worktree's
session runs in. Its help says what is recorded.

The host poller installs it for the Claude Code workers it launches (families claude,
glm and kimi). Run this command for a session you started by hand, and once for each
Codex home: the poller never changes one.

  claude  .claude/settings.local.json in this worktree, kept out of Git
  codex   hooks.json in the Codex home, for EVERY session that uses that home

It only adds: your other hooks and settings stay, and a second run changes nothing. It
refuses a file it cannot read as JSON, a file Git tracks, and a Codex home inside a Git
worktree.

CODEX NEEDS ONE MORE STEP. Codex runs a hook only after you trust it. Until then each
new Codex session on that home stops at a "Hooks need review" question before its first
prompt, and that includes every worker the poller launches there. Open codex and trust
the hook with /hooks straight after you run this.`,
		Example: `  amalit team session install-pii-hook
  amalit team session install-pii-hook --tool codex --codex-home ~/.codex`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			for name, value := range map[string]string{"tool": tool, "codex-home": codexHome} {
				if value == "" && cmd.Flags().Changed(name) {
					return exitcode.Newf(exitcode.Usage, "--%s is empty; give it a value or leave it out. Nothing was changed", name)
				}
			}
			ctx := cmd.Context()
			b, _, err := readBindingFile(ctx)
			if err != nil {
				return err
			}
			if b == nil || b.SessionID == "" {
				return exitcode.Newf(exitcode.NotFound, "no active session in this worktree — start one first; the hook records nothing without one")
			}
			if tool == "" {
				if tool = piiToolOf(b.Tool); tool == "" {
					return exitcode.Newf(exitcode.Usage, "this session does not say which tool it runs in — pass --tool claude or --tool codex")
				}
			}
			var root string
			switch tool {
			case "claude":
				if codexHome != "" {
					return exitcode.Newf(exitcode.Usage, "--codex-home is for --tool codex")
				}
				_, plain, _ := piiBinding(ctx)
				root, err = worktreeRoot(ctx, plain)
			case "codex":
				root, err = codexHomeDir(codexHome)
			default:
				return exitcode.Newf(exitcode.Usage, "--tool must be claude or codex: no pre-tool hook is known for any other tool")
			}
			if err != nil {
				return exitcode.Newf(exitcode.Error, "finding where the hook goes: %v", err)
			}
			file, err := hostpoller.PIIHookFile(tool, root)
			if err != nil {
				return exitcode.Newf(exitcode.Error, "%v", err)
			}
			dto := piiHookInstallDTO{Tool: tool, File: file, NeedsTrust: tool == "codex"}
			if dto.NeedsTrust {
				if has, herr := hostpoller.HasPIIHook(tool, root); herr == nil && !has {
					_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "amalit: this affects every Codex session that uses %s. Trust the hook with /hooks in codex straight away: until you do, each new session there, and every worker launched there, waits at a \"Hooks need review\" question.\n", root)
				}
			}
			if dto.Changed, err = hostpoller.InstallPIIHook(ctx, tool, root); err != nil {
				return exitcode.Newf(exitcode.Error, "the hook was not installed in %s: %v", file, err)
			}
			if old, herr := hostpoller.HasLegacyPIIHook(tool, root); herr == nil && old {
				_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "amalit: %s still has the hook as hadron installed it (it runs `hadron team session record-pii-access`). That command no longer exists, so that entry records nothing: remove it by hand.\n", file)
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				text := "✓ added the personal-data access hook to " + file
				if !dto.Changed {
					text = "the personal-data access hook is already in " + file
				}
				if dto.NeedsTrust {
					text += "\n  Codex runs it only once it is trusted: open codex and check /hooks"
				}
				_, err := fmt.Fprintln(w, text)
				return err
			})
		},
	}
	cmd.Flags().StringVar(&tool, "tool", "", "the tool to install it for: claude (also glm and kimi) or codex (default: the tool this session was started with)")
	cmd.Flags().StringVar(&codexHome, "codex-home", "", "the Codex home to change (default: $CODEX_HOME, else ~/.codex)")
	return cmd
}

// piiToolOf maps the session's recorded tool ("claude-code", "codex-cli") to
// the one whose config takes the hook.
func piiToolOf(recorded string) string {
	for _, tool := range []string{"claude", "codex"} {
		if r := strings.ToLower(recorded); r == tool || strings.HasPrefix(r, tool+"-") {
			return tool
		}
	}
	return ""
}

func codexHomeDir(flag string) (string, error) {
	for _, dir := range []string{flag, os.Getenv("CODEX_HOME")} {
		if dir != "" {
			return filepath.Abs(dir)
		}
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".codex"), err
}
