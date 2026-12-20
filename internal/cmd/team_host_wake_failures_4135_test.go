package cmd

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// cli#4135: `team host status` warns, with the count and the time of the first failure, once the poller has
// seen WakeFailureLimit failed wake reads in a row; a read that answered clears it.
func TestTeamHostStatusWarnsOfARunOfFailedWakeReads4135(t *testing.T) {
	cfg := writeHostConfig(t, deliveryOn)
	stateDir := filepath.Dir(cfg)
	first := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Second)
	// The step code is the poller's own verdict for the step and is separate from the wake read (a wake-only scope
	// refusal beside good batches makes the step read-failed while the run it leaves alone is still counted), so the
	// helper takes it: the warning must not depend on it (cli#4160).
	observe := func(read delivery.WakeRead, step ...string) {
		code := delivery.StepRead
		if len(step) > 0 {
			code = step[0]
		}
		book := delivery.NewStatusBook(stateDir)
		book.ObserveWakes(read)
		if err := book.Step(time.Now().UTC(), code); err != nil {
			t.Fatal(err)
		}
	}

	// Kills: warning too early (off by one).
	observe(delivery.WakeRead{At: first, Read: delivery.StepReadFailed, Failures: delivery.WakeFailureLimit - 1, FailingSince: first})
	d := hostStatusJSON(t, cfg).Delivery
	if d.WakeReadWarning || d.WakeFailures != delivery.WakeFailureLimit-1 {
		t.Fatalf("9 failures: %+v", d)
	}
	human, err := runHostStatus(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(human, "WARNING") {
		t.Fatalf("a warning at 9:\n%s", human)
	}

	// Kills: a warning only past the limit (the 10th failure is the one that reports).
	observe(delivery.WakeRead{At: first, Read: delivery.StepReadFailed, Failures: delivery.WakeFailureLimit, FailingSince: first})
	if d = hostStatusJSON(t, cfg).Delivery; !d.WakeReadWarning {
		t.Fatalf("no warning at exactly %d failures: %+v", delivery.WakeFailureLimit, d)
	}

	// Kills: no warning at the limit, or one without the count or the first failure's time.
	observe(delivery.WakeRead{At: first, Read: delivery.StepReadFailed, Failures: delivery.WakeFailureLimit + 2, FailingSince: first})
	d = hostStatusJSON(t, cfg).Delivery
	if !d.WakeReadWarning || d.WakeFailures != 12 || d.WakeFailingSince == nil || *d.WakeFailingSince != first.Format(time.RFC3339) {
		t.Fatalf("12 failures: %+v", d)
	}
	human, _ = runHostStatus(t, cfg)
	want := "WARNING: 12 wake reads in a row have failed since " + first.Format(time.RFC3339)
	if !strings.Contains(human, want) {
		t.Fatalf("human status lacks %q:\n%s", want, human)
	}

	// Kills: a warning that reads the step code instead of the run (a failed step must not add or hide it).
	observe(delivery.WakeRead{At: first, Read: delivery.StepReadFailed, Failures: delivery.WakeFailureLimit + 2, FailingSince: first}, delivery.StepReadFailed)
	if d = hostStatusJSON(t, cfg).Delivery; !d.WakeReadWarning || d.WakeFailures != 12 {
		t.Fatalf("12 failures on a read-failed step: %+v", d)
	}
	observe(delivery.WakeRead{At: first, Read: delivery.StepReadFailed, Failures: delivery.WakeFailureLimit - 1, FailingSince: first}, delivery.StepReadFailed)
	if d = hostStatusJSON(t, cfg).Delivery; d.WakeReadWarning {
		t.Fatalf("9 failures on a read-failed step must not warn: %+v", d)
	}
	observe(delivery.WakeRead{At: first, Read: delivery.StepReadFailed, Failures: delivery.WakeFailureLimit + 2, FailingSince: first})

	// Kills: a warning that outlives the run.
	observe(delivery.WakeRead{At: time.Now().UTC(), Read: delivery.StepRead})
	d = hostStatusJSON(t, cfg).Delivery
	human, _ = runHostStatus(t, cfg)
	if d.WakeReadWarning || d.WakeFailures != 0 || d.WakeFailingSince != nil || strings.Contains(human, "WARNING") {
		t.Fatalf("after a read that answered: %+v\n%s", d, human)
	}
}
