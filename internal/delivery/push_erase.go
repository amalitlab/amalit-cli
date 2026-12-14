package delivery

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// `team push` clears a composer too, and the line it clears may be one the
// deliverer typed and has not proven submitted (cli#3822). Push does not know
// where the poller keeps its memory, so it leaves a note in the recipient
// worktree's git directory, which both find from the terminal. The deliverer
// reads it after the screen: a composer push emptied was emptied after the
// note was written.
const pushEraseFileName = "hadron-team-push-erase.json"

// pushEraseLimit bounds how long a note counts as a push still running, so
// that a reused pid cannot hold a worker's deliveries for good. The note is
// written right before the clear, and the clear and submit that follow are
// bounded calls.
const pushEraseLimit = 2 * time.Minute

type pushErase struct {
	PID int       `json:"pid"`
	At  time.Time `json:"at"`
	// Ended: push finished without getting the line to the agent.
	Ended bool `json:"ended,omitempty"`
}

// pushEraseFile is worktree's note, "" when it has no git directory: push
// reaches no other worktree.
func pushEraseFile(worktree string) string {
	dir, state := bindingDir(worktree)
	if state != bindingDirGit {
		return ""
	}
	return filepath.Join(dir, pushEraseFileName)
}

func ownLine(draft string) bool {
	text := orcaterm.Normalize(draft)
	return slices.ContainsFunc(OwnPrefixes, func(p string) bool { return strings.HasPrefix(text, orcaterm.Normalize(p)) })
}

// NotePushErase records that draft is about to be cleared from worktree's
// composer, when it is one of the deliverer's lines; for a person's draft it
// does nothing. An error means the note is not stored, so no key may be sent.
// The caller then calls arrived once Orca has taken the input carrying the
// line, or abandoned if it never did: the line is then still due.
func NotePushErase(worktree, draft string) (arrived, abandoned func(), err error) {
	nothing := func() {}
	if !ownLine(draft) {
		return nothing, nothing, nil
	}
	path := pushEraseFile(worktree)
	if path == "" {
		return nil, nil, errors.New("worktree has no git directory")
	}
	note := pushErase{PID: os.Getpid(), At: time.Now().UTC()}
	if err := writePushErase(path, note); err != nil {
		return nil, nil, err
	}
	// Neither can fail in a way that loses the line: a note left behind makes
	// the line due again.
	arrived = func() { _ = os.Remove(path) }
	abandoned = func() {
		note.Ended = true
		_ = writePushErase(path, note)
	}
	return arrived, abandoned, nil
}

func writePushErase(path string, note pushErase) error {
	data, err := json.Marshal(note)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".push-erase-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := errors.Join(writeSync(tmp, data), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// pushNoted says a push has a note on worktree: what its composer no longer
// shows may be a line push erased.
func pushNoted(worktree string) bool {
	path := pushEraseFile(worktree)
	if path == "" {
		return false
	}
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// takePushErase reads worktree's note. running: a push is between its clear and
// its submit, so nothing is typed or settled. A push that ended or died without
// removing the note erased the line: the worker's unproven typings are marked
// as the deliverer marks its own clear (cli#3806), and the note is removed.
func (d *Deliverer) takePushErase(workerID, worktree string) (running bool, err error) {
	path := pushEraseFile(worktree)
	if path == "" {
		return false, nil
	}
	data, err := os.ReadFile(path) // #nosec G304 — a fixed name in the worktree's git directory
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var note pushErase
	gone := d.ProcessGone
	if gone == nil {
		gone = processGone
	}
	if json.Unmarshal(data, &note) == nil && !note.Ended && note.PID > 0 && !gone(note.PID) && time.Since(note.At) < pushEraseLimit {
		return true, nil
	}
	if err := d.Unproven.markErasing(workerID); err != nil {
		return false, err
	}
	// Left in place it would mark every later typing too, and retype it.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return false, nil
}
