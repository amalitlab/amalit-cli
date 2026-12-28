package sessioncred

import (
	"errors"
	"fmt"
	"strings"
)

// Binding is the worktree binding's identity: what the directory says it is bound to. It never selects a credential by
// itself; it is checked against the record it points at.
type Binding struct{ SessionID, WorkerID, AppID, Server string }

// Facts is everything Select decides from.
type Facts struct {
	// Server is the server this command talks to.
	Server string
	// EnvSession and EnvCredential are AMALIT_SESSION_ID and AMALIT_SESSION_CREDENTIAL: set by the process outside the model
	// for an agent it launched or relaunched.
	EnvSession    string
	EnvCredential Secret
	// Binding is the worktree's binding, nil when the directory is bound to nothing.
	Binding *Binding
	// AsMe is the person's explicit "this command is mine, not the worker's" (--as-me).
	AsMe bool
	// Store holds the kept records; nil reads as an empty store.
	Store *Store
}

// Mode is whose credential a command sends.
type Mode int

const (
	// HolderToken: the person's own token, as every command did before the session credential.
	HolderToken Mode = iota
	// SessionCredential: the bound worker session's credential, and no other.
	SessionCredential
)

// Selection is the answer. Credential is set only for SessionCredential. Note, when set, is the one stated line for a mode
// that is not the obvious one (never a silent fallback); it holds no secret.
type Selection struct {
	Mode       Mode
	Credential Secret
	SessionID  string
	Note       string
	// NotAccepted is set when a record was kept and is not used because the server had not accepted session credentials when
	// the session was bound (the release condition: run on the holder's token, and say to bind again).
	NotAccepted bool
	// Noted: the not-accepted note was shown before for this session; the caller says it once.
	Noted bool
}

// ErrAmbiguous is a command that cannot tell which session it belongs to. Nothing is sent.
var ErrAmbiguous = errors.New("sessioncred: the worker session this command belongs to is ambiguous")

const bindAgain = "bind again with `amalit team session start` to use it"

