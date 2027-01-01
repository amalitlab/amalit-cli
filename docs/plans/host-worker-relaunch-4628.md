# The host carries out `worker.relaunch` (amalit-cli#4628, slice 3) — design as built

The design is issue comment 8287330131, checked by the change manager with conditions (a)–(g), and Victor's spec FIT
(comment 8287493767) added (h)–(l). Slices 1 and 2 (#4750, #4753) built the credential re-issue and
`team session redeem-relaunch`. This slice is the host's half. Spec: `cor:agt:070:03` (the seventh operation type),
`cor:agt:070:01` (the declared types), `cor:agt:020:03` (the relaunched session's credential).

## What it does

Whoever manages the App issues `worker.relaunch {workerId, sessionId}` for an open session **this host launched**. At
collection the server mints a single-use relaunch grant and delivers it in the operation's `launchGrant`. The host:

1. **Asks first** (`Report(SUCCEEDED)`), before any check, as `worker.start` does: `nil` means the grant was already
   redeemed (a restart), so nothing is launched; `ALREADY_REPORTED` stops; anything but `NOT_DONE` leaves the operation
   collected.
2. **Refuses** with a closed code unless every check passes (table below). The target worktree is the **one** of the
   worker's registered trees whose trusted binding names the operation's App (`HostOperation.appId`, now kept by the
   collect adapter), worker and session and this host's server (`Poller.SetServer`, the host key's server). An
   untrusted binding on any of the worker's trees refuses; the operation never names a tree.
3. **Admits** in the C5 sweep's order: the launch reservation, then the binding lock (re-reading the binding under it),
   then the move-lock probe, the recorded-agent guard and the occupancy scan. **A live agent refuses; nothing is
   ended.** No workspace reset.
4. **Launches** through the worker's typed Orca profile (the sweep's family check). `launchedFor.RelaunchGrant` puts
   `AMALIT_RELAUNCH_GRANT`, `AMALIT_HOST_ID`, `AMALIT_SESSION_ID`, `AMALIT_LAUNCHED_WORKER` and `AMALIT_LAUNCHED_SERVER`
   into the launch file (0600, deleted before `exec`), and **not** the session's kept credential, nor
   `AMALIT_LAUNCH_GRANT` (both grants on one spec are refused before any process). The first prompt
   (`RelaunchGrantPrompt`) puts `amalit team session redeem-relaunch` first. The agent is tracked with its session
   before the reservation and the lock are released, so the sweep's probe reads it as live.
5. **Waits** on the bind poll until the server says redeemed (`SUCCEEDED`), or it has evidence nothing was: `NOT_DONE`
   after the agent exited, or after the deadline, stops only the launched group and reports `RELAUNCH_NOT_REDEEMED`.
   `ALREADY_REPORTED` stops the group only on a recorded `FAILED`. Unclear answers past the deadline give up within
   `postDeadlineUnclearBudget`, nothing stopped.

**The deadline** is `LaunchGrantTTL` (10 min, the server's `LAUNCH_GRANT_TTL_MS`) after `Operation.CollectAsked`: this
host's clock when it *sent* the collect that delivered the grant, never later than the server minting it. So the wait
never outlives the grant (gate (c)); the wire carries no expiry. A relaunch queued behind the worker's earlier job that
reaches the launch with its grant already spent launches and reports nothing: the next collection revokes it and
delivers a fresh one.

**Exactly once.** Each delivery ends in one of: the `SUCCEEDED` ask, one `FAILED` report (sent once more only when it
got no answer, never after `ALREADY_REPORTED`), a logged `ALREADY_REPORTED`, a bounded give-up, or the spent-grant
deferral. **The host never redeems:** no host code calls `redeemRelaunchGrant` (a test walks the source).

## The closed codes (gate (a), (i), (j), (l))

Each reported reason is a constant from `relaunchReasons` (`internal/hostpoller/relaunch_op.go`): the code, then a fixed
sentence with no path, pid, argv or worktree name. The detail goes only to the host's local log, grant scrubbed.

| Code | When |
|---|---|
| `RELAUNCH_NOT_DECLARED` | the host file does not declare the capability (the refresh race) |
| `HOST_DELIVERY_ONLY` | a delivery-only host (the code `worker.start` reports, so its sentence follows a space, not `: `) |
| `RELAUNCH_WORKER_NOT_HERE` | the worker is not configured here |
| `RELAUNCH_SESSION_MISMATCH` | not exactly one trusted matching binding, or it changed before the lock |
| `RELAUNCH_WORKTREE_GONE` | the bound tree does not exist, cannot be inspected, or does not resolve |
| `RELAUNCH_NO_LAUNCHER_PROFILE` | no typed profile, one of another family, or one that cannot build an argv |
| `RELAUNCH_NO_GRANT` | the delivery carried no grant |
| `RELAUNCH_LAUNCH_BUSY` | the reservation or the binding lock is held (a start, the sweep) |
| `RELAUNCH_MOVE_IN_PROGRESS` / `RELAUNCH_MOVE_LOCK_UNREADABLE` | a `team host move` holds the tree / the lock cannot be read |
| `RELAUNCH_AGENT_LIVE` | a recorded agent or any process works in the tree |
| `RELAUNCH_OCCUPANCY_UNKNOWN` | the occupancy scan cannot tell |
| `RELAUNCH_LAUNCH_FAILED: <code>` | Orca did not start it: the closed `hostrelaunch` code, else `UNCLASSIFIED` |
| `RELAUNCH_NOT_REDEEMED` | launched, not redeemed; stopped |

## Opt-in and documentation

`capabilities: [worker.relaunch]` in the host file; off otherwise, never inferred. `host run` says
`capability worker.relaunch: on` at start and no longer warns that it has no handler; any other name still warns.
`host run --help` is the host documentation: the codes, the stated limit (a process the agent starts before it redeems
inherits the grant; the grant's bounds), the leave-alone sequence for replacing a live agent (h), and that the
capability is declared only against a server that accepts session credentials (k).

**Deviations from the design, stated:** no `team host doctor` row. Doctor reads no host file by contract, and a host
run from the platform declares no capabilities (`platform.go`), so the `host run` start-up line is the status. For (k)
the host cannot tell: `credentialAccepted` reaches only the agent's own bind answer, and nothing the host key reads
carries it, so the documentation is the guard.

## Tests

`internal/hostpoller/relaunch_op_4628_test.go` (the environment, the prompt, the refusal table with a path-free check
per reason, exactly-once across a restart, `ALREADY_REPORTED`, exit, the deadline from the collect, the spent grant,
unclear answers, the report retry, the no-redeem walk, a leak check of the grant in logs, reports, the state file, argv
and prompt); `relaunch_op_sweep_4628_linux_test.go` (the sweep and a relaunch in one step launch once; the sweep does
not launch over a relaunched agent; a sweep holding the tree makes the relaunch busy; (h)'s leave-alone sequence);
`internal/cmd/team_host_run_relaunch_4628_test.go` and `internal/cmd/team/host_operation_app_4628_test.go`.
