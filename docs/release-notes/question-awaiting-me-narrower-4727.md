# `question list --awaiting-me` now leaves out what is assigned to someone else

`question list --awaiting-me` used to list every open question you decide. It now
leaves out a question that is routed to someone else: its assignee, or else the
holder of the worker that asked it, is another person. Those questions are not in
`items` or in `total`, so a script that counted `--awaiting-me` sees a smaller
number than before. Nothing is wrong: they are counted apart.

The page says how many were left out: `assignedToOthers` in `--json`, and a line
"N assigned to others" on stderr in the table view. The old count is `total`
plus `assignedToOthers`. To list the left-out ones, add `--assigned-to-others`
(refused without `--awaiting-me`):

    amalit question list --awaiting-me --assigned-to-others

The `--json` page gains one field, `assignedToOthers` (an integer, 0 when nothing
was left out); no other field changes.

Requires a server that has the field (the server change this follows is
amalit-server#9655, served on us.amalit.ai). Against an older server every
`question list` fails, with the server's own "Cannot query field
assignedToOthers" error, not only `--awaiting-me`: upgrade the server.
