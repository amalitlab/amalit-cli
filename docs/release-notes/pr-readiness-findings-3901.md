# `coding pr readiness` and `pr ready` name seat findings with no disposition

cli#3901. A head could read READY while finished seat tasks still held findings nobody had given a
disposition, and the delivery was then sent back.

## What changed

On a READY head both commands now read the build task's finished direct children that hold such a
finding, every page, and add one line:

```
notice: 9 seat findings have no disposition, on AT0.7.1, AT0.7.2 (hadron team task dispose-finding)
```

With none, the text is what it was. READY / NOT READY and every exit code are unchanged: this is a
notice, not a gate. If the extra reads fail (an older server, or a caller who may not read the
tasks), the line says the findings could not be counted, and no number is printed.

## `--json`

| Command | Field | Value |
|---|---|---|
| `pr readiness` | `undisposedFindings` | `null` when NOT READY; else `{count, tasks:[{id,handle,count}], unavailable}` |
| `pr ready` | `undisposedFindings` | the same object, beside `task` and `action` |

`count` is `null`, `tasks` is `[]` and `unavailable` holds the reason when the count could not be read.

A READY answer now costs three or more requests instead of one. The hidden `hadron team pr` alias
behaves the same way.
