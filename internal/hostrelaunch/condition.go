package hostrelaunch

import "errors"

// The missing proofs behind a refusal (cli#3783). Each is the reason a pass
// names instead of the bare Unproven, and a closed code a sweep run line may
// record (cor:agt:070:09). Conditions that already had a code of their own
// (SWEEP_NOT_APPLY, NOT_SHOULD_RUN, IdentityChanged, Pending) keep it.
const (
	UnprovenHostRead     = Unproven + "_HOST_READ"     // the host's desired state could not be read
	UnprovenJournal      = Unproven + "_JOURNAL"       // the local relaunch journal could not be opened
	UnprovenUserBus      = Unproven + "_USER_BUS"      // systemctl --user has no bus to talk to
	UnprovenSystemd      = Unproven + "_SYSTEMD"       // the user scopes could not be listed
	UnprovenDaemonScope  = Unproven + "_DAEMON_SCOPE"  // not exactly one running orca-daemon scope
	UnprovenTerminalList = Unproven + "_TERMINAL_LIST" // the daemon did not list its terminals
	UnprovenWorktree     = Unproven + "_WORKTREE"      // no one configured, contained worktree for the worker
	UnprovenBinding      = Unproven + "_BINDING"       // the worktree has no usable binding
	UnprovenProcess      = Unproven + "_PROCESS"       // the process census proved nothing
)

// MissingProof is a readiness or proof error that names its condition.
type MissingProof struct {
	Condition string
	Err       error
}

func (e *MissingProof) Error() string             { return e.Err.Error() }
func (e *MissingProof) Unwrap() error             { return e.Err }
func (e *MissingProof) RelaunchCondition() string { return e.Condition }

// ConditionOf is the missing proof err names, or fallback when it names none.
func ConditionOf(err error, fallback string) string {
	var named interface{ RelaunchCondition() string }
	if errors.As(err, &named) {
		return named.RelaunchCondition()
	}
	return fallback
}
