# `question list --awaiting-me` now leaves out what is assigned to someone else

The server (amalit-server#9655) narrowed "awaiting me": an open question you decide
whose effective assignee is another person is no longer in `items` or in `total`.
A script that counted `question list --awaiting-me` will see a smaller number than
before; nothing is wrong, those questions are now counted apart.

The page says how many were left out: `assignedToOthers` in `--json`, and a line
"N assigned to others" on stderr in the table view. To list them, add
`--assigned-to-others` (it is refused without `--awaiting-me`):

    amalit question list --awaiting-me --assigned-to-others

The `--json` page gains one field, `assignedToOthers` (an integer, 0 when nothing
was left out); no other field changes. A server that predates the change does not
know the field: upgrade the server, or the list is refused.
