package auth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/skill"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/urlsec"
)

// browserLogin is the browser OAuth flow, a variable only so a command-level
// test can answer it without a real browser (#1860).
var browserLogin = auth.BrowserStrategy{}.Login

// loginInterruptibly runs the browser flow with Ctrl+C turned into context
// cancellation, so a code prompt puts the terminal's echo back before the
// process exits. The signals are handed back as soon as the flow returns: the
// prompts that follow (installing skills) must see Ctrl+C as the default.
func loginInterruptibly(ctx context.Context, opts auth.LoginOptions) (*auth.Token, error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return browserLogin(ctx, opts)
}

func newCmdLogin(f *cmdutil.Factory) *cobra.Command {
	var withToken bool
	var installSkills, noInstallSkills bool
	var provider string
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in to a Hadron server",
		Long: `Sign in to a Hadron server.

By default this opens your browser and runs an OAuth flow against the
server's sign-in page, which offers the methods that server supports, such
as GitHub, Google or email. Name a provider with --provider (github or google) to
go straight to it; a server that does not offer it refuses the sign-in.
The resulting token is stored in the OS keychain (or
~/.config/amalit/auth.json when no keychain is available).

If the server requires a passkey for email sign-in, its page asks for one
before the CLI receives anything. Where the server offers passkey
registration, it emails a second link: open it in the same browser.
Otherwise choose GitHub or Google on that page, or pass --provider google
to go straight to Google (--provider github goes straight to GitHub). An
agent cannot complete a browser passkey step; agents use
AMALIT_TOKEN or --with-token.

On a host with no browser, the sign-in address is printed and the CLI asks for
the code the sign-in page shows once you finish, on any device. --no-browser
asks for that straight away; without it the CLI switches to it by itself when a
browser cannot be opened: on a host with no display (neither DISPLAY nor
WAYLAND_DISPLAY set, which is usual in an SSH session; ssh -X forwards one) and
no BROWSER opener named, and on any host where the opener fails. macOS and
Windows always try the browser. Paste the code at the prompt (it is not shown as you
type); the CLI sends it to the server as it is and never prints or logs it. A
code the server does not accept (wrong, expired or already used) gets one
answer and exit 1, and the server limits how many tries a sign-in allows.
Pasting needs a terminal: with standard input piped, as in an agent or CI, the
command exits 2 and points to --with-token or AMALIT_TOKEN. Needs server
2026-11-25 or later; an older one redirects to the CLI's own address instead,
so no code is shown.

The browser step must finish within 15 minutes, a limit the CLI sets for
itself. If it does not, nothing is stored; rerun ` + "`amalit auth login`" + `.
First-time passkey setup: where the server has you add a first passkey
(with its second link), that can take longer than 15 minutes; if it
does, the CLI stops and stores nothing: finish adding the passkey in the
browser, then rerun
` + "`amalit auth login`" + `.

The browser flow requests the "account" OAuth scope, because the CLI uses
the server's data API and a key limited to "mcp" is refused there. If the
server refuses "account" or grants a narrower scope, login fails with exit 1
rather than storing a key the CLI cannot use; sign in with --with-token instead.

For CI and scripting, mint a personal token once (amalit auth token create),
then either pipe it to ` + "`amalit auth login --with-token`" + ` (stored like a
browser login) or set the AMALIT_TOKEN environment variable, which is used
first and never stored. Read it from a file or a secret store rather than
typing it on the command line.

After a successful login, an interactive terminal offers to install enabled
skills for detected Claude Code and Codex hosts (default no). Detection uses
~/.claude, ~/.agents or ~/.codex directories, or claude/codex on PATH.
--install-skills installs without asking; --no-install-skills skips the offer.
Set skills.installPrompt to false with amalit config set to silence it;
--install-skills overrides that setting. Non-interactive input and --json
print a command on stderr instead of prompting, unless --install-skills is
explicit. With that flag, --json includes the export report under skills.
The installer uses this login's account, even when AMALIT_TOKEN names another.
It preserves export's ownership rules and never forces or prunes files.
The offer is optional: if it fails without --install-skills, the login still
succeeds and nothing more is printed; with --install-skills the failure is an
error (the sign-in is kept).
Restart the detected agent only if the report says files changed.

Login applies to the current server; add --server to sign in to another one.
On success it prints "✓ Signed in to <server>" and where the token is stored,
then a line naming the account the token belongs to (--json adds "account", or
null when it could not be read; login still succeeds, with a note on stderr).
That line is read with the token just stored, not AMALIT_TOKEN. The browser
flow reuses the Hadron session already open in your browser, so if it names
the wrong account, sign out of Hadron there (or use a private window) and run
login again. amalit auth whoami shows the account any time; auth status checks
only whether the credential authenticates.`,
		Example: `  amalit auth login
  amalit auth login --provider google
  amalit auth login --no-browser
  amalit --server https://hadron.example.com auth login
  amalit auth login --with-token < ~/.config/amalit/ci-token`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := f.Server()
			if err != nil {
				return err
			}

			var token string
			if withToken {
				if f.IOStreams.IsInputTerminal() {
					fmt.Fprintln(f.IOStreams.ErrOut, "Now paste your key/token here:")
				}
				token, err = readToken(f.IOStreams.In, "--with-token")
				if err != nil {
					return err
				}
			} else {
				result, err := loginInterruptibly(cmd.Context(), auth.LoginOptions{
					ServerURL:     server,
					LoginProvider: provider,
					CodeEntry:     noBrowser,
					IO:            f.IOStreams,
					HTTPClient:    f.HTTPClient,
				})
				if err != nil {
					return err
				}
				token = result.AccessToken
			}

			st := f.TokenStore()
			warnIfPlaintext(f.IOStreams, st)
			key := auth.TokenKey(server)
			if err := st.Set(key, token); err != nil {
				return fmt.Errorf("storing token: %w", err)
			}
			// Clear the non-selected backend so a token from a prior login in a
			// different environment (keychain vs plaintext file) can't linger as
			// a stale, still-readable duplicate (#116). Warn rather than fail if
			// it couldn't be removed — the new token is already stored, but a
			// stale one may remain in the other store.
			if err := store.ClearExcept(st, key); err != nil {
				fmt.Fprintf(f.IOStreams.ErrOut, "warning: a prior credential in the other store could not be cleared (%v); run `amalit auth logout` if a stale token may linger\n", err)
			}

			dto := loginResult{Server: urlsec.Redact(server), TokenStorage: st.Name()}
			// Name the account the token just stored belongs to, read with
			// THAT token: f.GraphQLClient() would send AMALIT_TOKEN or an
			// impersonation token instead and name the wrong principal.
			var accountLine string
			if acct, line, err := readLoginAccount(cmd.Context(), f, server, token); err != nil {
				fmt.Fprintf(f.IOStreams.ErrOut, "note: signed in, but the account could not be read (%s); run `amalit auth whoami`\n", err)
			} else {
				dto.Account, accountLine = acct, line
			}
			writeLogin := func() error {
				return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
					if _, err := fmt.Fprintf(w, "✓ Signed in to %s (token stored in %s)\n", urlsec.Redact(server), st.Name()); err != nil {
						return err
					}
					if accountLine != "" {
						_, err := fmt.Fprintf(w, "  account: %s\n", accountLine)
						return err
					}
					return nil
				})
			}
			if !f.JSON {
				if err := writeLogin(); err != nil {
					return err
				}
			}
			report, installErr := reportLoginSkills(cmd, f, server, token, installSkills, noInstallSkills)
			if f.JSON {
				// Preserve a partial export report while keeping stdout one
				// document. Failures that produced no report use the normal
				// error envelope instead.
				if installErr != nil && report == nil {
					return installErr
				}
				dto.Skills = report
				if err := writeLogin(); err != nil {
					return err
				}
				if installErr != nil {
					return exitcode.Silent(exitcode.FromError(installErr))
				}
				return nil
			}
			if report != nil {
				if err := report.Render(f.IOStreams.Out); err != nil {
					return err
				}
			}
			return installErr

		},
	}
	cmd.Flags().BoolVar(&installSkills, "install-skills", false, "install enabled skills for detected Claude Code/Codex hosts without prompting")
	cmd.Flags().BoolVar(&noInstallSkills, "no-install-skills", false, "skip the skill installation offer and command hint")
	cmd.MarkFlagsMutuallyExclusive("install-skills", "no-install-skills")
	cmd.Flags().BoolVar(&withToken, "with-token", false, "read the token from standard input")
	cmd.Flags().StringVar(&provider, "provider", "", "browser identity provider: github or google (skips the sign-in page)")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "print the sign-in address and paste the code it shows, for a host with no browser")
	cmd.MarkFlagsMutuallyExclusive("with-token", "provider")
	cmd.MarkFlagsMutuallyExclusive("with-token", "no-browser")
	return cmd
}

