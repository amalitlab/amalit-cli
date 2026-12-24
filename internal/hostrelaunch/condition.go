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

// The static mismatches between a desired row and this host's config (cli#4425). LOCAL codes: they name why the
// poller will not act on a row on this host (the poller's log, its sweep run line, `host status`); they are never
// sent as a worker report's "relaunch refused" reason, whose closed set is the server's (cor:agt:070:01). Each is
// definite, so unlike RELAUNCH_UNPROVEN_* none of them is a proof that may arrive later.
const (
	FamilyMismatch   = "FAMILY_MISMATCH"   // the row's model family is not the family the host config gives the worker
	WorktreeMismatch = "WORKTREE_MISMATCH" // the row's worktree is not one the host config gives the worker
	NotConfigured    = "NOT_CONFIGURED"    // the host's config has no entry for the worker (not "no launcher profile")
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
