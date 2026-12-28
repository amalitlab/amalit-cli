# Reset end-to-end harness (cli#4579, phase 5 of cli#4575)

Design as built. The harness judges a context reset on a **disposable** worker from evidence, never from the screen.

## What is here

| Piece | Where | What it does |
|---|---|---|
| Judge | `internal/resete2e/judge.go` | The five assertions of a passing reset, each with its own reason code. |
| Case table | `internal/resete2e/cases.go` | Every row of the issue: 16 reset-path cases, 2 clause cases, the other-callers case; the four shapes; the tools. Each case carries its fault plan or helper switches and its own check. |
| Disposable guard | `internal/resete2e/target.go` | A run is refused before anything starts unless the worker's name starts `e2e-disposable-`, it is bound in the one named test App, and its worktree is strictly inside the scratch root (no `..`). |
| Fault runner | `internal/resete2e/shim.go`, `exec.go` | `reset-e2e orca-shim` is the `orca` the CLI under test finds first in PATH. By plan it drops a reply (the call runs, its answer is lost), delays a call, or refuses it (never reaches orca); everything else passes through. The call log holds verb and fault, never arguments. |
| Orchestration | `internal/resete2e/run.go` | Every case on every shape; cleanup after every run, a failed one too; one post per failure: `case`, `shape`, `tool`, reason codes. |
| Versions, hooks | `run.go` | `Versions.Changed` for the "report after a version change" rule; the hook table as facts (`HookFact.Differs` flags a documented answer that did not hold). |
| Command | `cmd/reset-e2e` | `run`, `orca-shim`, `cases`. Not in the release build (goreleaser builds `cmd/amalit` only). |

## The seam to a live host

What touches a live agent is a **driver** the host supplies: `<driver> start|reset|cleanup`, called with the case, shape, tool, fault plan and helper switches in the environment. `reset` prints the `Evidence` as JSON; an unknown field is refused, so a driver cannot hand the judge anything it does not read. Bringing up a disposable worker needs a test App and a worker of its own, which carry no production grant and are the host's to create; the judging does not depend on how.

## Judged from

The agent's own transcript (parsed to event kinds and names, never text), the recover file, `--status`, the status record, the reset log (once cli#4577 exists) and the fault runner's call log.

## Not here yet

- The driver for orca1 (no disposable worker or test App exists yet), so no live run has been made: not the normal case, not the 2.2.0 reproduction (4 of 24 passed), not a Mac or Linux laptop run.
- The nightly schedule and the onboarding / version-change triggers (a host's cron or timer calling `reset-e2e run`).
- The reset log and recover file the cases read arrive with cli#4576 and cli#4577; the case checks read them as `Evidence` fields and need the driver to fill them.
- The hook table's observed answers (a live run per tool).
