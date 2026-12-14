package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/delivery"
)

// cli#3795: a record store `team host status` cannot read has no count. It
// used to show 0, which reads as an empty queue. Each store fails on its own.
func TestTeamHostStatusSaysWhenACountIsUnavailable(t *testing.T) {
	now := time.Now().UTC()
	const (
		confirmedCount = ", confirmed-unacked 1,"
		confirmedGone  = ", confirmed-unacked unavailable,"
		typedCount     = ", ticks typed-unacked 0, tasks typed-unacked 1, stops typed-unacked 0, resolved by"
		typedGone      = ", ticks typed-unacked unavailable, tasks typed-unacked unavailable, stops typed-unacked unavailable, resolved by"
	)
	for _, c := range []struct {
		name            string
		broken          []string // the stores made unreadable
		confirmed       int
		tasks           int
		confirmedUnread bool
		typedUnread     bool
		text            []string
	}{
		{name: "both stores read", confirmed: 1, tasks: 1, text: []string{confirmedCount, typedCount}},
		{name: "confirmed records unreadable", broken: []string{"records"}, tasks: 1, confirmedUnread: true, text: []string{confirmedGone, typedCount}},
		{name: "wake records unreadable", broken: []string{"wakes"}, confirmed: 1, typedUnread: true, text: []string{confirmedCount, typedGone}},
		{name: "both unreadable", broken: []string{"records", "wakes"}, confirmedUnread: true, typedUnread: true, text: []string{confirmedGone, typedGone}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := writeHostConfig(t, deliveryOn)
			stateDir := filepath.Dir(cfg)
			book := delivery.NewStatusBook(stateDir)
			book.Observe(delivery.Event{Time: now, Worker: "iris", WorkerID: "wkr1", Kind: delivery.Delivered, Reason: "ack-held", Wake: true})
			if err := book.Step(now, delivery.StepRead); err != nil {
				t.Fatal(err)
			}
			records := &delivery.Records{Dir: filepath.Join(stateDir, "delivery", "records")}
			if err := records.Put(delivery.Batch{WorkerID: "wkr1", BatchKey: "b1", Ranges: []delivery.Range{{ChannelID: "ch", FromSeq: 1, ThroughSeq: 1, Seqs: []int{1}}}}, now); err != nil {
				t.Fatal(err)
			}
			wakes := &delivery.WakeRecords{Dir: filepath.Join(stateDir, "delivery", "wakes")}
			if err := wakes.Typed("wkr1", []delivery.WakeReason{{Kind: delivery.WakeTask, Task: &delivery.TaskReason{EventID: "ev1", Event: "assigned"}}}, now); err != nil {
				t.Fatal(err)
			}
			for _, store := range c.broken {
				// A file where the worker's directory belongs fails the
				// listing for every user, root included.
				dir := filepath.Join(stateDir, "delivery", store, "wkr1")
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dir, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			d := hostStatusJSON(t, cfg).Delivery
			if len(d.Workers) != 1 {
				t.Fatalf("workers %+v", d.Workers)
			}
			w := d.Workers[0]
			switch {
			case w.TasksUnacked == nil:
				t.Fatalf("--json lacks tasksUnacked: %+v", w)
			case w.ConfirmedUnackedUnavailable == nil || w.TypedUnackedUnavailable == nil:
				t.Error("--json lacks confirmedUnackedUnavailable or typedUnackedUnavailable")
			case *w.ConfirmedUnackedUnavailable != c.confirmedUnread || *w.TypedUnackedUnavailable != c.typedUnread:
				t.Errorf("unavailable: confirmed %t, typed %t; want %t, %t", *w.ConfirmedUnackedUnavailable, *w.TypedUnackedUnavailable, c.confirmedUnread, c.typedUnread)
			}
			if w.ConfirmedUnacked != c.confirmed || *w.TasksUnacked != c.tasks {
				t.Errorf("confirmed %d, tasks %d; want %d, %d", w.ConfirmedUnacked, *w.TasksUnacked, c.confirmed, c.tasks)
			}
			human, err := runHostStatus(t, cfg)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range c.text {
				if !strings.Contains(human, want) {
					t.Errorf("human status lacks %q:\n%s", want, human)
				}
			}
			raw, err := runHostStatus(t, cfg, "--json")
			if err != nil {
				t.Fatal(err)
			}
			// No store path and no reason key, in either output.
			for _, leak := range []string{"ev1", filepath.Join("delivery", "records"), filepath.Join("delivery", "wakes")} {
				if strings.Contains(human, leak) || strings.Contains(raw, leak) {
					t.Errorf("status shows %q:\n%s\n%s", leak, human, raw)
				}
			}
		})
	}
}