// Select decides whose credential a command sends. It returns an error, with nothing to send, when the facts name two
// different workers' sessions or a record that cannot be read: a command never sends one worker's credential for another
// worker's session, and never falls back to the person's token to get past that.
//
// The rules, in order:
//  1. --as-me, no session facts, or no kept record for the session they name: the holder's token (the person acts, or the
//     session has no credential: a bind with the holder's own token, or one that predates this).
//  2. AMALIT_SESSION_ID and AMALIT_SESSION_CREDENTIAL come together or not at all.
//  3. The candidates are the environment's session and the worktree's bound session. One alone is used. Two that are the
//     same session are one. Two different sessions of the SAME worker, App and server (a reset in the same process rebinds
//     the directory while the environment still names the first session) resolve to the worktree's newer binding. Two that
//     differ in worker, App or server are ambiguous and refused (the drafted rule's S3).
//  4. The record must agree with the binding it is read through (session, worker, App, server); a record that does not is
//     refused, never used for the other worker.
//  5. A record the bind did not mark Accepted is not used: the holder's token, with the bind-again note.
func Select(f Facts) (Selection, error) {
	if f.AsMe {
		return Selection{Mode: HolderToken}, nil
	}
	if (f.EnvSession == "") != f.EnvCredential.Empty() {
		return Selection{}, fmt.Errorf("%w: %s and %s are set together or not at all", ErrAmbiguous, EnvSession, EnvCredential)
	}
	if !f.EnvCredential.Empty() && !f.EnvCredential.Valid() {
		return Selection{}, fmt.Errorf("%s does not hold a session credential", EnvCredential)
	}
	b := f.Binding
	if b != nil && (b.SessionID == "" || b.Server == "" || (f.Server != "" && strings.TrimRight(b.Server, "/") != strings.TrimRight(f.Server, "/"))) {
		b = nil // a binding for no session, or for another server, names nothing here
	}
	if f.EnvSession == "" && b == nil {
		return Selection{Mode: HolderToken}, nil
	}
	read := func(session string) (Record, bool, error) {
		if f.Store == nil {
			return Record{}, false, nil
		}
		return f.Store.Load(f.Server, session)
	}
	var envRec, bindRec Record
	var haveEnv, haveBind bool
	var err error
	if f.EnvSession != "" {
		if envRec, haveEnv, err = read(f.EnvSession); err != nil {
			return Selection{}, err
		}
		if !haveEnv {
			// A hand-over with no kept record for THIS server names nothing this command may send: the record is what binds a
			// credential to its server (an environment pair alone would go to whatever --server says) and to its worker (what
			// tells a reset in the same process, whose old session has no record any more, from another worker's session).
			// Not an error: the worktree binding, if any, decides; with none, the holder's token as before.
			f.EnvSession = ""
		} else if envRec.Credential.Reveal() != f.EnvCredential.Reveal() {
			// The environment was handed a credential the store does not hold for that session (a re-issue replaced one of
			// them): the environment's value is the one the host meant.
			envRec.Credential = f.EnvCredential
		}
	}
	if b != nil {
		if bindRec, haveBind, err = read(b.SessionID); err != nil {
			return Selection{}, err
		}
		if haveBind && !agrees(bindRec, *b) {
			return Selection{}, fmt.Errorf("%w: the kept credential for session %s does not match this worktree's binding (worker, App or server); nothing sent. Bind again with `amalit team session start`", ErrAmbiguous, b.SessionID)
		}
	}
	if !haveEnv && b == nil {
		return Selection{Mode: HolderToken}, nil
	}
	var chosen Record
	switch {
	case haveEnv && haveBind && envRec.SessionID != bindRec.SessionID:
		if envRec.WorkerID == "" || envRec.WorkerID != bindRec.WorkerID || envRec.AppID != bindRec.AppID {
			return Selection{}, fmt.Errorf("%w: this process is session %s, and this worktree is bound to session %s of another worker; no credential was sent. Run from the worktree of your own session, unset %s and %s, or pass --as-me for an act of your own", ErrAmbiguous, f.EnvSession, bindRec.SessionID, EnvSession, EnvCredential)
		}
		chosen = bindRec
	case haveBind:
		chosen = bindRec
		if haveEnv && envRec.SessionID == bindRec.SessionID {
			chosen.Credential = envRec.Credential // the same session: the value the host handed over wins (a re-issue)
		}
	case haveEnv:
		if b != nil && b.SessionID != envRec.SessionID && b.WorkerID != envRec.WorkerID {
			return Selection{}, fmt.Errorf("%w: this process is session %s, and this worktree is bound to session %s; no credential was sent. Run from the worktree of your own session, unset %s and %s, or pass --as-me for an act of your own", ErrAmbiguous, f.EnvSession, b.SessionID, EnvSession, EnvCredential)
		}
		chosen = envRec
	default:
		return Selection{Mode: HolderToken}, nil
	}
	if !chosen.Accepted {
		return Selection{Mode: HolderToken, SessionID: chosen.SessionID, NotAccepted: true, Noted: chosen.NotedNotAccepted,
			Note: "this session's credential was kept before the server accepted session credentials, so this command runs on your own token; " + bindAgain}, nil
	}
	return Selection{Mode: SessionCredential, Credential: chosen.Credential, SessionID: chosen.SessionID}, nil
}

// agrees: the record was issued for the very session, worker, App and server the binding names. An empty field on the record
// is a mismatch, not a wildcard, except that a binding written before App ids were recorded carries none.
func agrees(r Record, b Binding) bool {
	return r.SessionID == b.SessionID && r.WorkerID == b.WorkerID && strings.TrimRight(r.Server, "/") == strings.TrimRight(b.Server, "/") &&
		(b.AppID == "" || r.AppID == b.AppID)
}
