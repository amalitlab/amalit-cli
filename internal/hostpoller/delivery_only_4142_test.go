package hostpoller

import (
	"strings"
	"testing"
)

// hadron-cli#4142: a machine that is not Linux runs `team host run` as a delivery-only host. It launches and ends
// nothing: each such operation is failed with a fixed leading code and changes nothing, and the occupancy check
// that guards worktree.remove fails closed where it cannot read a process table.

const deliveryOnlyWhy = "this host does not launch or end agents (needs Linux)"

func TestDeliveryOnlyHostFailsAStartWithAFixedCodeAndLaunchesNothing4142(t *testing.T) {
	p, srv, host := testPoller(t)
	p.SetDeliveryOnly(deliveryOnlyWhy)
	srv.batches = [][]Operation{{startOp()}}
	step(t, p)
	r := only(t, srv)
	if r.outcome != Failed || !strings.HasPrefix(r.reason, "HOST_DELIVERY_ONLY:") {
		t.Fatalf("a start on a delivery-only host is FAILED with the leading code HOST_DELIVERY_ONLY; got %+v", r)
	}
	if !strings.Contains(r.reason, deliveryOnlyWhy) {
		t.Errorf("the reason says why: %q", r.reason)
	}
	if len(host.launches) != 0 || len(host.created) != 0 || len(host.prompts) != 0 || len(host.resets) != 0 {
		t.Errorf("nothing is launched, created, typed or reset: launches %d, created %v, prompts %v, resets %v", len(host.launches), host.created, host.prompts, host.resets)
	}
}

func TestDeliveryOnlyHostFailsAnEndWholeAndTypesNoEndPrompt4142(t *testing.T) {
	p, srv, host := testPoller(t)
	p.SetDeliveryOnly(deliveryOnlyWhy)
	srv.batches = [][]Operation{{endOp()}}
	step(t, p)
	r := only(t, srv)
	if r.outcome != Failed || !strings.HasPrefix(r.reason, "HOST_DELIVERY_ONLY:") {
		t.Fatalf("an end on a delivery-only host is FAILED with the leading code HOST_DELIVERY_ONLY; got %+v", r)
	}
	if len(host.prompts) != 0 || len(host.stopped) != 0 {
		t.Errorf("a hand-started chat is the person's to end: no prompt %v, no stop %v", host.prompts, host.stopped)
	}
}

func TestAHostThatCanLaunchStillStartsWorkers4142(t *testing.T) {
	p, srv, host := testPoller(t)
	srv.notDone["s1"] = 3
	srv.batches = [][]Operation{{startOp()}}
	step(t, p)
	if r := only(t, srv); r.outcome != Succeeded || len(host.launches) != 1 {
		t.Fatalf("a poller that is not delivery-only starts as before: %+v, %d launches", r, len(host.launches))
	}
}
