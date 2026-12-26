# Edge.type: show and set an edge's type (cli#3919)

Design as built. Companion of hadron-server#721 (the slice is #6773, served from
us.amalit.ai 0.143.0). Spec: cor:api:240:02 (the CLI covers a server surface),
cor:dmo:060:03 (`type` is free-form, defaults to `relation`, `next` is reserved).

## What it does

| Surface | Change |
|---|---|
| `edge create`, `edge update` | `--type <t>`. `edge update --type` alone is a valid update. |
| node-write edge lists (`node add/update --edge`, `node import`, `spec new`, `extract`, the `coding` adds) | `NodeEdgeInput.type`; a `--edge` JSON object takes `"type"`. |
| `edge list` (both forms), `edge get`, `node get`, `node next` | `type` in `--json`; TYPE column / row; `node get` text appends `[type: <t>]` for a type other than `relation`. |
| markdown / JSON export, `node import --with-edges` | `type:` on a frontmatter edge when it is not `relation`; import creates the edge with it. |
| `node update --replace-edges` | help says an edge whose object has no `type` comes back `relation` (the edges are created anew). |

## Wire rules

- **Omit, never null.** An unset `--type` is not in the request. `NodeEdgeInput` is
  bound to a hand-authored struct (`internal/api/gqltypes/nodeedge.go`) because the
  generated one tags every field without `omitempty`; it differs from the generated
  one only in `type,omitempty`. (A `# @genqlient(for: "NodeEdgeInput.type", omitempty: true)`
  directive on the operations does not reach a field of a nested input.)
- **Old servers keep working.** A GraphQL document that names the `type` argument is
  refused whole by a server without it, even when the variable is unset. So the
  argument lives only in `CreateEdgeTyped` / `UpdateEdgeTyped`, sent only when the
  user typed `--type`. Every other call sends the Marked operation (which now also
  selects `type`) and, on the field-specific refusal of `sourceEdgeSetSeq` or `type`
  (alone or together), the plain operation as before. `CreateEdge` / `UpdateEdge`
  are unchanged documents.
- **A typed write is never downgraded.** `--type` against a server without the
  argument is refused as the server says; the plain operation is not sent, because it
  would create the edge without the type that was asked for.
- **Pass the value through.** No client cut at 64 characters (hadron-server#6933 owns
  the cap). Only an empty (or blank) `--type` / `"type"` is refused locally, exit 2,
  nothing sent, since the server refuses it too.

## Not done, on purpose

- **No routing.** Nothing reads `type`; routing goes by the name `next[.*]`. Help says so.
- **`--replace-edges` does not carry types forward.** Matching a new edge to a stored
  one needs the target resolved to an id first (the server resolves refs), so the help
  states the rule instead (the issue allows either).
- **`spec link` and the coding edge writers** (plain `createEdge`) take no `--type`: they
  write ordinary relations.
- **Read selections** (`edge list/get`, `node get`, batch, next) select `type`
  directly, as cli#3653 did for `createdByWorker`: a server older than #6773 refuses
  those reads. The write paths above are the ones kept compatible.

## Tests

`internal/cmd/edge_type_3919_test.go` (command level, assert PRESENCE of the variable
key, not its value), `internal/nodedoc/edge_type_3919_test.go` (frontmatter). Mutants
each killed: type sent as null; type-only refusal not a fallback; `--type` ignored;
uniform edge drops type; relation written to frontmatter; import drops type.
