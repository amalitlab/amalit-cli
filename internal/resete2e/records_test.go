package resete2e

import (
	"strings"
	"testing"
	"time"
)

func TestParseStatusRecordAndFill(t *testing.T) {
	st, err := ParseStatusRecord([]byte(`{"version":1,"resetId":"r1","outcome":"cleared","startedAt":"2027-01-01T10:00:00Z","finishedAt":"2027-01-01T10:00:09Z","signalAt":"2027-01-01T10:00:07Z","recoveryLine":"typed","clearReply":"accepted","unknown":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var e Evidence
	FillFromRecords(&e, st, LogEntry{}, false)
	if e.ResetID != "r1" || e.Status != StatusCleared || e.ClearRefused || e.Refused {
		t.Fatalf("%+v", e)
	}
	if want := time.Date(2027, 1, 1, 10, 0, 7, 0, time.UTC); !e.ClearEndAt.Equal(want) {
		t.Fatalf("clear end %v, want the hook's stamp %v", e.ClearEndAt, want)
	}
}

func TestFillFromRecordsRefusals(t *testing.T) {
	var e Evidence
	FillFromRecords(&e, StatusRecord{ResetID: "r2", Outcome: StatusClearRefused, ClearReply: "refused"}, LogEntry{Outcome: "refused"}, true)
	if !e.ClearRefused || !e.Refused || e.Status != StatusClearRefused {
		t.Fatalf("%+v", e)
	}
}

func TestLogEntryForPicksTheNewestWithTheID(t *testing.T) {
	log := `{"resetId":"a","step":"turn_end","outcome":"refused"}
garbage
{"resetId":"b","step":"recovery","outcome":"cleared","sessionHook":true,"recovery":{"waitedOn":"hook","events":["x"]}}
{"resetId":"b","step":"recovery","outcome":"cleared","sessionHook":false}
`
	e, ok, err := LogEntryFor(strings.NewReader(log), "b")
	if err != nil || !ok || e.SessionHook {
		t.Fatalf("%+v %v %v", e, ok, err)
	}
	if _, ok, _ := LogEntryFor(strings.NewReader(log), "zzz"); ok {
		t.Fatal("found an entry for an unknown ID")
	}
	if _, ok, _ := LogEntryFor(strings.NewReader(`{"resetId":"","outcome":"x"}`), ""); ok {
		t.Fatal("an empty ID matched")
	}
}
