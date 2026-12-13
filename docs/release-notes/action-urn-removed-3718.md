# `--json` no longer emits `actionUrn`

Unreleased, ships in v1.0.0 (cli#3718). **BREAKING for scripts that read the key.**

`hadron node get --json` (single and batch), `hadron node next --json` and
`hadron team register --json` carried the event code address twice:
`eventCodeUrn` and, with the same value, `actionUrn`. The old key was kept for
one release (cli#3255) and is now removed.

- **What to change:** read `eventCodeUrn` wherever you read `actionUrn`. The
  value is the same `hrn:eventcode:…` URN, and v0.68.0 already emits both.
- **Not affected:** text output, the node's `urn`, and the refusal of a retired
  `hrn:action:…` reference.
- **Server:** no new requirement.
