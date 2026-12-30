# `node update --dry-run --json` prints its warnings as objects

Unreleased (cli#4608). **BREAKING for scripts that read the dry run's
`warnings`: a major-version change.**

`node update --dry-run --json` printed each entry of `warnings` as a string. A real
`node update --json` prints `warnings` as objects. The dry run now prints objects
too, in the same shape:

```json
{"code": "cli.node.guard-dropped", "text": "the new tags drop the \"spec\" tag the stored node has.", "edgeUrn": null}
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
- **`text`** is the string the entry used to be, unchanged, and the same as the
  `warning:` line a real update prints on stderr for the same input.
- **`edgeUrn`** is always `null`: no advisory names a link.
- `warnings` is still always a list: `[]` when there are none.

**What to change:** read `.text` where you read the entry itself, or switch on
`.code`.

**Not affected:** the dry run's text output; a real `node update`, whose `--json`
`warnings` still holds only the server's warnings and which prints these
advisories on stderr only; the other commands that print a `warnings` list of
strings (`spec edit`, `spec link`, `team host`, `team host import`).
