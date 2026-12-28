// Package sessioncred keeps the worker session credential (cli#4537, amalit-server#1880) and decides when it is used.
//
// The server returns a session credential ONCE, on the answer that bound a worker session. It is a bearer: whoever holds the
// string acts as that worker in that session. So this package is built around never letting the string out by accident:
//
//   - it is a Secret, whose String, GoString, Format and JSON forms all say "[session credential]";
//   - it is stored in the CLI's own state directory, one file per session, mode 0600 in a 0700 directory, through
//     internal/secretfile (no symlink as the final component, an owner-only DACL on windows), never inside a worktree;
//   - a stored value is read only from a file that is a plain file, owner-only on unix, and small.
//
// What the credential is sent for is decided by Select, from facts the caller hands it: the environment's session (a launched
// or relaunched agent), the worktree binding (a hand-bound agent), the server in use and what the bind answered. The
// directory never decides alone: a binding whose session, worker, App or server differs from the stored record is a refusal,
// never a different worker's credential (the drafted rule's S3).
package sessioncred

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/secretfile"
)

const (
	// Prefix is how the server spells a session credential (amalit-server#1880). A value without it is refused at the store,
	// so a mistaken value (a person's token, a grant) is never kept as one.
	Prefix = "hdr_wsc_"
	// EnvCredential and EnvSession are how the process outside the model hands a stored credential to the agent it starts or
	// restarts (R1, QMF A): the credential and the session it belongs to, always together.
	EnvCredential = "AMALIT_SESSION_CREDENTIAL"
	EnvSession    = "AMALIT_SESSION_ID"
	// EnvHostID is the host id the host passes to the agent beside its launch grant: redeemLaunchGrant needs both, and the host
	// id is not guessed from the machine's name (cli#4537, Victor's condition 3).
	EnvHostID = "AMALIT_HOST_ID"

	maxRecord = 8 << 10
)

// Redacted is what a Secret prints as, everywhere.
const Redacted = "[session credential]"

// Secret is a session credential. Printing it by any verb, logging it or marshalling it yields Redacted; Reveal is the one
// way out, used where it is sent as a bearer.
type Secret struct{ v string }

// NewSecret wraps a credential string. It does not validate: Valid does.
func NewSecret(v string) Secret { return Secret{v: v} }

func (s Secret) String() string               { return Redacted }
func (s Secret) GoString() string             { return Redacted }
func (s Secret) Format(f fmt.State, _ rune)   { _, _ = io.WriteString(f, Redacted) }
func (s Secret) MarshalJSON() ([]byte, error) { return json.Marshal(Redacted) }
func (s Secret) MarshalText() ([]byte, error) { return []byte(Redacted), nil }

// Reveal is the credential string, for the Authorization header and nowhere else.
func (s Secret) Reveal() string { return s.v }

// Empty reports that there is no value.
func (s Secret) Empty() bool { return s.v == "" }

// Valid reports whether the value has the server's prefix and is not blank or multi-line.
func (s Secret) Valid() bool {
	return strings.HasPrefix(s.v, Prefix) && len(s.v) > len(Prefix) && len(s.v) <= 512 && !strings.ContainsAny(s.v, " \t\r\n\x00")
}

// Redact removes every occurrence of the credential values from text, for an error or a log line that may have been built
// from a request. It is a last line of defence, not a licence to print.
func Redact(text string, secrets ...Secret) string {
	for _, s := range secrets {
		if s.v != "" {
			text = strings.ReplaceAll(text, s.v, Redacted)
		}
	}
	return text
}

// Record is one kept credential and what it was issued for.
type Record struct {
	SessionID string
	WorkerID  string
	AppID     string
	Server    string
	// Accepted is the bind's credentialAccepted: true only when the server said it accepts session credentials at the time.
	// A record that is not Accepted is never used: the worker runs on its holder's token, and says to bind again.
	Accepted   bool
	Credential Secret
	StoredAt   time.Time
	// NotedNotAccepted: the one "bind again" line for a record that is not Accepted was already shown, so it is not repeated on
	// every command (the server being off is the ordinary case today).
	NotedNotAccepted bool
}

// stored is the file's form. The credential is the only secret in it.
type stored struct {
	Version    int    `json:"version"`
	SessionID  string `json:"sessionId"`
	WorkerID   string `json:"workerId"`
	AppID      string `json:"appId"`
	Server     string `json:"server"`
	Accepted   bool   `json:"accepted"`
	Credential string `json:"credential"`
	StoredAt   string `json:"storedAt"`
	Noted      bool   `json:"notedNotAccepted,omitempty"`
}

// Store is the directory the records live in.
type Store struct{ Dir string }

// DefaultDir is <state dir>/session-credentials: outside every worktree, in the place the CLI keeps what it owns.
func DefaultDir() (string, error) {
	d, err := config.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "session-credentials"), nil
}

