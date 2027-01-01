package cmdutil

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// bearer is what a client sends: the token, the kind recorded when it is sent, and whether it is the session's credential.
type bearer struct {
	token   string
	kind    api.CredentialKind
	session bool
}

// SessionCredentialSelection is this invocation's choice between the worker session's credential and the person's token
// (cli#4537), made once. A hand-bound worktree, or a launched agent whose environment names its session, sends the session's
// credential unless the command says --as-me; with no kept record, or one the server had not accepted at bind time, it sends
// the person's token as it always did. A choice that cannot be made without guessing is an error with nothing sent.
//
// It reads the local worktree binding and the credential store only; it sends nothing. With neither a session in the
// environment nor a credential store on disk it reads nothing at all, so a person who never bound a worker pays nothing.
func (f *Factory) SessionCredentialSelection(server string) (sessioncred.Selection, error) {
	f.sessionOnce.Do(func() {
		f.sessionSel, f.sessionErr = f.selectSessionCredential(server)
		if f.sessionErr == nil && f.sessionSel.NotAccepted && f.sessionSel.Note != "" && !f.sessionSel.Noted {
			// stated, not silent: the person's token is sent, and why
			fmt.Fprintf(f.IOStreams.ErrOut, "note: %s\n", f.sessionSel.Note)
			if f.sessionStore != nil {
				_ = f.sessionStore.MarkNoted(server, f.sessionSel.SessionID)
			}
		}
	})
	return f.sessionSel, f.sessionErr
}

func (f *Factory) selectSessionCredential(server string) (sessioncred.Selection, error) {
	envSession := strings.TrimSpace(os.Getenv(sessioncred.EnvSession))
	envCred := os.Getenv(sessioncred.EnvCredential)
	storeFn := f.SessionStoreFn
	if storeFn == nil {
		storeFn = sessioncred.Default
	}
	st, err := storeFn()
	if err != nil {
		if envSession == "" && envCred == "" {
			return sessioncred.Selection{Mode: sessioncred.HolderToken}, nil
		}
		return sessioncred.Selection{}, err
	}
	f.sessionStore = st
	if envSession == "" && envCred == "" && !f.AsMe {
		if _, statErr := os.Stat(st.Dir); statErr != nil {
			return sessioncred.Selection{Mode: sessioncred.HolderToken}, nil
		}
	}
	var b *sessioncred.Binding
	if f.SessionBinding != nil && !f.AsMe {
		b = f.SessionBinding(context.Background())
	}
	sel, err := sessioncred.Select(sessioncred.Facts{Server: server, EnvSession: envSession, EnvCredential: sessioncred.NewSecret(envCred), Binding: b, AsMe: f.AsMe, Store: st})
	if err != nil {
		msg := err.Error()
		if !strings.Contains(msg, "--as-me") {
			msg += " (add --as-me to run this command as yourself)"
		}
		return sessioncred.Selection{}, exitcode.Newf(exitcode.Usage, "%s", msg)
	}
	if sel.SessionID != "" {
		st.Touch(server, sel.SessionID) // a record in use is never old (Store.Prune ages by modification time)
	}
	return sel, nil
}

// bearerFor resolves what a client sends: a live impersonation wins as it always did (an admin's deliberate, read-only state),
// then the worker session's credential where one is selected, then the person's token (AMALIT_TOKEN, else the stored login).
// AMALIT_TOKEN does NOT outrank the credential: an agent's shell commonly has it exported, and a session credential that gave
// way to it would never be sent. The person's way to act as themselves in a worker session is --as-me, on the command.
func (f *Factory) bearerFor(server string) (bearer, auth.TokenSource, error) {
	token, source, err := f.Token()
	if err != nil {
		return bearer{}, source, err
	}
	if source == auth.SourceImpersonation {
		return bearer{token: token, kind: CredentialKindFor(source)}, source, nil
	}
	sel, err := f.SessionCredentialSelection(server)
	if err != nil {
		return bearer{}, source, err
	}
	if sel.Mode == sessioncred.SessionCredential {
		return bearer{token: sel.Credential.Reveal(), kind: api.CredentialSession, session: true}, auth.SourceStore, nil
	}
	return bearer{token: token, kind: CredentialKindFor(source)}, source, nil
}

// SessionCredentialHint is appended to a refusal of a request that carried the session credential, and only of one: it
// names the session (ended, rotated or not accepted) and the two ways out, never a fallback. A person-only act has its own
// hint (SessionCredentialHintFor).
const SessionCredentialHint = SessionCredentialHintPrefix + "; for an act of your own add --as-me, or bind again with `amalit team session start`"

// personOnlyRefusal reads the server's verdict that a door is a person's own act: "A worker session's credential may not
// call <door>. A person does this with their own credential." The door is what the server names, so no command is guessed
// here (cli#4680).
var personOnlyRefusal = regexp.MustCompile(`may not call ([A-Za-z_][A-Za-z0-9_]*)\. A person does this with their own credential\.`)

// SessionCredentialHintPrefix opens every session-credential hint (the as-me one and the person-only one). The hint is
// added once: a refusal that already carries this text is not hinted again (cli#4680, review F4).
const SessionCredentialHintPrefix = "this command ran on the worker session's credential"

// SessionCredentialHintFor is the hint for one refusal text. A refusal that names a person-only door is not served by the
// person's token for one command: the session header still reaches that door from a bound worktree, so the advice is a
// route that works and it is the person's to take (an agent hands the act to them), never the flag. The route is a shell
// outside a worker worktree with the session's environment unset (AMALIT_SESSION_ID and AMALIT_SESSION_CREDENTIAL send the
// credential from any directory), or the person's own login session. Every other refusal gets SessionCredentialHint
// unchanged (cli#4680).
func SessionCredentialHintFor(refusal string) string {
	m := personOnlyRefusal.FindStringSubmatch(refusal)
	if m == nil {
		return SessionCredentialHint
	}
	return SessionCredentialHintPrefix + ", and " + m[1] + " is a person's own act that it cannot do from a bound worktree; " +
		"ask the person to run it outside a worker worktree (a directory with no worker binding, with " + sessioncred.EnvSession + " and " +
		sessioncred.EnvCredential + " unset), or from their own login session"
}
