package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// A composer shows a long pasted line as a placeholder that carries none of its
// text (cli#3841), so no prefix says it is ours. Measured through Orca on
// Claude Code 2.1.346 (from 801 characters) and Codex 0.174.0 (from 1001): one
// Backspace removes the whole placeholder, and Enter alone submits the whole
// line. The deliverer remembers the placeholder it reads right after typing
// into a proven-empty composer, and takes that exact one, on that terminal, as
// its own line until a read of the composer shows anything else.
//
// This is weaker evidence than a prefix: Orca gives a draft no identity. A
// Codex placeholder says only the length, and Claude numbers from 1 again when
// it is restarted, so a person's paste that drew the same text on the same
// terminal between two reads would be taken as ours.
var (
	claudePasteShape = regexp.MustCompile(`^\[Pasted text #\d+\]$`)
	// codexPasteShape's number is the line's length in code points.
	codexPasteShape = regexp.MustCompile(`^\[Pasted Content (\d+) chars\]$`)
)

// pasteClear removes a whole placeholder.
const pasteClear = "\x7f"

// collapsedLine says draft is what line, typed into family's composer, may
// have collapsed to.
func collapsedLine(family, draft, line string) bool {
	switch family {
	case "claude":
		return claudePasteShape.MatchString(draft)
	case "codex":
		m := codexPasteShape.FindStringSubmatch(draft)
		return m != nil && m[1] == strconv.Itoa(utf8.RuneCountInString(line))
	}
	return false
}

// pasteMemo is the placeholder one worker's line collapsed to. It holds no
// text and no proof.
type pasteMemo struct {
	Terminal   string `json:"terminal"`
	Paste      string `json:"paste"`
	LineDigest string `json:"lineDigest"`
}

func lineDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// ownPaste says draft, on terminal, is the placeholder remembered.
func (m pasteMemo) ownPaste(terminal, draft string) bool {
	return m.Paste != "" && m.Terminal == terminal && m.Paste == draft
}

func (s *Unproven) pastePath(workerID string) (string, error) {
	if err := checkWorkerID(workerID); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, workerID+".paste.json"), nil
}

// notePaste remembers m, in this process even when it cannot be written. The
// file is replaced whole.
func (s *Unproven) notePaste(workerID string, m pasteMemo) {
	path, err := s.pastePath(workerID)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pastes == nil {
		s.pastes = map[string]pasteMemo{}
	}
	s.pastes[workerID] = m
	if data, err := json.Marshal(m); err == nil {
		_ = s.replace(path, data)
	}
}

// paste is what notePaste last remembered, zero when nothing or unreadable: the
// placeholder is then held as a draft, and no key is sent.
func (s *Unproven) paste(workerID string) pasteMemo {
	var m pasteMemo
	path, err := s.pastePath(workerID)
	if err != nil {
		return m
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if have, ok := s.pastes[workerID]; ok {
		return have
	}
	data, err := os.ReadFile(path) // #nosec G304 — our own state directory
	if err != nil || json.Unmarshal(data, &m) != nil {
		return pasteMemo{}
	}
	return m
}

// forgetPaste drops the memory. A file that cannot be removed is emptied where
// it is; an error means the old memory is still on disk, and only this process
// ignores it.
func (s *Unproven) forgetPaste(workerID string) error {
	path, err := s.pastePath(workerID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err = os.Remove(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		err = os.WriteFile(path, []byte("{}"), 0o600)
	} else {
		err = nil
	}
	if err == nil {
		delete(s.pastes, workerID)
		return nil
	}
	if s.pastes == nil {
		s.pastes = map[string]pasteMemo{}
	}
	s.pastes[workerID] = pasteMemo{}
	return err
}

// forgetChangedPaste drops the memory once a read of the composer on terminal
// shows anything but that placeholder: one that reads the same later is a
// person's. A read that shows no composer (unreadable, unrecognized, a
// question) says nothing about it.
func (d *Deliverer) forgetChangedPaste(workerID, terminal string, state orcaterm.Composer, sc *orcaterm.Screen) error {
	if state == orcaterm.ComposerUnknown || state == orcaterm.ComposerQuestion {
		return nil
	}
	if m := d.Unproven.paste(workerID); m.Paste != "" && !m.ownPaste(terminal, sc.Draft) {
		return d.Unproven.forgetPaste(workerID)
	}
	return nil
}
