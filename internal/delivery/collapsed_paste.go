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
	"strings"
)

// A composer shows a long pasted line as a placeholder that carries none of its
// text (cli#3841), so no prefix says it is ours. Measured through Orca on
// Claude Code 2.1.346 (from 801 characters) and Codex 0.174.0 (from 1001): one
// Backspace removes the whole placeholder, and Enter alone submits the whole
// line. The deliverer remembers the placeholder it reads right after typing
// into a proven-empty composer, and takes that exact one, on that terminal, as
// its own line. Any other is a person's.
var collapsedPaste = map[string]*regexp.Regexp{
	"claude": regexp.MustCompile(`^\[Pasted text #\d+\]$`),
	"codex":  regexp.MustCompile(`^\[Pasted Content \d+ chars\](?: #\d+)?$`),
}

// pasteMemo is the placeholder one worker's line collapsed to. It holds no
// text and no proof: Line is the line's digest.
type pasteMemo struct {
	Terminal string `json:"terminal"`
	Paste    string `json:"paste"`
	Line     string `json:"line"`
}

func lineDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// ownPaste says draft, on terminal, is the placeholder remembered for the
// worker.
func (m pasteMemo) ownPaste(terminal, draft string) bool {
	return m.Paste != "" && m.Terminal == terminal && m.Paste == draft
}

func (s *Unproven) pastePath(workerID string) (string, error) {
	if err := checkWorkerID(workerID); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, workerID+".paste.json"), nil
}

// notePaste remembers m, in this process even when it cannot be written.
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
	data, err := json.Marshal(m)
	if err != nil || os.MkdirAll(s.Dir, 0o700) != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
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

// forgetPaste drops the memory: the composer was read without that
// placeholder, or another line is about to be typed. A file that cannot be
// removed stays forgotten by this process.
func (s *Unproven) forgetPaste(workerID string) {
	path, err := s.pastePath(workerID)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err = os.Remove(path)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		delete(s.pastes, workerID)
		return
	}
	if s.pastes == nil {
		s.pastes = map[string]pasteMemo{}
	}
	s.pastes[workerID] = pasteMemo{}
}

// forgetOtherPaste forgets the placeholder once a read shows a composer
// that no longer holds it: a later one that reads the same is a person's.
func (d *Deliverer) forgetOtherPaste(workerID, draft string) {
	if m := d.Unproven.paste(workerID); m.Paste != "" && !strings.Contains(draft, m.Paste) {
		d.Unproven.forgetPaste(workerID)
	}
}

// notePaste records the placeholder sc shows, if it shows one, as the line just
// typed on terminal.
func (d *Deliverer) notePaste(workerID, terminal, family, draft, line string) {
	if re := collapsedPaste[family]; re != nil && re.MatchString(draft) {
		d.Unproven.notePaste(workerID, pasteMemo{Terminal: terminal, Paste: draft, Line: lineDigest(line)})
	}
}
