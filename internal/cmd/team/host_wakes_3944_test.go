package team

import (
	"context"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

func TestReasonFromNamesTheEventType3944(t *testing.T) {
	event := "task.finished"
	r := &genWakeReason{Kind: gen.WakeKindTask, Task: &gen.DueWakesDueWakesDueWakePageWakesDueWakeReasonsWakeReasonTaskDueTaskReason{Event: "EVENT", EventType: &event, Id: "i1", Handle: "AT9"}}
	if got := reasonFrom(r).Task.Event; got != "task.finished" {
		t.Errorf("event %q", got)
	}
	r.Task.EventType = nil
	if got := reasonFrom(r).Task.Event; got != "event" {
		t.Errorf("event without a type %q", got)
	}
}

// A server lacking both DueTaskReason.alarm and .eventType: the event field is
// dropped first, then the alarm fallback takes over, and the wake is kept.
func TestWakeReadKeepsTheWakeWithoutAlarmAndEventType3944(t *testing.T) {
	both := `{"errors":[{"message":"Cannot query field \"eventType\" on type \"DueTaskReason\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"alarm\" on type \"DueTaskReason\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	s, calls := deliveryFake(t, map[string][]string{
		"DueWakes":        {both, alarmFieldRefused},
		"DueWakesNoAlarm": {alarmWakePage("")},
	})
	page, err := s.Wakes(context.Background())
	if err != nil || len(page.Wakes) != 1 {
		t.Fatalf("page %+v err %v", page, err)
	}
	if got, want := strings.Join(opsOf(calls()), ","), "DueWakes,DueWakes,DueWakesNoAlarm"; got != want {
		t.Fatalf("operations %s, want %s", got, want)
	}
}
