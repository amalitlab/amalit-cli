package team

// amalit-cli#4577: the reset log. Every clear-based reset and every refusal before one leaves one line beside the
// session binding saying which step it reached and why; the screen line a classifier could not match is kept apart,
// in its own file, and never anywhere else. Design as built: docs/plans/reset-records-4577.md. #4578 reads these
// records, so the entry below is a versioned contract.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/build"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
)

const (
	// resetLogFile holds one JSON line per attempt, 0600, bounded to the newest resetLogMaxEntries within
	// resetLogMaxAge. It holds no screen text, no prompt text and no path beyond the binding's own.
	resetLogFile       = "hadron-team-reset-log.jsonl"
	resetLogMaxEntries = 200
	resetLogMaxAge     = 90 * 24 * time.Hour

	// resetUnmatchedFile holds the screen line a classifier could not match, 0600, the newest resetUnmatchedMax. It is
	// screen text: it never leaves the host, and it is never printed, posted or put in any --json.
	resetUnmatchedFile = "hadron-team-reset-unmatched.jsonl"
	resetUnmatchedMax  = 20

	resetLogVersion = 1
)

// The step an attempt reached, in order.
const (
	stepCheck        = "check"         // the terminal check before anything is written
	stepTurnEnd      = "turn_end"      // waiting for an idle, empty prompt before the clear
	stepClear        = "clear"         // the clear was sent and refused
	stepRecoveryLine = "recovery_line" // the clear went through; the recovery line did not
	stepRecovery     = "recovery"      // the recovery line was typed
)

// Log-only outcomes; every other outcome is the status record's own.
const (
	logRefused      = "refused"       // the terminal check refused before anything was written
	logNotRecovered = "not_recovered" // cleared, and the recovery line was never typed
)

// recoveryWaitedOnScreen: the recovery line waited on the full screen check; recoveryWaitedOnHook: on the session hook's
// stamp that the clear finished (cli#4578).
const (
	recoveryWaitedOnScreen = "screen"
	recoveryWaitedOnHook   = "hook"
)

// resetLogEntry is one attempt.
type resetLogEntry struct {
	Version int `json:"version"`
	// ResetID is #4576 PR 2's reset ID; "" before it (the report counts those as before IDs).
	ResetID    string         `json:"resetId"`
	StartedAt  time.Time      `json:"startedAt"`
	FinishedAt time.Time      `json:"finishedAt"`
	Worker     string         `json:"worker"`
	SessionID  string         `json:"sessionId"`
	Checkpoint string         `json:"checkpoint"`
	Step       string         `json:"step"`
	Outcome    string         `json:"outcome"`
	Reason     string         `json:"reason"`
	OrcaCode   string         `json:"orcaCode"`
	Calls      []resetLogCall `json:"calls"`
	Recovery   *resetRecovery `json:"recovery"`
	Agent      resetAgent     `json:"agent"`
	CLI        string         `json:"cli"`
	// SessionHook: whether #4578's session hook was on for this reset (it had fired in the session). True also when no
	// stamp came and the screen check judged, where recovery.waitedOn says screen.
	SessionHook bool `json:"sessionHook"`
	// UnmatchedKept: a screen line was kept in resetUnmatchedFile for this attempt. The line itself is never here.
	UnmatchedKept bool `json:"unmatchedKept"`
}

// resetLogCall is one `orca terminal send` the helper made.
type resetLogCall struct {
	Step     string   `json:"step"`
	Class    string   `json:"class"`
	Stages   []string `json:"stages"`
	OrcaCode string   `json:"orcaCode"`
	ExitCode *int     `json:"exitCode"`
	Ms       int64    `json:"ms"`
}

// resetRecovery is what the recovery line waited on, and the recovery events for this reset's ID (#4576 PR 2 records
// them; empty until then).
type resetRecovery struct {
	WaitedOn string   `json:"waitedOn"`
	Events   []string `json:"events"`
}

// resetAgent is the agent tool and its version, as the agent's own AI_AGENT names them; empty when it does not.
type resetAgent struct {
	Tool    string `json:"tool"`
	Version string `json:"version"`
}

