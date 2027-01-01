# `node update --dry-run --json` prints its warnings as objects

Unreleased (cli#4608). **BREAKING for scripts that read the dry run's
`warnings`: a major-version change.**

`node update --dry-run --json` printed each entry of `warnings` as a string. A real
`node update --json` prints `warnings` as objects. The dry run now prints objects
too, in the same shape.

Before:

```json
"warnings": ["the new tags drop the \"spec\" tag the stored node has."]
```

After:

```json
"warnings": [{"code": "cli.node.guard-dropped", "text": "the new tags drop the \"spec\" tag the stored node has.", "edgeUrn": null}]
```

- **`code`** is one of three, all in the CLI's own `cli.` namespace, which no
  server code uses. A dry run sends no write, so these are the CLI's own advisories:
  - `cli.node.template-tags-dropped`: the new body drops template tags the stored
    body has.
  - `cli.node.guard-dropped`: the new tags drop a `spec` or `p<N>` tag, or the new
    data drops `data.version` (the text says which).
  - `cli.dry-run.expected-revision-unchecked`: `--expected-revision` is not checked
    in a dry run.

  These codes are a contract: a released one is not renamed without a
  major-version note.
- **`text`** is the string the entry used to be, unchanged. For
  `cli.node.template-tags-dropped` and `cli.node.guard-dropped` it is also the
  line a real update prints on stderr for the same input, without that line's
  `warning: ` prefix. `cli.dry-run.expected-revision-unchecked` belongs to the dry
  run only, so a real update prints no such line.
- **`edgeUrn`** is always `null`: no advisory names a link.
- `warnings` is still always a list: `[]` when there are none.

**What to change:** read `.text` where you read the entry itself, or switch on
`.code`. For example, `jq '.warnings[]'` now yields objects, so use
`jq '.warnings[].text'` for the old strings. `test(...)` on an entry now stops jq
with an error (it needs a string), and `.warnings[] == "…"` is silently false for
every entry, so a filter built on it matches nothing. `.warnings | length` is
unchanged.

**Not affected:** the dry run's text output; the other commands that print a `warnings` list of
strings (`spec link`, `team host`, `team host import`). (A real `node update`'s `--json`
`warnings` and `spec edit`'s were left out of this change; cli#4694 changes both, see
`client-advisory-objects-4694.md`.)
