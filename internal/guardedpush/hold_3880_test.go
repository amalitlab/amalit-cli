package guardedpush

import (
	"context"
	"testing"
	"time"
)

// cli#3880: a named hold that appears after the first read, on the last read
// before the send, stops the send under that name and sends no key.
func TestHoldAppearingBeforeSendSendsNothing3880(t *testing.T) {
	now := time.Unix(0, 0)
	reads, keys := 0, 0
	e := Engine{
		Now:   func() time.Time { return now },
		Sleep: func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil },
		Observe: func(context.Context) (Frame, error) {
			f := Frame{Identity: "t", Family: "claude", State: Idle, Empty: true}
			// First the identity read, then the waiting read, then pre-send.
			if reads++; reads > 2 {
				f.Hold = "plan-mode"
			}
			return f, nil
		},
		Clear:  func(context.Context, string) error { keys++; return nil },
		Submit: func(context.Context, string) error { keys++; return nil },
		Locked: func(_ string, work func(func() bool) Result) Result { return work(func() bool { return true }) },
	}
	r := e.Run(context.Background(), Request{Sender: "Iris", Message: "hello", Attempt: "0123456789abcdef"},
		Options{Wait: time.Minute, DraftWait: time.Minute, Stable: 30 * time.Second, Confirm: 10 * time.Second, Poll: time.Second})
	if r.Outcome != HeldUnknown || r.Reason != "plan-mode" || keys != 0 {
		t.Errorf("result %+v, %d keys; want held plan-mode and none", r, keys)
	}
}