// unmatchedRow is one kept screen line.
type unmatchedRow struct {
	At  time.Time `json:"at"`
	Row string    `json:"row"`
}

var (
	agentToolRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	agentVersionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.]{0,39}$`)
)

// resetAgentFrom reads AI_AGENT's `<tool>_<version, dots as dashes>_agent` (claude-code_2-1-358_agent). Anything else
// is no agent: a code-shaped tool and version only, never free text.
func resetAgentFrom(v string) resetAgent {
	rest, ok := strings.CutSuffix(v, "_agent")
	if !ok {
		return resetAgent{}
	}
	tool, version, ok := strings.Cut(rest, "_")
	version = strings.ReplaceAll(version, "-", ".")
	if !ok || !agentToolRe.MatchString(tool) || !agentVersionRe.MatchString(version) {
		return resetAgent{}
	}
	return resetAgent{Tool: tool, Version: version}
}

// resetCodeRe is the shape of a code the log and the report may carry: letters, digits, dots, dashes and underscores,
// no spaces or slashes, bounded (cli#4670; capitals and dashes are legal, cli#2040). Every probe reason and every
// refusal code of the CLI's own has this shape.
var resetCodeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$`)

// codeOrUnknown is s when it has the shape of a code, else "unknown" (also for ""): free text and paths never pass.
func codeOrUnknown(s string) string {
	if resetCodeRe.MatchString(s) {
		return s
	}
	return "unknown"
}

// optionalCode is codeOrUnknown for a code that may be absent: "" stays "".
func optionalCode(s string) string {
	if s == "" {
		return ""
	}
	return codeOrUnknown(s)
}

// thisAgent is the agent this process runs under.
func thisAgent() resetAgent { return resetAgentFrom(os.Getenv("AI_AGENT")) }

// cliVersion is the version this CLI shows.
func cliVersion() string { return build.Display().Version }

// newResetLogEntry fills what every entry carries.
func newResetLogEntry(started time.Time, worker, sessionID, checkpoint, resetID string, agent resetAgent) resetLogEntry {
	return resetLogEntry{
		Version: resetLogVersion, ResetID: resetID, StartedAt: started, Worker: worker, SessionID: sessionID,
		Checkpoint: checkpoint, Calls: []resetLogCall{}, Agent: agent, CLI: cliVersion(),
	}
}

// logCall is one send as the log records it; ok false when nothing was sent.
func logCall(step string, r orca.TypeResult) (resetLogCall, bool) {
	if r.Reply == "" {
		return resetLogCall{}, false
	}
	stages := safeStages(r.Stages)
	if stages == nil {
		stages = []string{}
	}
	return resetLogCall{Step: step, Class: r.Reply, Stages: stages, OrcaCode: optionalCode(r.OrcaCode), ExitCode: r.ExitCode, Ms: r.Elapsed.Milliseconds()}, true
}

// appendResetLog appends one entry and, when unmatched is not empty, keeps that line apart; both files are rewritten
// whole under the binding's lock with their bounds applied, so neither ever grows past them.
func appendResetLog(loc bindingLoc, e resetLogEntry, unmatched string, now time.Time) error {
	return withBindingLockAt(loc, func(h cacheHandle) error { return appendResetLogHeld(h, e, unmatched, now) })
}

// appendResetLogHeld is appendResetLog for a caller that already holds the binding's lock.
func appendResetLogHeld(h cacheHandle, e resetLogEntry, unmatched string, now time.Time) error {
	e.UnmatchedKept = e.UnmatchedKept || unmatched != ""
	entries, _, err := readResetLog(h.loc.dir)
	if err != nil {
		return err
	}
	if err := h.writeAtomic(resetLogFile, jsonLines(boundResetLog(append(entries, e), now))); err != nil {
		return err
	}
	if unmatched == "" {
		return nil
	}
	rows := append(readUnmatchedRows(h.loc.dir), unmatchedRow{At: now.UTC(), Row: unmatched})
	if len(rows) > resetUnmatchedMax {
		rows = rows[len(rows)-resetUnmatchedMax:]
	}
	return h.writeAtomic(resetUnmatchedFile, jsonLines(rows))
}

