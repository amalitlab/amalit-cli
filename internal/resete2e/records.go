package resete2e

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// StatusRecord is the part of the reset status record (`hadron-team-reset-status.json`, beside the binding) the harness reads.
// The harness does not import the team package: it reads the file as its user does, and a field it does not list is ignored.
type StatusRecord struct {
	ResetID      string     `json:"resetId"`
	Outcome      string     `json:"outcome"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   time.Time  `json:"finishedAt"`
	SignalAt     *time.Time `json:"signalAt"`
	RecoveryLine string     `json:"recoveryLine"`
	ClearReply   string     `json:"clearReply"`
}

// LogEntry is the part of a reset log line (`hadron-team-reset-log.jsonl`) the harness reads: codes, steps and outcomes only.
type LogEntry struct {
	ResetID     string    `json:"resetId"`
	StartedAt   time.Time `json:"startedAt"`
	Step        string    `json:"step"`
	Outcome     string    `json:"outcome"`
	SessionHook bool      `json:"sessionHook"`
	Recovery    *struct {
		WaitedOn string   `json:"waitedOn"`
		Events   []string `json:"events"`
	} `json:"recovery"`
}

// ParseStatusRecord reads the status record.
func ParseStatusRecord(raw []byte) (StatusRecord, error) {
	var s StatusRecord
	if err := json.Unmarshal(raw, &s); err != nil {
		return StatusRecord{}, fmt.Errorf("status record: %w", err)
	}
	return s, nil
}

// LogEntryFor returns the entry of the reset log with this reset ID, and whether it is there. A log line that does not parse is
// skipped (the log is bounded and rotated by its writer); the newest entry with the ID wins.
func LogEntryFor(r io.Reader, resetID string) (LogEntry, bool, error) {
	var found LogEntry
	ok := false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		var e LogEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.ResetID == "" || e.ResetID != resetID {
			continue
		}
		found, ok = e, true
	}
	return found, ok, sc.Err()
}

// FillFromRecords sets the evidence fields the status record and the log carry: the reset's ID, the outcome `--status` reports,
// when the clear finished (the hook's stamp when it judged, else the record's finish) and whether the clear was refused.
func FillFromRecords(e *Evidence, st StatusRecord, log LogEntry, haveLog bool) {
	e.ResetID = st.ResetID
	e.Status = st.Outcome
	e.ClearEndAt = st.FinishedAt
	if st.SignalAt != nil {
		e.ClearEndAt = *st.SignalAt
	}
	e.ClearRefused = st.Outcome == StatusClearRefused || st.ClearReply == "refused"
	if haveLog {
		if e.ResetID == "" {
			e.ResetID = log.ResetID
		}
		e.Refused = log.Outcome == "refused"
	}
}
