package sessioncred

import (
	"errors"
	"strings"
	"testing"
)

func seeded(t *testing.T, rs ...Record) *Store {
	t.Helper()
	st := newStore(t)
	for _, r := range rs {
		if err := st.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func bind(session, worker string) *Binding {
	return &Binding{SessionID: session, WorkerID: worker, AppID: "app1", Server: srv}
}

func TestSelect4537(t *testing.T) {
	a := rec("sA", "wA", credA, true)
	b := rec("sB", "wB", credB, true)
	tests := []struct {
		name     string
		facts    Facts
		mode     Mode
		cred     string
		note     string // substring of the stated note, "" for none
		wantErr  string
		notAccep bool
	}{
		{name: "nothing names a session: the holder's token", facts: Facts{Server: srv, Store: seeded(t)}, mode: HolderToken},
		{name: "a bound worktree whose bind kept no credential: the holder's token as today", facts: Facts{Server: srv, Binding: bind("sA", "wA"), Store: seeded(t)}, mode: HolderToken},
		{name: "a hand-bound worktree uses its session's credential", facts: Facts{Server: srv, Binding: bind("sA", "wA"), Store: seeded(t, a, b)}, mode: SessionCredential, cred: credA},
		{name: "--as-me is the person's token even in a bound worktree", facts: Facts{Server: srv, AsMe: true, Binding: bind("sA", "wA"), Store: seeded(t, a)}, mode: HolderToken},
		{name: "a launched agent: the environment's session, from any directory", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Store: seeded(t, a)}, mode: SessionCredential, cred: credA},
		// The environment pair alone would go to whatever --server says (a prompt-injected `amalit --server <elsewhere>`): only a
		// kept record, keyed by server, binds the credential to a server and to a worker.
		{name: "the environment alone, with no record for this server, is not sent", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Store: seeded(t)}, mode: HolderToken},
		{name: "the environment's record is for another server: not sent to this one", facts: Facts{Server: "https://other.example", EnvSession: "sA", EnvCredential: NewSecret(credA), Store: seeded(t, a)}, mode: HolderToken},
		{name: "the same session in the environment and the worktree: the value the host handed over wins", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credB), Binding: bind("sA", "wA"), Store: seeded(t, a)}, mode: SessionCredential, cred: credB},
		{name: "a reset in the same process, the first session's record gone: the worktree's newer binding", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Binding: bind("sA2", "wA"), Store: seeded(t, rec("sA2", "wA", credB, true))}, mode: SessionCredential, cred: credB},
		{name: "the environment's value wins over a store that holds an older one for the same session", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credB), Store: seeded(t, a)}, mode: SessionCredential, cred: credB},
		{name: "the environment in the worktree of the same session", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Binding: bind("sA", "wA"), Store: seeded(t, a)}, mode: SessionCredential, cred: credA},
		{name: "a reset in the same process: the environment names the first session, the worktree is rebound to the same worker's next one",
			facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Binding: bind("sA2", "wA"), Store: seeded(t, a, rec("sA2", "wA", credB, true))}, mode: SessionCredential, cred: credB},
		// S3 of the drafted rule: a session of worker A, run in a worktree bound to worker B, never sends B's credential.
		{name: "S3: session A in worktree B sends nobody's credential", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Binding: bind("sB", "wB"), Store: seeded(t, a, b)}, wantErr: "another worker"},
		{name: "S3 limit: session A with no record on this host in worktree B is B's own worktree (a record is what names a worker)", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Binding: bind("sB", "wB"), Store: seeded(t, b)}, mode: SessionCredential, cred: credB},
		{name: "S3: A's process in B's worktree, B's binding holding no kept record, is refused", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Binding: bind("sB", "wB"), Store: seeded(t, a)}, wantErr: "no credential was sent"},
		{name: "S3: A's process in a worktree bound to its own worker's other session with no record is not refused", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Binding: bind("sA2", "wA"), Store: seeded(t, a)}, mode: SessionCredential, cred: credA},
		{name: "S3: another App's worker of the same name is another worker", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret(credA), Binding: &Binding{SessionID: "sB", WorkerID: "wA", AppID: "app2", Server: srv}, Store: seeded(t, a, Record{SessionID: "sB", WorkerID: "wA", AppID: "app2", Server: srv, Accepted: true, Credential: NewSecret(credB)})}, wantErr: "another worker"},
		{name: "a record that disagrees with the binding it is read through is refused", facts: Facts{Server: srv, Binding: bind("sA", "wOTHER"), Store: seeded(t, a)}, wantErr: "does not match this worktree"},
		{name: "environment half set: the id without the credential", facts: Facts{Server: srv, EnvSession: "sA", Store: seeded(t, a)}, wantErr: "together"},
		{name: "environment half set: the credential without the id", facts: Facts{Server: srv, EnvCredential: NewSecret(credA), Store: seeded(t, a)}, wantErr: "together"},
		{name: "environment credential that is not one", facts: Facts{Server: srv, EnvSession: "sA", EnvCredential: NewSecret("a-persons-token"), Store: seeded(t)}, wantErr: "does not hold a session credential"},
		{name: "a binding for another server names nothing here", facts: Facts{Server: srv, Binding: &Binding{SessionID: "sA", WorkerID: "wA", AppID: "app1", Server: "https://other.example"}, Store: seeded(t, a)}, mode: HolderToken},
		{name: "release condition: a record kept before the server accepted credentials is not used, and says to bind again",
			facts: Facts{Server: srv, Binding: bind("sC", "wC"), Store: seeded(t, rec("sC", "wC", credA, false))}, mode: HolderToken, note: "bind again", notAccep: true},
		{name: "the same through the environment", facts: Facts{Server: srv, EnvSession: "sC", EnvCredential: NewSecret(credA), Store: seeded(t, rec("sC", "wC", credA, false))}, mode: HolderToken, note: "bind again", notAccep: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Select(tc.facts)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q (selection %+v)", err, tc.wantErr, got)
				}
				if !errors.Is(err, ErrAmbiguous) && !strings.Contains(tc.wantErr, "does not hold") {
					t.Fatalf("a refusal of ambiguity must be ErrAmbiguous: %v", err)
				}
				if !got.Credential.Empty() {
					t.Fatal("a refusal carries no credential")
				}
				if strings.Contains(err.Error(), "AAAAAAAA") || strings.Contains(err.Error(), "BBBBBBBB") {
					t.Fatalf("the error holds a credential: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Mode != tc.mode || got.Credential.Reveal() != tc.cred || got.NotAccepted != tc.notAccep {
				t.Fatalf("got mode %v cred %q notAccepted %v, want %v %q %v", got.Mode, got.Credential.Reveal(), got.NotAccepted, tc.mode, tc.cred, tc.notAccep)
			}
			if tc.note == "" && got.Note != "" || tc.note != "" && !strings.Contains(got.Note, tc.note) {
				t.Fatalf("note = %q, want one containing %q", got.Note, tc.note)
			}
			if strings.Contains(got.Note, "AAAAAAAA") {
				t.Fatalf("the note holds a credential: %s", got.Note)
			}
		})
	}
}

// A corrupt or foreign-owned record is an error, not a quiet fall back to the person's token.
func TestSelectRefusesAnUnreadableRecordWithoutFallingBack4537(t *testing.T) {
	st := seeded(t, rec("sA", "wA", credA, true))
	p, _ := st.path(srv, "sA")
	if err := writeBytes(p, "not json"); err != nil {
		t.Fatal(err)
	}
	got, err := Select(Facts{Server: srv, Binding: bind("sA", "wA"), Store: st})
	if err == nil {
		t.Fatalf("an unreadable record must refuse, got %+v", got)
	}
}