// jsonLines is one JSON line per value. The values here are plain structs, so a marshal cannot fail; one that did
// would be left out rather than corrupt the file.
func jsonLines[T any](vs []T) []byte {
	var buf bytes.Buffer
	for _, v := range vs {
		raw, err := json.Marshal(v)
		if err != nil {
			continue
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// boundResetLog keeps the newest resetLogMaxEntries that are not older than resetLogMaxAge, oldest first.
func boundResetLog(entries []resetLogEntry, now time.Time) []resetLogEntry {
	cut := now.Add(-resetLogMaxAge)
	kept := entries[:0:0]
	for _, e := range entries {
		if !e.StartedAt.Before(cut) {
			kept = append(kept, e)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].StartedAt.Before(kept[j].StartedAt) })
	if len(kept) > resetLogMaxEntries {
		kept = kept[len(kept)-resetLogMaxEntries:]
	}
	return kept
}

// readResetLog reads a binding directory's log: the entries that parse, and how many lines did not. A missing log is
// no entries.
func readResetLog(dir string) ([]resetLogEntry, int, error) {
	f, err := os.Open(filepath.Join(dir, resetLogFile)) // #nosec G304 -- beside the binding
	if errors.Is(err, fs.ErrNotExist) {
		return []resetLogEntry{}, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }() // read-only: a close error loses nothing
	entries, skipped := []resetLogEntry{}, 0
	err = forEachLogLine(f, resetLogMaxLine, func(line []byte, tooLong bool) {
		line = bytes.TrimSpace(line)
		if tooLong {
			skipped++
			return
		}
		if len(line) == 0 {
			return
		}
		var e resetLogEntry
		if json.Unmarshal(line, &e) != nil || e.Version != resetLogVersion {
			skipped++
			return
		}
		entries = append(entries, e)
	})
	if err != nil {
		return nil, 0, err
	}
	return entries, skipped, nil
}

// resetLogMaxLine is the longest line the reader parses. The writer cannot produce a longer one, so a longer line is
// outside damage: it is counted as skipped and the writer drops it at its next append (cli#4670).
const resetLogMaxLine = 1024 * 1024

// forEachLogLine calls fn for each line of r, without its line ending (the last line needs none). A line whose content
// is over limit bytes (the line ending not counted, so a CRLF line and an unterminated last line count as a terminated
// one) is never held whole: fn gets tooLong true and no bytes for it, and the rest of that line is read and discarded.
// The bytes fn gets are valid only during the call.
func forEachLogLine(r io.Reader, limit int, fn func(line []byte, tooLong bool)) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var line []byte
	tooLong := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !tooLong {
			line = append(line, chunk...)
			if len(line) > limit+2 { // room for a CRLF; the exact check is at the line's end
				tooLong, line = true, nil
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue // the line goes on in the next chunk
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		content := bytes.TrimRight(line, "\r\n")
		switch {
		case tooLong || len(content) > limit:
			fn(nil, true)
		case len(line) > 0:
			fn(content, false)
		}
		line, tooLong = line[:0], false
		if err != nil { // EOF: the last line had no newline, or none follows
			return nil
		}
	}
}

// readUnmatchedRows reads the kept lines; a line that does not parse is dropped at the next write.
func readUnmatchedRows(dir string) []unmatchedRow {
	raw, err := os.ReadFile(filepath.Join(dir, resetUnmatchedFile)) // #nosec G304 -- beside the binding
	if err != nil {
		return nil
	}
	var rows []unmatchedRow
	for _, line := range bytes.Split(raw, []byte("\n")) {
		var r unmatchedRow
		if len(bytes.TrimSpace(line)) > 0 && json.Unmarshal(line, &r) == nil && r.Row != "" {
			rows = append(rows, r)
		}
	}
	return rows
}

// resetLogWriter is the helper's log: one entry per attempt, written whatever became of its status record. The
// bounds are judged at the entry's own finish.
func resetLogWriter(loc bindingLoc) func(resetLogEntry, string) error {
	return func(e resetLogEntry, unmatched string) error {
		now := e.FinishedAt
		if now.IsZero() {
			now = time.Now()
		}
		return appendResetLog(loc, e, unmatched, now)
	}
}