type loginResult struct {
	Server       string `json:"server"`
	TokenStorage string `json:"tokenStorage"`
	// Account is who the stored token belongs to; null when it could not be
	// read (the login itself still succeeded).
	Account *loginAccount        `json:"account"`
	Skills  *skill.InstallReport `json:"skills,omitempty"`
}

// loginAccount is the whoami subset login reports.
type loginAccount struct {
	ID            string `json:"id,omitempty"`
	Name          string `json:"name,omitempty"`
	Email         string `json:"email,omitempty"`
	Handle        string `json:"handle,omitempty"`
	PrincipalType string `json:"principalType"`
	AppID         string `json:"appId,omitempty"`
	AgentID       string `json:"agentId,omitempty"`
}

// readLoginAccount asks the server who `token` is. The error text is safe to
// print: it never carries the token or a raw response body.
func readLoginAccount(ctx context.Context, f *cmdutil.Factory, server, token string) (*loginAccount, string, error) {
	client, err := api.NewClient(server, token, f.HTTPClient, api.WithCredentialSent(f.Credentials(), api.CredentialExplicit))
	if err != nil {
		return nil, "", errors.New("could not build a client")
	}
	resp, err := gen.AuthContext(ctx, client)
	if err != nil {
		if exitcode.FromError(api.MapError(err)) == exitcode.AuthRequired {
			return nil, "", errors.New("the server did not accept this token")
		}
		return nil, "", errors.New("the server could not be reached or returned an error")
	}
	ac := resp.AuthContext
	if ac == nil {
		return nil, "", errors.New("the server did not accept this token")
	}
	acct := &loginAccount{PrincipalType: string(ac.PrincipalType)}
	if ac.AppId != nil {
		acct.AppID = *ac.AppId
	}
	if ac.AgentId != nil {
		acct.AgentID = *ac.AgentId
	}
	if ac.User == nil {
		return acct, nonUserLabel(acct.AppID, acct.AgentID, acct.PrincipalType), nil
	}
	u := ac.User
	acct.ID = u.Id
	if u.Name != nil {
		acct.Name = *u.Name
	}
	if u.Email != nil {
		acct.Email = *u.Email
	}
	if u.Handle != nil {
		acct.Handle = *u.Handle
	}
	var line string
	switch {
	case acct.Name != "" && acct.Handle != "":
		line = fmt.Sprintf("%s (@%s)", acct.Name, acct.Handle)
	case acct.Handle != "":
		line = "@" + acct.Handle
	default:
		line = userLine(acct.Name, "", acct.ID, "")
	}
	line += emailSuffix(acct.Email)
	return acct, line, nil
}

