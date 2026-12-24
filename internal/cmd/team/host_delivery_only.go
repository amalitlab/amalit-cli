package team

import (
	"context"
	"fmt"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/upgrade"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// A macOS machine runs `team host run` as a delivery-only host (hadron-cli#4142): it delivers chat
// messages and task wakes, and carries out nothing that needs a Linux process table or pidfd.

// deliveryOnlyWhy is the sentence a delivery-only poller puts in the reason of a worker.start or worker.end it
// fails.
const deliveryOnlyWhy = "this host does not launch or end agents (that needs Linux)"

// deliveryOnlyDetail is what `host run` says once at start on such a machine: each thing that is not done here.
const deliveryOnlyDetail = "this machine is macOS, not Linux, so this host delivers chat messages and task wakes but does not launch, relaunch or stop agents, does not detect duplicate chats, and `host move` is refused (each needs Linux); " +
	"worker.start and worker.end are reported FAILED with " + hostpoller.DeliveryOnlyCode + "; start each worker's chat by hand in its worktree and bind it"

// deliveryOnlyHost reports whether a host on this OS only delivers: macOS. Any other OS that is not Linux keeps
// the refusal (OrcaLaunchPlatformError): its occupancy scan and census have not been made to fail closed.
func deliveryOnlyHost(goos string) bool { return goos == "darwin" }

func emitDeliveryOnly(emit func(hostpoller.Event)) {
	emit(hostpoller.Event{Time: time.Now(), Kind: "delivery-only", Outcome: "delivery-only", Detail: deliveryOnlyDetail})
}

// emitVersionCheck reports once, at start, whether this build is out of date (hadron-cli#4142). It is advice:
// whatever the lookup finds, nothing here fails, and a lookup that cannot be answered says "unknown" with one of
// the lookup's own fixed phrases (upgrade.lookupLatestRelease), never a response body.
func emitVersionCheck(ctx context.Context, emit func(hostpoller.Event)) {
	c := hostVersionCheck(ctx)
	var detail string
	switch c.Outcome {
	case upgrade.CheckOutdated:
		detail = fmt.Sprintf("this CLI is %s and the latest release is %s; run `amalit upgrade` to see how to update it", c.Current, c.Latest)
	case upgrade.CheckCurrent:
		detail = fmt.Sprintf("this CLI is %s, the latest release", c.Current)
	case upgrade.CheckUnknown:
		detail = fmt.Sprintf("this CLI is %s; whether it is the latest release could not be told: %s", c.Current, c.Err)
	default:
		detail = fmt.Sprintf("this CLI is %s, not a release build, so it is not compared with the latest release", c.Current)
	}
	emit(hostpoller.Event{Time: time.Now(), Kind: "cli-version", Outcome: c.Outcome, Detail: detail})
}
