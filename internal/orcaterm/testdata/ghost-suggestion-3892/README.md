# cli#3892: Claude Code's grey prompt suggestion

`orca terminal read --screen --json`, Claude Code 2.1.347, Orca 1.4.247, from a
scratch session started with `--settings '{"promptSuggestionEnabled": true}'`.
No test reads these yet: the discriminator is still to be decided.

- `suggestion-shown.json`: an idle composer showing the suggestion `yes`. The
  raw bytes draw it dim (`ESC[2m yes ESC[22m`); the read returns it as `draft`.
- `typed-same-words.json`: the same composer after `yes` was typed and not
  sent. The raw bytes draw it without dim.

The two reads differ in one place only: the footer's `← 1 agent` segment is
drawn with the suggestion (empty input) and gone once text is typed. Claude
Code does not always draw that segment on an empty input, so its absence
proves nothing.
