# Host poller: leftover copies of the unmatched row are removed

`hadron team host run` keeps the screen row it could not match in
`delivery/unrecognized.json`. A run killed while writing it could leave a
`.unrecognized-*` copy beside the file. The next start of that host, or the next
write, now tries to remove it, under a lock (`delivery/unrecognized.lock`) so
that a copy a running writer is using is never touched. A copy that cannot be
removed stays until a later try succeeds.

The help no longer promises owner-only access on Windows: the file's 0600 mode
sets no ACL there.
