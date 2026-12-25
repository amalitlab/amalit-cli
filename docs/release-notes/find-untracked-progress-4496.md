# `find-untracked` prints its phases and progress

`amalit team task find-untracked --adapter …` printed nothing until it ended, so a slow run looked like a hang. It now
prints a line on **stderr** when each phase starts, one per page it reads, and one at the end, also with `--json`:

```
find-untracked: asking the adapter to describe itself
find-untracked: waiting for the feed lock (one run reconciles a feed at a time)
find-untracked: reconciling: reading the cursor
find-untracked: reconciling: page 1, 14 changes read so far
find-untracked: listing from adapter hadron-task-adapter-github
find-untracked: listing from adapter hadron-task-adapter-github: page 1, 20 items read so far
find-untracked: done in 2m44s (describe 100ms, lock 0s, reconcile 3.1s, list 2m38s, held 2.4s)
```

- **stdout, the `--json` shape and every exit code are unchanged.** No new key, no new `stoppedReason`. The text mode's
  `note: reconcile: …` summary keeps its wording and its absence under `--json`.
- The last line says where the time went (`describe`, `lock`, `reconcile`, `list`, `held`, and `claim` with `--track`), or, when the
  run failed or was interrupted, `stopped after <time> while <what it was doing>`.
- An interrupted run (exit 6) now names its phase in the error: `interrupted while listing from adapter <name>`.
- The CLI knows neither how many repositories the adapter reads nor how many tasks the feed holds, so no line says so.
- The lines are always printed, with no switch to turn them off: a script that merges stderr into stdout (`2>&1`) and parses `--json` from the result must read stdout alone.
- A script that parsed stderr for this command sees the new lines; none of them starts with `note:` or `warning:`.
