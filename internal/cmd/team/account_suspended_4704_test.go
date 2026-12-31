package team

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// cli#4704 item 1: a suspension that lands between collect and delivery is logged as what it is, not as
// server-refused. Nothing is acknowledged either way; the code only says why.
func TestDeliveryCodeOfASuspensionIsAccountSuspended4704(t *testing.T) {
	err := api.MapError(gqlerrorFor4692("ACCOUNT_SUSPENDED"))
	if got := deliveryCodeOf(err); got != "ACCOUNT_SUSPENDED" {
		t.Fatalf("deliveryCodeOf = %q, want ACCOUNT_SUSPENDED", got)
	}
	if !delivery.KnownCode("ACCOUNT_SUSPENDED") {
		t.Fatal("ACCOUNT_SUSPENDED must be in the delivery vocabulary, or callError collapses it to server-refused")
	}
	if got := callError("deliver", deliveryCodeOf(err)).DeliveryCode(); got != "ACCOUNT_SUSPENDED" {
		t.Fatalf("the logged code is %q, want ACCOUNT_SUSPENDED", got)
	}
}

// cli#4704 item 3: retryStart reads the class of the LAST failure, not the first. The tries fail suspended, then
// another transient way, then suspended again: only the waits that follow a suspension take the floor.
func TestRetryStartWaitsByTheLastFailureNotTheFirst4704(t *testing.T) {
	oldB, oldF := platformStartBackoff, suspendedStartFloor
	platformStartBackoff = func(int) time.Duration { return time.Millisecond }
	suspendedStartFloor = 300 * time.Millisecond
	defer func() { platformStartBackoff, suspendedStartFloor = oldB, oldF }()
	suspendedErr := errTransientStart{fmt.Errorf("reading: %w", api.MapError(gqlerrorFor4692("ACCOUNT_SUSPENDED")))}
	otherErr := errTransientStart{errors.New("503")}
	// The slot starts suspended; try 1 fails another way, try 2 fails suspended, try 3 starts.
	script := []error{otherErr, suspendedErr, nil}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var at []time.Time
	t0 := time.Now()
	_, p, err := retryStart(ctx, &hostSlot{err: suspendedErr, emit: func(hostpoller.Event) {}},
		func(context.Context, *hostSlot) (platformHost, *hostpoller.Poller, error) {
			at = append(at, time.Now())
			e := script[len(at)-1]
			if e != nil {
				return platformHost{}, nil, e
			}
			return platformHost{}, &hostpoller.Poller{}, nil
		})
	if err != nil || p == nil || len(at) != 3 {
		t.Fatalf("tries %d, err %v, poller %v", len(at), err, p)
	}
	gaps := []time.Duration{at[0].Sub(t0), at[1].Sub(at[0]), at[2].Sub(at[1])}
	if gaps[0] < 300*time.Millisecond {
		t.Errorf("wait before try 1 (after a suspension) was %v, want the floor", gaps[0])
	}
	if gaps[1] >= 150*time.Millisecond {
		t.Errorf("wait before try 2 (after another failure) was %v, want the short backoff: the first error is being kept", gaps[1])
	}
	if gaps[2] < 300*time.Millisecond {
		t.Errorf("wait before try 3 (after a second suspension) was %v, want the floor", gaps[2])
	}
}
