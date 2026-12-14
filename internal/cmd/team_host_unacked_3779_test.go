package cmd

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/delivery"
)

// cli#3779: `team host status` counts each worker's typed records by the kind
// of wake reason they hold. One count for all of them read as stuck ticks when
// only old task reasons were waiting.
func TestTeamHostStatusSplitsTypedUnackedByKind(t *testing.T) {
	now := time.Now().UTC()
	tick := func(i int) delivery.WakeReason {
		return delivery.WakeReason{Kind: delivery.WakeTick, TickerID: fmt.Sprintf("tk%d", i), LastTickAt: now}
	}
	task := func(i int) delivery.WakeReason {
		return delivery.WakeReason{Kind: delivery.WakeTask, Task: &delivery.TaskReason{EventID: fmt.Sprintf("ev%d", i), Event: "assigned"}}
	}
	stop := func(i int) delivery.WakeReason {
		return delivery.WakeReason{Kind: delivery.WakeStop, Stop: &delivery.StopReason{EventID: fmt.Sprintf("st%d", i), Level: "HALT"}}
	}
	for _, c := range []struct {
		name                string
		typed               []delivery.WakeReason
		acked               []delivery.WakeReason
		ticks, tasks, stops int
	}{
		{name: "one task", typed: []delivery.WakeReason{task(1)}, tasks: 1},
		{name: "one tick", typed: []delivery.WakeReason{tick(1)}, ticks: 1},
		{name: "one stop", typed: []delivery.WakeReason{stop(1)}, stops: 1},
		{name: "an acked record of each kind counts nowhere", typed: []delivery.WakeReason{tick(1), task(1), stop(1)}, acked: []delivery.WakeReason{tick(1), task(1), stop(1)}},
		{name: "a different number of each", typed: []delivery.WakeReason{tick(1), task(1), task(2), stop(1), stop(2), stop(3)}, ticks: 1, tasks: 2, stops: 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := writeHostConfig(t, deliveryOn)
			stateDir := filepath.Dir(cfg)
			book := delivery.NewStatusBook(stateDir)
			book.Observe(delivery.Event{Time: now, Worker: "iris", WorkerID: "wkr1", Kind: delivery.Delivered, Reason: "ack-held", Wake: true})
			if err := book.Step(now, delivery.StepRead); err != nil {
				t.Fatal(err)
			}
			wakes := &delivery.WakeRecords{Dir: filepath.Join(stateDir, "delivery", "wakes")}
			if err := wakes.Typed("wkr1", c.typed, now); err != nil {
				t.Fatal(err)
			}
			for _, r := range c.acked {
				if err := wakes.Acked("wkr1", []string{r.Key()}, now); err != nil {
					t.Fatal(err)
				}
			}
			d := hostStatusJSON(t, cfg).Delivery
			if len(d.Workers) != 1 {
				t.Fatalf("workers %+v", d.Workers)
			}
			w := d.Workers[0]
			if w.TicksUnacked == nil || w.TasksUnacked == nil || w.StopsUnacked == nil {
				t.Fatalf("--json lacks ticksUnacked, tasksUnacked or stopsUnacked: %+v", w)
			}
			if *w.TicksUnacked != c.ticks || *w.TasksUnacked != c.tasks || *w.StopsUnacked != c.stops {
				t.Errorf("ticks %d, tasks %d, stops %d; want %d, %d, %d", *w.TicksUnacked, *w.TasksUnacked, *w.StopsUnacked, c.ticks, c.tasks, c.stops)
			}
			human, err := runHostStatus(t, cfg)
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf(", ticks typed-unacked %d, tasks typed-unacked %d, stops typed-unacked %d, resolved by", c.ticks, c.tasks, c.stops)
			if !strings.Contains(human, want) {
				t.Errorf("human status lacks %q:\n%s", want, human)
			}
		})
	}
}