// emailSuffix renders " <email>" for the login line, or nothing.
func emailSuffix(email string) string {
	if email == "" {
		return ""
	}
	return " <" + email + ">"
}

// userLine is whoami's human label: name, else handle, else id, plus the email
// in parentheses.
func userLine(name, handle, id, email string) string {
	label := name
	if label == "" {
		label = handle
	}
	if label == "" {
		label = id
	}
	if email != "" {
		return fmt.Sprintf("%s (%s)", label, email)
	}
	return label
}

// warnIfPlaintext surfaces a downgrade to the plaintext file store: landing
// there means no usable OS keychain was found — which also happens when the
// keychain is merely LOCKED or transiently unavailable, so the token would
// otherwise be written unencrypted without any signal (#122).
func warnIfPlaintext(io *output.IOStreams, st store.Store) {
	if st.Name() == (store.File{}).Name() {
		fmt.Fprintln(io.ErrOut, "warning: no usable OS keychain — storing the token unencrypted on disk (auth.json). If your keychain is just locked, unlock it and re-run `amalit auth login` to use the secure store.")
	}
}

// readToken reads a single token line from stdin. src names the caller so the
// usage error points at the right surface (e.g. "--with-token" for login, the
// command name for `token validate`).
func readToken(in io.Reader, src string) (string, error) {
	scanner := bufio.NewScanner(in)
	if !scanner.Scan() {
		// Distinguish a real read error from plain EOF (no input) — the former
		// shouldn't masquerade as a usage error (matches cmdutil.Confirm).
		if err := scanner.Err(); err != nil {
			return "", err
		}
		return "", exitcode.Newf(exitcode.Usage, "%s expects a token on standard input", src)
	}
	token := strings.TrimSpace(scanner.Text())
	if token == "" {
		return "", exitcode.Newf(exitcode.Usage, "%s expects a non-empty token on standard input", src)
	}
	return token, nil
}
