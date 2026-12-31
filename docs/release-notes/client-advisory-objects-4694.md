# Client advisories are `cli.*` objects in `node update --json` and `spec edit --json`

Unreleased (cli#4694; Holger's QAQY = A). **BREAKING for scripts that read either command's
`warnings`: a major-version change.** Two breaks, one shape.

The CLI's own advisories (the ones it prints as `warning: ...` lines on stderr) are now
`{code, text, edgeUrn}` objects in `--json`, the shape `node update --dry-run --json` has
printed since cli#4608.

## 1. A real `node update --json` now lists the CLI's advisories

Before, `warnings` held only the server's reverse-link warnings (`edge.create.reverse-exists`), and the
CLI's advisories went to stderr alone. Now `warnings` also lists them, **first**, then the
server's, so a dry run and the write it previews list the same `cli.node.*` advisories (the dry run alone adds `cli.dry-run.expected-revision-unchecked`):

```json
"warnings": [
  {"code": "cli.node.template-tags-dropped", "text": "the new body drops 1 template tag(s) the stored body has: {{who}}.", "edgeUrn": null},
  {"code": "edge.create.reverse-exists", "text": "...", "edgeUrn": "hrn:edge:..."}
]
```

- `code` is `cli.node.template-tags-dropped` (the new body drops template tags the stored body has) or
  `cli.node.guard-dropped` (the new tags drop a `spec` or `p<N>` tag, or the new data drops
  `data.version`; the text says which). `cli.dry-run.expected-revision-unchecked` belongs to the dry
  run only and never appears in a real update's list.
- `text` is the stderr line without its `warning: ` prefix. The stderr lines are unchanged.
- `edgeUrn` is `null` for these.
- The key is **left out** when there is nothing to report, as before.

**What to change:** a script that read `warnings` of a real update as "the server's warnings" now also
sees `cli.*` entries. Select by code: `jq '.warnings[]? | select(.code | startswith("cli.") | not)'` for the
server's alone, or `select(.code == "edge.create.reverse-exists")`. `.warnings | length` can grow.

## 2. `spec edit --json` `warnings` are objects, not strings

Before: `"warnings": ["the new body drops 1 template tag(s) the stored body has: ..."]`. Now, in the dry run and the save:

```json
"warnings": [{"code": "cli.node.template-tags-dropped", "text": "the new body drops 1 template tag(s) the stored body has: ...", "edgeUrn": null}]
```

`warnings` is still always a list (`[]` when none). The string form is gone.

**What to change:** read `.text` where you read the entry itself, or switch on `.code`.
`jq '.warnings[]'` now yields objects; use `jq '.warnings[].text'` for the old strings. `test(...)` on an
entry stops jq with an error, and `.warnings[] == "..."` is silently false for every entry.
`.warnings | length` is unchanged.

## Not affected

The `--json` of every other command: `spec link`, `team host import` and `team host` still print their
warnings as strings, and `node update-batch`, `node merge` and `memory merge` still list the server's
warnings alone. A released `cli.` code is not renamed without a major-version note.
