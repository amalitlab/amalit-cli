# Claude Code session survey above an empty composer (cli#3759)

`survey-above-empty-composer.json` is a **real capture**, not a reconstruction. It was taken on
2026-12-13 from Claude Code 2.1.346 started in a tmux pane of its own in an empty scratch folder
with `CLAUDE_FORCE_DISPLAY_SURVEY=1` (the binary's own switch for the survey), 120 columns. Only
the lines from the logo down are kept.

The post-turn form of the same survey (under `✻ Cooked for 2m 21s · done 7:02 PM`), seen on Xanthos
2026-12-12 and Gustav 2026-12-13, is the screen quoted in the issue and is inlined in
`survey_3759_test.go`.

## What a wake does while the survey is up (the gate's condition)

Run in the same pane, survey on screen, one run per case:

| Delivered | Result |
|---|---|
| bracketed paste of `wake: read the team chat`, then Enter | the survey closes, the whole text reaches the composer and is submitted intact |
| bracketed paste of `2 just reply with the single word ok`, then Enter | the survey is not answered; the whole text is submitted, digit included |
| `send-keys -l` of `2 just reply with the single word ok` in one write, then Enter | the same: submitted intact, survey not answered |
| a lone `2` keystroke on its own, then ` just reply ok` and Enter | the survey IS answered ("Feedback: Fine"); the digit is consumed and the rest is submitted without it |

So a wake written in one piece is not consumed, even when it starts with a digit, and the
terminal reads idle. A digit sent alone is consumed, which is why Hugo's `0` cleared it. A caller
that split a wake into a leading digit and the rest would lose the digit; none does today.
