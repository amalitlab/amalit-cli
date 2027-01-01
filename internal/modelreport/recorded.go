package modelreport

import (
	"path/filepath"
	"strings"
)

// ReadRecorded reads the model of a session whose transcript the SERVER recorded, for a caller that is not inside the
// tool's hook (the host sweep, cli#4634). Read demands the native session id (and, for Codex, the cwd) as claims it
// verifies against the file's own header; the host has no hook to take them from, so the id is named by the recorded
// file itself: Claude Code's <id>.jsonl, Codex's rollout-…-<id>.jsonl. Read then proves the header says the same id, so a
// file whose name lies reads as unavailable. It is Read with the claims filled in, not a second parser: every check,
// root and budget is Read's. cwds are the candidate working directories of the worker (Codex's header names its cwd);
// the first one Read accepts wins, and none matching is ErrUnavailable like any other proof that fails.
func ReadRecorded(recorded string, cwds []string, roots []string) (string, error) {
	id := nativeIDOf(recorded)
	if id == "" {
		return "", unavailable("recorded transcript name carries no native session id")
	}
	if len(cwds) == 0 {
		cwds = []string{""}
	}
	var last error
	for _, cwd := range cwds {
		model, err := Read(Options{
			Recorded: recorded,
			Claim:    Claim{SessionID: id, TranscriptPath: recorded, Cwd: cwd},
			Roots:    roots,
		})
		if err == nil {
			return model, nil
		}
		last = err
	}
	return "", last
}

// nativeIDOf is the UUID a transcript file name ends with, or "".
func nativeIDOf(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if len(name) < 36 {
		return ""
	}
	id := name[len(name)-36:]
	if !nativeIDRE.MatchString(id) {
		return ""
	}
	return id
}
