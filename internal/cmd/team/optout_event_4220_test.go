package team

import (
	"context"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// cli#4220 F7: an eventType renames only an EVENT wake, and is bounded.
func TestEventNamedOnlyRenamesAnEventWake4220(t *testing.T) {
	typ := "task.finished"
	blank := "  "
	long := strings.Repeat("x", 200)
	cases := []struct {
		name  string
		event string
		typ   *string
		want  string
	}{
		{"an EVENT wake takes the type", string(gen.TaskWakeEventEvent), &typ, "task.finished"},
		{"an EVENT wake without one keeps the event", string(gen.TaskWakeEventEvent), nil, string(gen.TaskWakeEventEvent)},
		{"a blank type is no type", string(gen.TaskWakeEventEvent), &blank, string(gen.TaskWakeEventEvent)},
		{"another wake that carries a type is not renamed", "ASSIGNED", &typ, "ASSIGNED"},
		{"a long type is cut and marked", string(gen.TaskWakeEventEvent), &long, strings.Repeat("x", maxEventTypeRunes) + "…"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := eventNamed(c.event, c.typ); got != c.want {
				t.Errorf("eventNamed(%q) = %q, want %q", c.event, got, c.want)
			}
		})
	}
}

// cli#4220 F8: an opt-out whose ticker the server did not name, and one that ended, read plainly.
func TestOptOutText4220(t *testing.T) {
	bell, esc := "2026\x07", "\x1b[31mx"
	urn, at, why := "hrn:ticker:acme.com:ops:standup", "2026-12-02T00:00:00Z", "ticker deleted"
	cases := []struct {
		name string
		in   wakeOptOutDTO
		want string
	}{
		{"named, active", wakeOptOutDTO{TickerID: "t1", TickerURN: &urn, TickerName: "standup", CreatedAt: "2026-12-01T00:00:00Z"}, "standup (hrn:ticker:acme.com:ops:standup) since 2026-12-01T00:00:00Z"},
		{"no name, id only", wakeOptOutDTO{TickerID: "t1", CreatedAt: "2026-12-01T00:00:00Z"}, "t1 since 2026-12-01T00:00:00Z"},
		{"nothing named", wakeOptOutDTO{CreatedAt: "2026-12-01T00:00:00Z"}, "a ticker the server did not name since 2026-12-01T00:00:00Z"},
		{"ended with a reason", wakeOptOutDTO{TickerID: "t1", TickerName: "standup", CreatedAt: "2026-12-01T00:00:00Z", EndedAt: &at, EndedReason: &why}, "standup (t1) since 2026-12-01T00:00:00Z, ended 2026-12-02T00:00:00Z (ticker deleted)"},
		{"control characters in every server value are neutralised", wakeOptOutDTO{TickerID: "t\x1b[31m1", TickerName: "stand\nup", CreatedAt: "2026\x07", EndedAt: &bell, EndedReason: &esc}, "stand up (t [31m1) since 2026 , ended 2026  ( [31mx)"},
		{"ended without one", wakeOptOutDTO{TickerID: "t1", TickerName: "standup", CreatedAt: "2026-12-01T00:00:00Z", EndedAt: &at}, "standup (t1) since 2026-12-01T00:00:00Z, ended 2026-12-02T00:00:00Z"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := optOutText(c.in); got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

const eventTypeRefused4220 = `{"errors":[{"message":"Cannot query field \"eventType\" on type \"DueTaskReason\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

// cli#4220 F3: the host poller keeps ONE wrapped client, so a server without eventType costs one rejected request, once,
// and every later poll sends one request without the field. deliveryFake answers from a queue and ignores the query, so
// the operation names alone cannot tell a remembered rejection from a fresh wrapper per poll (which sends the same four
// requests); the documents sent can: only the first selects eventType (cli#4259).
func TestThePollerRemembersAServerWithoutEventType4220(t *testing.T) {
	s, calls := deliveryFake(t, map[string][]string{
		"DueWakes": {eventTypeRefused4220, alarmWakePage(""), alarmWakePage(""), alarmWakePage("")},
	})
	for i := 0; i < 3; i++ {
		if _, err := s.Wakes(context.Background()); err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
	}
	got := calls()
	if ops, want := strings.Join(opsOf(got), ","), "DueWakes,DueWakes,DueWakes,DueWakes"; ops != want {
		t.Fatalf("operations %s, want %s: a rejected request and its resend once, then one request a poll", ops, want)
	}
	if !strings.Contains(got[0].query, "eventType") {
		t.Errorf("the first poll asks for eventType: %q", got[0].query)
	}
	for i, c := range got[1:] {
		if strings.Contains(c.query, "eventType") {
			t.Errorf("request %d selects eventType after the server rejected it: the rejection was not remembered", i+2)
		}
	}
}
