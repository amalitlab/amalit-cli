package team

import (
	"context"
	"fmt"
	"os"

	"github.com/hadron-memory/hadron-cli/internal/cmd/orca"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	tp "github.com/hadron-memory/hadron-cli/internal/terminalprobe"
)

// hadron-cli#6368: a worker's own reset refuses while a person is typing into its terminal. "A person is attached"
// is not inferred from anything stored: the signal is what the terminal shows at the moment of the reset, read the
// way `hadron orca terminal input` reads it. Advice computed on demand, never a platform fact.
//
// A host-run worker runs this command mid-turn, so its screen is always busy: busy is never a refusal here (that is
// `orca terminal context reset`'s gate, for a host typing from outside). Only the prompt box counts.
//
// LIMITS, stated in the command help: a message a person already sent and that is queued behind the turn sits
// outside the prompt box and is not detected; a person present but silent is not detectable; and `pinOwnAgent` pins
// nothing off Linux and on the exit-helper path, so those hosts get no check.

const (
	refusalDraft      = "draft"
	refusalMenu       = "menu_or_question"
	refusalNoTerminal = "no_terminal"
	refusalOrca       = "orca_unreachable"
	refusalProbe      = "probe_failed"
	refusalNoBinding  = "no_binding"
)

// readOwnInput reads the prompt box of this worker's terminal. A variable only so a test can stand in for Orca.
var readOwnInput = orca.ReadWorkerInput

// SetOwnInputReaderForTest replaces the terminal read and returns a restore func. TESTS ONLY, not goroutine-safe.
func SetOwnInputReaderForTest(fn func(ctx context.Context, f *cmdutil.Factory, workerID string) (tp.InputResult, error)) func() {
	old := readOwnInput
	readOwnInput = fn
	return func() { readOwnInput = old }
}

// ownHostRun is whether this command runs inside a host-launched agent: the same proof the end of the reset uses
// (the pid the Orca launch exported, an ancestor of this command). The pin is released at once; the reset pins
// again when it ends the agent.
func ownHostRun() bool {
	a, ok := pinOwnAgent(os.Getenv(AgentPIDEnv))
	if ok {
		a.close()
	}
	return ok
}

// terminalRefusal is why the reset must not run now, "" when it may. It reads nothing for a worker that is not
// host-run, and writes nothing at all.
func terminalRefusal(ctx context.Context, f *cmdutil.Factory) string {
	if !ownHostRun() {
		return ""
	}
	b, _, err := readBindingFile(ctx)
	if err != nil || b == nil || b.WorkerID == "" {
		// Fail closed: a host-run worker whose binding cannot be read is not checked and not reset either, so a
		// later successful read inside the reset can never get past the check.
		return refusalNoBinding
	}
	res, err := readOwnInput(ctx, f, b.WorkerID)
	if err != nil {
		switch exitcode.FromError(err) {
		case exitcode.NotFound:
			return refusalNoTerminal
		case exitcode.OrcaUnreachable:
			return refusalOrca
		}
		return refusalProbe
	}
	switch res.Input {
	case tp.InputEmpty:
		return ""
	case tp.InputDraft:
		return refusalDraft
	case tp.InputMenu:
		return refusalMenu
	}
	if res.Reason != nil {
		return string(*res.Reason)
	}
	return string(tp.Unrecognized)
}

// refuseResetContext is the refusal as an error: exit 5, with the reason and the way past it.
func refuseResetContext(reason string) error {
	return exitcode.Newf(exitcode.Conflict, "reset-context refused (%s): this worker's terminal %s. Nothing was written and nothing was ended. Wait, or ask the person; pass --no-terminal-check only when sure nobody is there", reason, refusalWhy(reason))
}

func refusalWhy(reason string) string {
	switch reason {
	case refusalDraft:
		return "has text typed into its prompt box that a reset would throw away"
	case refusalMenu:
		return "has a menu or question open"
	case refusalNoTerminal:
		return "was not found on this host, so its screen cannot be read"
	case refusalOrca:
		return "cannot be read: Orca did not answer"
	case refusalNoBinding:
		return "has no readable session binding, so its terminal cannot be looked up"
	}
	return fmt.Sprintf("could not be read (%s)", reason)
}
