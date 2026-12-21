# `chat turn` and `chat judge` (cli#3671): design as built

The CLI half of the server-owned chat turn (hadron-server#1418, built in
hadron-server#6109; `cor:cht:020:01`, required by `cor:api:240:02`).

## Commands

- `hadron chat turn <chat-id> --message <text> --client-key <key>`: one `runChatTurn`.
- `hadron chat judge <chat-id> --message-id <id> --criterion <text> --client-key <key>`: one `judgeChatReply`.

They sit in `chat` beside `served-prompts` and `tool-choice`, which also take a
chatbot chat id rather than the group's node-addressed team chat.

## Decisions

- **The client key is the caller's.** Required, sent unchanged, never generated.
  Nothing is retried: a new key is a second model call.
- **Values go as given.** No trimming, no `-` for stdin, no local length check.
  The one local refusal is invalid UTF-8, which JSON encoding would silently
  change (a changed key is a new spend).
- **A returned state is an answer.** The DTO is printed for every state, then:
  APPLIED 0; FAILED, UNKNOWN and any state this build does not know 1; PENDING,
  RUNNING 5. Under `--json` no second error document follows.
- **Refusals.** `CHAT_TURN_BUSY` 5 (in `codeForExtension`), `QUOTA_EXCEEDED` and
  `RATE_LIMITED` 1, `CHAT_NOT_FOUND` 4 with the fixed text "chat not found". The
  envelope keeps `serverCode` and, as `extensions`, the server's `retryable` and
  `retryAfterSeconds`.
- **A longer wait.** The server allows a 60 s request around the model call, so
  these two use `Factory.SlowGraphQLClient(90s)`; every other call keeps 30 s.
- **Attribution.** Neither mutation is on the worktree-attribution list: they go
  as the signed-in person, which is who the server admits.

## Text output (cli#3688)

- PENDING, RUNNING and exit 7 add one stderr line: the same command with the
  same `--client-key` reads the stored outcome; if the server stored none (the
  request never arrived), that run makes the call. It does not say "retry",
  because a stored UNKNOWN attempt replays as UNKNOWN. A refusal, `CHAT_TURN_BUSY`
  (exit 5) included, prints none. `--json` shapes are unchanged.
- `judge` prints a score line only when APPLIED.
- `turn` names each routing fact that is set (`cor:cht:030:02`).
- Help states that a same-key replay ignores new text, as current server
  behaviour; the spec has not ruled it.

## Not built

The refusal and outcome shapes are Proposed in `cor:cht:020:01` and may change.

No new citation anywhere in this document (turn, judge, retrieval query): the rules are the
server's, already in `cor:cht:020:01`; the exit codes are CLI choices documented
in help and `agentic-usage.md`.

## Retrieval query (cli#4189, hadron-server#3951)

`--retrieval-query` is sent through a third document, `RunChatTurnRetrieval`,
only when the flag is given. A server without the argument refuses any document
that names it, variable omitted or not, so putting it on `RunChatTurnOptions`
would have broken `--welcome` and `--ai-config-choice` there.

The limit is 512 UTF-16 code units, the server's count, so help, the refusal and
`agentic-usage.md` all say that unit (an emoji is two). The three runChatTurn
documents share one `ChatTurnResultFields` fragment, so `turn.go` maps the result
to the `--json` shape once (cli#4233).
