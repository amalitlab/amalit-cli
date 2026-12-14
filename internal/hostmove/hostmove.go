// Package hostmove is the order rule of `team host move` (hadron-cli#3784): a
// worker with an open session moves to another host and resumes that same
// session there.
//
// The two halves run on two machines. Source runs on the host the worker
// leaves: it is the only place its agent can be stopped without ending the
// session, and the only place the stop can be observed. It ends by issuing a
// Receipt, which only exists once a census found no agent left. Target runs on
// the host the worker moves to and launches nothing without that receipt, so
// step 4 cannot run before step 3 (the source must stop before the target
// resumes, or two agents drive one session).
//
// It adds no host operation type and never calls worker.start or worker.end
// (cor:agt:070:03, cor:agt:020:03).
package hostmove

import (
	"context"
	"errors"
)

// ReceiptVersion is the shape of Receipt this CLI writes and accepts.
const ReceiptVersion = 1

// Receipt is what the source run hands the target run: which session was left
// agentless on which host. It carries ids and name tokens only.
type Receipt struct {
	Version   int    `json:"version"`
	AppID     string `json:"appId"`
	WorkerID  string `json:"workerId"`
	SessionID string `json:"sessionId"`
	From      string `json:"from"`
	To        string `json:"to"`
	StoppedAt string `json:"stoppedAt"`
}

// Move names one move.
type Move struct {
	AppID    string
	WorkerID string
	From     string
	To       string
}

// Binding is what a worktree's session binding says.
type Binding struct {
	Dir       string
	WorkerID  string
	SessionID string
}

// Session is the server's view of a worker session.
type Session struct {
	WorkerID string
	Ended    bool
	Live     bool
}

// SourceDeps is what the source half reads and does.
type SourceDeps struct {
	// Binding is the worker's worktree binding on this machine.
	Binding func(context.Context) (Binding, error)
	Session func(ctx context.Context, sessionID string) (Session, error)
	// CallerInside reports whether this very command runs under an agent in dir.
	CallerInside func(ctx context.Context, dir string) (bool, error)
	// Preflight refuses, before any write, a move that could not finish.
	Preflight      func(context.Context) error
	CreateWorktree func(context.Context) error
	Unassign       func(context.Context) error
	Assign         func(context.Context) error
	// SourceStillRuns reports whether the source host's desired state still
	// has the platform running the worker there.
	SourceStillRuns func(context.Context) (bool, error)
	// WaitIdle returns once the source agent is proven idle, or errs.
	WaitIdle func(ctx context.Context, dir string) error
	Stop     func(ctx context.Context, dir string) error
	// Census counts the agents in dir; an incomplete read is an error.
	Census func(ctx context.Context, dir string) (int, error)
	Now    func() string
}

// TargetDeps is what the target half reads and does.
type TargetDeps struct {
	Session func(ctx context.Context, sessionID string) (Session, error)
	// Assigned reports whether the App's record puts the worker on host.
	Assigned func(ctx context.Context, host string) (bool, error)
	// Worktree is the worker's worktree on this machine, and its binding if
	// one is written there (nil for none).
	Worktree func(context.Context) (dir string, bound *Binding, err error)
	Census   func(ctx context.Context, dir string) (int, error)
	// ResumeClaim writes a resume claim for a session no longer live.
	ResumeClaim func(ctx context.Context, sessionID string) error
	Launch      func(ctx context.Context, dir string) error
	// AwaitBinding returns once dir is bound to the session, or errs.
	AwaitBinding func(ctx context.Context, dir, sessionID string) error
}

// Result is what the target half did.
type Result struct {
	SessionID string
	Dir       string
	// Launched is false when the worktree was already bound to the session.
	Launched bool
}

var errNotBuilt = errors.New("hostmove: not built")

// Source runs steps 1 to 3 on the host the worker leaves.
func Source(context.Context, Move, SourceDeps) (Receipt, error) { return Receipt{}, errNotBuilt }

// Target runs step 4 on the host the worker moves to.
func Target(context.Context, Move, Receipt, TargetDeps) (Result, error) { return Result{}, errNotBuilt }