// Default opens the store in DefaultDir. Nothing is created until a record is saved.
func Default() (*Store, error) {
	d, err := DefaultDir()
	if err != nil {
		return nil, err
	}
	return &Store{Dir: d}, nil
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (s *Store) path(server, sessionID string) (string, error) {
	if !idPattern.MatchString(sessionID) {
		return "", errors.New("sessioncred: the session id is not a plain identifier")
	}
	if strings.TrimSpace(server) == "" {
		return "", errors.New("sessioncred: no server")
	}
	sum := sha256.Sum256([]byte(strings.TrimRight(server, "/")))
	return filepath.Join(s.Dir, hex.EncodeToString(sum[:8]), sessionID+".json"), nil
}

// Save keeps r, replacing a record of the same session (a re-issue replaces the old value, which the server then refuses).
// The directory is created 0700 and the file 0600 without following a symlink. It refuses a value that is not a session
// credential.
func (s *Store) Save(r Record) error {
	if !r.Credential.Valid() {
		return errors.New("sessioncred: the value is not a session credential")
	}
	p, err := s.path(r.Server, r.SessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("sessioncred: cannot create the store directory: %w", err)
	}
	if runtime.GOOS != "windows" {
		for _, d := range []string{s.Dir, filepath.Dir(p)} {
			if err := os.Chmod(d, 0o700); err != nil {
				return fmt.Errorf("sessioncred: cannot restrict the store directory: %w", err)
			}
		}
	}
	at := r.StoredAt
	if at.IsZero() {
		at = time.Now()
	}
	b, err := json.Marshal(stored{Version: 1, SessionID: r.SessionID, WorkerID: r.WorkerID, AppID: r.AppID, Server: strings.TrimRight(r.Server, "/"),
		Accepted: r.Accepted, Credential: r.Credential.Reveal(), StoredAt: at.UTC().Format(time.RFC3339), Noted: r.NotedNotAccepted})
	if err != nil {
		return err
	}
	pending, err := secretfile.Open(p, true)
	if err != nil {
		return fmt.Errorf("sessioncred: cannot create the credential file: %w", err)
	}
	if err := pending.Commit(b); err != nil {
		return fmt.Errorf("sessioncred: cannot write the credential file: %w", err)
	}
	return nil
}

// ErrUnsafe is a stored file that is not what Save writes: a symlink, not a plain file, readable by others, or too large.
var ErrUnsafe = errors.New("sessioncred: the stored credential file is not a private plain file")

// Load reads the record for a session. found is false when none is kept. A file that is not private and plain is ErrUnsafe,
// and its content is never read.
func (s *Store) Load(server, sessionID string) (r Record, found bool, err error) {
	p, err := s.path(server, sessionID)
	if err != nil {
		return Record{}, false, err
	}
	fi, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxRecord || (runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0) {
		return Record{}, false, ErrUnsafe
	}
	f, err := os.Open(p)
	if err != nil {
		return Record{}, false, err
	}
	defer func() { _ = f.Close() }()
	// The file opened is the file checked: a path swapped for a symlink or another file between the Lstat and the Open is
	// refused by comparing what was opened with what was checked.
	if opened, err := f.Stat(); err != nil || !os.SameFile(fi, opened) || !opened.Mode().IsRegular() {
		return Record{}, false, ErrUnsafe
	}
	var st stored
	dec := json.NewDecoder(io.LimitReader(f, maxRecord+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil {
		return Record{}, false, errors.New("sessioncred: the stored credential file is unreadable; bind again")
	}
	if st.Version != 1 || st.SessionID != sessionID || strings.TrimRight(st.Server, "/") != strings.TrimRight(server, "/") {
		return Record{}, false, errors.New("sessioncred: the stored credential file does not belong to this session and server; bind again")
	}
	if !NewSecret(st.Credential).Valid() {
		return Record{}, false, errors.New("sessioncred: the stored credential file holds no session credential; bind again")
	}
	at, _ := time.Parse(time.RFC3339, st.StoredAt)
	return Record{SessionID: st.SessionID, WorkerID: st.WorkerID, AppID: st.AppID, Server: st.Server, Accepted: st.Accepted,
		Credential: NewSecret(st.Credential), StoredAt: at, NotedNotAccepted: st.Noted}, true, nil
}

// Touch marks a record as used now, so Prune (which ages by modification time) never removes a record of a session that is
// still being used. Best effort.
func (s *Store) Touch(server, sessionID string) {
	if p, err := s.path(server, sessionID); err == nil {
		now := time.Now()
		_ = os.Chtimes(p, now, now)
	}
}

// Delete removes a session's record; missing is success. Called when the session ends or a bind is replaced.
func (s *Store) Delete(server, sessionID string) error {
	p, err := s.path(server, sessionID)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// MarkNoted records that the not-accepted line was shown for this session.
func (s *Store) MarkNoted(server, sessionID string) error {
	r, found, err := s.Load(server, sessionID)
	if err != nil || !found {
		return err
	}
	r.NotedNotAccepted = true
	return s.Save(r)
}

// Prune removes this server's records stored before cutoff. A record for a session that ended on another host, or whose
// process died after another worker's bind replaced its binding, has no end path on this host to delete it; the server refuses
// an ended session's credential anyway, so an old file is only a stale secret. Best effort, never an error to the caller.
func (s *Store) Prune(server string, cutoff time.Time) {
	p, err := s.path(server, "x")
	if err != nil {
		return
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(filepath.Dir(p), e.Name()))
		}
	}
}

// PruneAge is how long a record is kept with no end seen on this host.
const PruneAge = 60 * 24 * time.Hour
