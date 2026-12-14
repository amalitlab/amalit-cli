package delivery

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// `team push` clears a composer too, and the line it clears may be one the
// deliverer typed and has not proven submitted (cli#3822). Push does not know
// where the poller keeps its memory or its worker locks, so both use the
// recipient worktree's git directory, which each finds from the terminal: a
// lock held while either acts on the composer, and a note push leaves about a
// line it erases.
const (
	composerLockID    = "hadron-composer"
	pushEraseFileName = "hadron-team-push-erase.json"
)

// pushErase is the note. Arrived: Orca took the input carrying the line, so it
// only still has to be removed.
type pushErase struct {
	Arrived bool `json:"arrived,omitempty"`
}

// composerDir is worktree's git directory, "" when it has none: push reaches no
// other worktree.
func composerDir(worktree string) string {
	dir, state := bindingDir(worktree)
	if state != bindingDirGit {
		return ""
	}
	return dir
}

func pushEraseFile(worktree string) string {
	dir := composerDir(worktree)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, pushEraseFileName)
}

// ownLine says draft is a line the deliverer types.
func ownLine(draft string) bool {
	text := orcaterm.Normalize(draft)
	return slices.ContainsFunc(OwnPrefixes, func(p string) bool { return strings.HasPrefix(text, orcaterm.Normalize(p)) })
}

// ClaimComposer takes worktree's composer lock: no deliverer and no other push
// acts on the composer until release. ErrBusy means one of them has it; any
// other error that the lock cannot be made there.
func ClaimComposer(worktree string) (release func(), err error) {
	dir := composerDir(worktree)
	if dir == "" {
		return nil, errors.New("worktree has no git directory")
	}
	release, _, err = acquireWorkerLock(dir, composerLockID)
	if !errors.Is(err, ErrBusy) {
		return release, err
	}
	// A lock that cannot be made reads as held: tell the two apart.
	probe, perr := os.CreateTemp(dir, ".composer-probe-*")
	if perr != nil {
		return nil, perr
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())
	return nil, ErrBusy
}

// claimComposers claims every worktree a recipient's terminal may be in. busy:
// one is held, and nothing may be read or typed. A worktree where no lock can be
// made is left unclaimed. Push does the same where it can make none, and clears
// no delivery line there. The limit is one-sided: where push cannot write the
// git directory but this poller can, the poller claims while push goes on
// unclaimed, so the two are not kept apart.
func claimComposers(worktrees []string) (release func(), busy bool) {
	var held []func()
	release = func() {
		for _, r := range held {
			r()
		}
	}
	for _, w := range worktrees {
		r, err := ClaimComposer(w)
		if errors.Is(err, ErrBusy) {
			release()
			return func() {}, true
		}
		if err == nil {
			held = append(held, r)
		}
	}
	return release, false
}

// NotePushErase records, under the composer claim, that the deliverer's line in
// worktree's composer is about to be cleared; for a person's draft it does
// nothing. An error means the note is not stored, so no key may be sent. The
// caller calls arrived once Orca has taken the input carrying the line; without
// that call the line is still due.
func NotePushErase(worktree, draft string) (arrived func(), err error) {
	if !ownLine(draft) {
		return func() {}, nil
	}
	path := pushEraseFile(worktree)
	if path == "" {
		return nil, errors.New("worktree has no git directory")
	}
	if err := writePushErase(path, pushErase{}); err != nil {
		return nil, err
	}
	return func() {
		// Said in place first, so a note that cannot be removed does not make a
		// delivered line due again. Removing it may then fail harmlessly.
		if data, err := json.Marshal(pushErase{Arrived: true}); err == nil {
			_ = os.WriteFile(path, data, 0o600)
		}
		_ = os.Remove(path)
	}, nil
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

// takePushErase reads worktree's note, under the composer claim: no push is
// part way. A line it erased and did not get to the agent is marked in the
// worker's unproven memory as the deliverer marks its own clear (cli#3806), and
// the note is removed.
func (d *Deliverer) takePushErase(workerID, worktree string) error {
	path := pushEraseFile(worktree)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path) // #nosec G304 — a fixed name in the worktree's git directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var note pushErase
	if json.Unmarshal(data, &note) == nil && note.Arrived {
		_ = os.Remove(path)
		return nil
	}
	if err := d.Unproven.markErasing(workerID); err != nil {
		return err
	}
	// Left in place it would mark every later typing too, and retype it.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
