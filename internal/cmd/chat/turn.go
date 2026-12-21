package chat

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// welcomeSuperseded is the errorCode of a welcome the server dropped because a
// person's message was stored while it was being written (hadron-server#6395).
const welcomeSuperseded = "WELCOME_SUPERSEDED"

// modelCallTimeout is how long `chat turn` and `chat judge` wait for an answer.
// The server allows a 60 s request around its model call, so the ordinary 30 s
// timeout would drop answers that are still coming.
const modelCallTimeout = 90 * time.Second

// turnResponseDTO is the server's whole ChatResponseResult.
type turnResponseDTO struct {
	ChatEnded             bool    `json:"chatEnded"`
	ConversationCompleted *string `json:"conversationCompleted"`
	ConversationHandoff   *string `json:"conversationHandoff"`
	DetourReturned        bool    `json:"detourReturned"`
	DisplayMessage        string  `json:"displayMessage"`
	NewStageName          *string `json:"newStageName"`
	OffTrackReason        *string `json:"offTrackReason"`
	OnTrack               bool    `json:"onTrack"`
	RejectedNextStage     *string `json:"rejectedNextStage"`
	RoutingSkipped        bool    `json:"routingSkipped"`
	StageTransitioned     bool    `json:"stageTransitioned"`
}

// turnDTO is `chat turn --json`.
type turnDTO struct {
	TurnID             string           `json:"turnId"`
	State              string           `json:"state"`
	Replayed           bool             `json:"replayed"`
	AssistantMessageID *string          `json:"assistantMessageId"`
	Response           *turnResponseDTO `json:"response"`
	ErrorCode          *string          `json:"errorCode"`
}

// judgeDTO is `chat judge --json`.
type judgeDTO struct {
	JudgeID   string   `json:"judgeId"`
	State     string   `json:"state"`
	Replayed  bool     `json:"replayed"`
	Evaluated bool     `json:"evaluated"`
	Score     *float64 `json:"score"`
	Rationale *string  `json:"rationale"`
	ErrorCode *string  `json:"errorCode"`
}

func newCmdTurn(f *cmdutil.Factory) *cobra.Command {
	var message, clientKey, aiConfigChoice, retrievalQuery string
	var welcome bool
	cmd := &cobra.Command{
		Use:   "turn <chat-id> (--message <text> | --welcome) --client-key <key> [--ai-config-choice <choice>] [--retrieval-query <text>]",
		Short: "Have the server run one turn of a chatbot chat",
		Long: `Send one user message to a chatbot chat, or ask for its welcome, and have the
server run the turn: it makes one model call with the chat's own AI config, which
spends tokens, and records the message and the reply. The chat id, message, key
and choice are sent as given; "-" is literal text here, not standard input.

Give exactly one of --message and --welcome. --welcome greets an empty chat: no
user message is stored and the server answers from the chat's current stage. The
server decides whether the chat may be greeted (a chat that already has a message
is refused, exit 2). If a person's message is stored while the greeting is being
written, the server drops the greeting: the turn comes back FAILED with error code
WELCOME_SUPERSEDED (exit 1), no greeting was stored, and the person's message is
answered by the next turn, which needs a new --client-key. This command does not
retry.

--ai-config-choice names the AI config for this turn, "default" or an App-owned
config id, and is sent exactly as given (it may not be empty); the server
validates it. It works with --message or --welcome. A server from before
2026-12-14 has neither option: asking for either one exits 1 with "This
server does not support chat welcome or per-turn AI config choice; upgrade the
server and try again." and sends nothing else, no plain turn and no direct model
call. A turn with neither option works against any server.

--retrieval-query is optional: what the turn's one search of the chat's
memories looks for. Without it the server searches with the message, and a
welcome runs no search. The server does not rewrite the query; it searches once,
before the model call. It is sent as given, at most 512 characters (a longer one
exits 2 before any request); an empty value runs no search. A server without the
argument refuses it: exit 1 with "This server does not support a retrieval query
on a chat turn; upgrade the server and try again." and nothing else is sent.

<chat-id> is the chatbot chat's own id, from the application that holds it, not
a team-chat Channel id or node URN. You need to be signed in as a person (not an
App key) with write access to the chat, and the chat needs an AI config with its
own stored key (without one the server refuses, exit 1). The server decides who
may run a turn: a chat you may not use answers like a missing one, "chat not
found".

THE CLIENT KEY. --client-key is yours to choose, 1 to 200 characters, one per
turn. This command never makes one up and never retries. If the answer is lost,
run the same command with the SAME key: a turn the server already stored comes
back (replayed) with no second model call, and if the server stored none, that
run makes the call. A new key is a new attempt and can spend again.
Reusing a key with a different --message is ignored: the stored turn comes back
(replayed). The same holds for a different --welcome or --ai-config-choice. That
is current server behaviour, not a rule.

Text output also names the routing facts that are set (chat ended, stage,
completion, handoff, detour return, off track, rejected stage, routing
skipped).

--json: {turnId, state, replayed, assistantMessageId, response, errorCode};
response holds the reply and the routing facts, or null.

` + exitHelp + `
Another turn of this chat in flight is refused with CHAT_TURN_BUSY, exit 5.`,
		Example: `  amalit chat turn chat_123 --message "What did we decide?" --client-key turn-2026-12-05-1
  amalit chat turn chat_123 --message "Again, shorter" --client-key turn-2 --json
  amalit chat turn chat_123 --welcome --client-key welcome-1
  amalit chat turn chat_123 --message "And the price?" --client-key turn-4 --retrieval-query "pricing decisions"
  amalit chat turn chat_123 --message "Hi" --client-key turn-3 --ai-config-choice default`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireUTF8(args[0], map[string]string{"--message": message, "--client-key": clientKey, "--ai-config-choice": aiConfigChoice, "--retrieval-query": retrievalQuery}); err != nil {
				return err
			}
			// An omitted --message is not an empty one: the server judges a value
			// that was given, so presence is read from the flag, not the string.
			messageGiven := cmd.Flags().Changed("message")
			if welcome == messageGiven {
				return exitcode.Newf(exitcode.Usage, "give exactly one of --welcome and --message")
			}
			choiceGiven := cmd.Flags().Changed("ai-config-choice")
			if choiceGiven && aiConfigChoice == "" {
				return exitcode.Newf(exitcode.Usage, "--ai-config-choice must not be empty: name \"default\" or an App-owned config id, or leave the flag out")
			}
			queryGiven := cmd.Flags().Changed("retrieval-query")
			// The server's limit counts UTF-16 code units.
			if n := len(utf16.Encode([]rune(retrievalQuery))); n > maxRetrievalQuery {
				return exitcode.Newf(exitcode.Usage, "--retrieval-query must be at most %d characters, got %d", maxRetrievalQuery, n)
			}
			client, err := f.SlowGraphQLClient(modelCallTimeout)
			if err != nil {
				return err
			}
			var dto turnDTO
			var userMessage, choice *string
			if messageGiven {
				userMessage = &message
			}
			if choiceGiven {
				choice = &aiConfigChoice
			}
			switch {
			case queryGiven:
				resp, err := gen.RunChatTurnRetrieval(cmd.Context(), client, args[0], userMessage, clientKey, choice, retrievalQuery)
				if err != nil {
					if api.IsChatTurnRetrievalUnsupported(err) {
						return exitcode.Newf(exitcode.Error, "%s", unsupportedQuery)
					}
					return modelCallError(f, err)
				}
				r := resp.RunChatTurn
				if r == nil {
					return noResult(f)
				}
				dto = turnDTO{TurnID: r.TurnId, State: string(r.State), Replayed: r.Replayed,
					AssistantMessageID: r.AssistantMessageId, ErrorCode: r.ErrorCode}
				if v := r.Response; v != nil {
					dto.Response = &turnResponseDTO{ChatEnded: v.ChatEnded, ConversationCompleted: v.ConversationCompleted,
						ConversationHandoff: v.ConversationHandoff, DetourReturned: v.DetourReturned, DisplayMessage: v.DisplayMessage,
						NewStageName: v.NewStageName, OffTrackReason: v.OffTrackReason, OnTrack: v.OnTrack,
						RejectedNextStage: v.RejectedNextStage, RoutingSkipped: v.RoutingSkipped, StageTransitioned: v.StageTransitioned}
				}
			case !welcome && !choiceGiven:
				// Neither option: the operation every server has answered since #3671.
				resp, err := gen.RunChatTurn(cmd.Context(), client, args[0], message, clientKey)
				if err != nil {
					return modelCallError(f, err)
				}
				r := resp.RunChatTurn
				if r == nil {
					return noResult(f)
				}
				dto = turnDTO{TurnID: r.TurnId, State: string(r.State), Replayed: r.Replayed,
					AssistantMessageID: r.AssistantMessageId, ErrorCode: r.ErrorCode}
				if v := r.Response; v != nil {
					dto.Response = &turnResponseDTO{ChatEnded: v.ChatEnded, ConversationCompleted: v.ConversationCompleted,
						ConversationHandoff: v.ConversationHandoff, DetourReturned: v.DetourReturned, DisplayMessage: v.DisplayMessage,
						NewStageName: v.NewStageName, OffTrackReason: v.OffTrackReason, OnTrack: v.OnTrack,
						RejectedNextStage: v.RejectedNextStage, RoutingSkipped: v.RoutingSkipped, StageTransitioned: v.StageTransitioned}
				}
			default:
				resp, err := gen.RunChatTurnOptions(cmd.Context(), client, args[0], userMessage, clientKey, choice)
				if err != nil {
					if api.IsChatTurnOptionsUnsupported(err) {
						return exitcode.Newf(exitcode.Error, "%s", unsupportedOptions)
					}
					return modelCallError(f, err)
				}
				r := resp.RunChatTurn
				if r == nil {
					return noResult(f)
				}
				dto = turnDTO{TurnID: r.TurnId, State: string(r.State), Replayed: r.Replayed,
					AssistantMessageID: r.AssistantMessageId, ErrorCode: r.ErrorCode}
				if v := r.Response; v != nil {
					dto.Response = &turnResponseDTO{ChatEnded: v.ChatEnded, ConversationCompleted: v.ConversationCompleted,
						ConversationHandoff: v.ConversationHandoff, DetourReturned: v.DetourReturned, DisplayMessage: v.DisplayMessage,
						NewStageName: v.NewStageName, OffTrackReason: v.OffTrackReason, OnTrack: v.OnTrack,
						RejectedNextStage: v.RejectedNextStage, RoutingSkipped: v.RoutingSkipped, StageTransitioned: v.StageTransitioned}
				}
			}
			if err := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writeTurn(w, dto) }); err != nil {
				return err
			}
			return stateExit(f, dto.State)
		},
	}
	cmd.Flags().StringVar(&message, "message", "", "the user message, sent as given (the server judges it; give this or --welcome)")
	cmd.Flags().BoolVar(&welcome, "welcome", false, "ask the server to greet the chat instead of sending a message (give this or --message)")
	cmd.Flags().StringVar(&clientKey, "client-key", "", "your key for this turn, 1-200 characters (required; reuse it only to recover this turn)")
	cmd.Flags().StringVar(&aiConfigChoice, "ai-config-choice", "", `the AI config for this turn: "default" or an App-owned config id, sent as given (the server validates it)`)
	cmd.Flags().StringVar(&retrievalQuery, "retrieval-query", "", "what the turn's one memory search looks for, sent as given, at most 512 characters (default: the message)")
	_ = cmd.MarkFlagRequired("client-key")
	return cmd
}

func newCmdJudge(f *cmdutil.Factory) *cobra.Command {
	var messageID, criterion, clientKey string
	cmd := &cobra.Command{
		Use:   "judge <chat-id> --message-id <id> --criterion <text> --client-key <key>",
		Short: "Have the server score one assistant reply against a criterion",
		Long: `Have the server judge one assistant reply of a chatbot chat against a criterion,
with the chat's own AI config: one model call, which spends tokens.
--message-id is the id of the reply ("assistant message" in "chat turn"), not
its text. Everything is sent as given. <chat-id> is the chatbot chat's own id,
as for "chat turn". You need what a turn needs and you must also manage the
chat's Agent. The server decides who may judge: a chat or message you may not
use answers "chat not found".

"score: not evaluated" (--json evaluated: false, score: null) means the judge
gave no score. It is not a failed score. Text output has a score line only for
an APPLIED judge.

THE CLIENT KEY. --client-key is yours to choose, 1 to 200 characters, one per
judgement. This command never makes one up and never retries. Run again with the
SAME key: a verdict the server already stored comes back with no second model
call, and if the server stored none, that run makes the call. A new key is a new
spend.
Reusing a key with a different --message-id or --criterion is ignored: the
stored verdict comes back (replayed). That is current server behaviour, not a
rule.

--json: {judgeId, state, replayed, evaluated, score, rationale, errorCode}.

` + exitHelp,
		Example: `  amalit chat judge chat_123 --message-id msg_456 --criterion "Answers the question asked" --client-key judge-1
  amalit chat judge chat_123 --message-id msg_456 --criterion "Is polite" --client-key judge-2 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireUTF8(args[0], map[string]string{"--message-id": messageID, "--criterion": criterion, "--client-key": clientKey}); err != nil {
				return err
			}
			client, err := f.SlowGraphQLClient(modelCallTimeout)
			if err != nil {
				return err
			}
			resp, err := gen.JudgeChatReply(cmd.Context(), client, args[0], messageID, criterion, clientKey)
			if err != nil {
				return modelCallError(f, err)
			}
			r := resp.JudgeChatReply
			if r == nil {
				return noResult(f)
			}
			dto := judgeDTO{JudgeID: r.JudgeId, State: string(r.State), Replayed: r.Replayed,
				Evaluated: r.Evaluated, Score: r.Score, Rationale: r.Rationale, ErrorCode: r.ErrorCode}
			if err := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writeJudge(w, dto) }); err != nil {
				return err
			}
			return stateExit(f, dto.State)
		},
	}
	cmd.Flags().StringVar(&messageID, "message-id", "", "id of the assistant reply to judge (required)")
	cmd.Flags().StringVar(&criterion, "criterion", "", "what to judge the reply against (required; the server judges its length)")
	cmd.Flags().StringVar(&clientKey, "client-key", "", "your key for this judgement, 1-200 characters (required; reuse it only to recover it)")
	_ = cmd.MarkFlagRequired("message-id")
	_ = cmd.MarkFlagRequired("criterion")
	_ = cmd.MarkFlagRequired("client-key")
	return cmd
}

// unsupportedOptions is the one line a server from before hadron-server#6226
// gets back for --welcome or --ai-config-choice (cli#3737).
const unsupportedOptions = "This server does not support chat welcome or per-turn AI config choice; upgrade the server and try again."

// unsupportedQuery is what a server from before hadron-server#3951 gets back for
// --retrieval-query.
const unsupportedQuery = "This server does not support a retrieval query on a chat turn; upgrade the server and try again."

// maxRetrievalQuery is the server's limit on retrievalQuery.
const maxRetrievalQuery = 512

// exitHelp is the shared result-state exit contract of turn and judge.
const exitHelp = `EXIT CODES. The result is printed whatever its state, so the id is never lost:
APPLIED 0; FAILED or UNKNOWN 1 (UNKNOWN is never success: the model may have
answered); PENDING or RUNNING 5, meaning not finished yet (elsewhere 5 is a
state conflict). Refusals: not found 4, quota or rate limit 1. A request whose
answer never arrived is 7. After PENDING, RUNNING or exit 7 one stderr line says
how to read the stored outcome with the same key; a refusal prints none.`

// requireUTF8 refuses a value JSON could not carry unchanged: encoding would
// silently replace the bad bytes, and a changed client key is a new spend.
func requireUTF8(chatID string, flags map[string]string) error {
	if !utf8.ValidString(chatID) {
		return exitcode.Newf(exitcode.Usage, "<chat-id> is not valid UTF-8")
	}
	for _, name := range []string{"--message", "--message-id", "--criterion", "--client-key", "--ai-config-choice", "--retrieval-query"} {
		if !utf8.ValidString(flags[name]) {
			return exitcode.Newf(exitcode.Usage, "%s is not valid UTF-8", name)
		}
	}
	return nil
}

// modelRefusal keeps the server's code and retry facts on the --json envelope.
type modelRefusal struct {
	error
	code  string
	retry map[string]any
}

func (e *modelRefusal) Unwrap() error                     { return e.error }
func (e *modelRefusal) ServerCode() string                { return e.code }
func (e *modelRefusal) RefusalExtensions() map[string]any { return e.retry }

// nextStep is the one stderr line for a run that ended without an outcome
// (PENDING, RUNNING or exit 7). It does not say "retry": a stored UNKNOWN
// attempt replays as UNKNOWN and is never sent again. A lost request may never
// have reached the server, and then the same key makes the first call.
const nextStep = "run the same command with the same --client-key to read the stored outcome (if the server stored none, that run makes the call); a new key is a new spend"

// printNextStep writes nextStep to stderr. A stderr write failure must not
// replace the command's own result or exit code.
func printNextStep(f *cmdutil.Factory) {
	_, _ = fmt.Fprintln(f.IOStreams.ErrOut, nextStep)
}

func modelCallError(f *cmdutil.Factory, err error) error {
	// One sentence for every refusal of who may spend: never the server's
	// wording, so nothing can read as "exists but forbidden".
	if api.HasErrorCode(err, "CHAT_NOT_FOUND") {
		return &modelRefusal{error: exitcode.Newf(exitcode.NotFound, "chat not found"), code: "CHAT_NOT_FOUND"}
	}
	code := api.ServerCodeOf(err)
	mapped := api.MapError(err)
	if exitcode.FromError(mapped) == exitcode.Unavailable {
		printNextStep(f)
	}
	if code == "" {
		return mapped
	}
	return &modelRefusal{error: mapped, code: code, retry: api.RetryMetadata(err, code)}
}

func noResult(f *cmdutil.Factory) error {
	printNextStep(f)
	return exitcode.Newf(exitcode.Unavailable, "the server returned no result; the outcome is unknown — the same --client-key recovers a stored one")
}

// stateExit turns a returned state into the exit code, after the result is
// printed. A state this build does not know is never success.
func stateExit(f *cmdutil.Factory, state string) error {
	switch gen.ChatTurnState(state) {
	case gen.ChatTurnStateApplied:
		return nil
	case gen.ChatTurnStatePending, gen.ChatTurnStateRunning:
		printNextStep(f)
		return exitcode.Silent(exitcode.Conflict)
	}
	return exitcode.Silent(exitcode.Error)
}

func writeHead(w io.Writer, label, id, state string, replayed bool) error {
	yes := "no"
	if replayed {
		yes = "yes"
	}
	_, err := fmt.Fprintf(w, "%s: %s\nstate: %s\nreplayed: %s\n", label, output.SafeCell(id), output.SafeCell(state), yes)
	return err
}

func writeTurn(w io.Writer, d turnDTO) error {
	if err := writeHead(w, "turn", d.TurnID, d.State, d.Replayed); err != nil {
		return err
	}
	if d.AssistantMessageID != nil {
		if _, err := fmt.Fprintf(w, "assistant message: %s\n", output.SafeCell(*d.AssistantMessageID)); err != nil {
			return err
		}
	}
	if d.ErrorCode != nil {
		if _, err := fmt.Fprintf(w, "error code: %s\n", output.SafeCell(*d.ErrorCode)); err != nil {
			return err
		}
	}
	if d.ErrorCode != nil && *d.ErrorCode == welcomeSuperseded {
		if _, err := fmt.Fprintln(w, "no greeting was stored because a message arrived first; the next turn needs a new --client-key"); err != nil {
			return err
		}
	}
	if d.Response != nil {
		if err := writeRouting(w, *d.Response); err != nil {
			return err
		}
	}
	var err error
	switch {
	case d.Response != nil:
		_, err = fmt.Fprintf(w, "\n%s\n", output.SafeBlock(d.Response.DisplayMessage, math.MaxInt, ""))
	case gen.ChatTurnState(d.State) == gen.ChatTurnStateApplied:
		_, err = fmt.Fprintln(w, "reply: not returned")
	}
	return err
}

// writeRouting names the routing facts that are set (cor:cht:030:02), one line
// each; an ordinary turn prints none.
func writeRouting(w io.Writer, r turnResponseDTO) error {
	var lines []string
	add := func(label, value string) { lines = append(lines, label+": "+output.SafeCell(value)) }
	orYes := func(v *string) string {
		if v == nil || *v == "" {
			return "yes"
		}
		return *v
	}
	if r.ChatEnded {
		add("chat ended", "yes")
	}
	switch {
	case r.StageTransitioned:
		add("stage changed", orYes(r.NewStageName))
	case r.NewStageName != nil:
		add("new stage", *r.NewStageName)
	}
	if r.ConversationCompleted != nil {
		add("conversation completed", *r.ConversationCompleted)
	}
	if r.ConversationHandoff != nil {
		add("handoff", *r.ConversationHandoff)
	}
	if r.DetourReturned {
		add("returned from detour", "yes")
	}
	if !r.OnTrack {
		add("off track", orYes(r.OffTrackReason))
	}
	if r.RejectedNextStage != nil {
		add("stage rejected", *r.RejectedNextStage)
	}
	if r.RoutingSkipped {
		add("routing skipped", "yes")
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

func writeJudge(w io.Writer, d judgeDTO) error {
	if err := writeHead(w, "judge", d.JudgeID, d.State, d.Replayed); err != nil {
		return err
	}
	// Only an APPLIED judge has a score; on any other state "not evaluated"
	// would read as the judge declining.
	if gen.ChatTurnState(d.State) == gen.ChatTurnStateApplied {
		score := "not evaluated"
		if d.Evaluated && d.Score != nil {
			score = strconv.FormatFloat(*d.Score, 'f', -1, 64)
		}
		if _, err := fmt.Fprintf(w, "score: %s\n", score); err != nil {
			return err
		}
	}
	if d.ErrorCode != nil {
		if _, err := fmt.Fprintf(w, "error code: %s\n", output.SafeCell(*d.ErrorCode)); err != nil {
			return err
		}
	}
	if d.Rationale != nil {
		if _, err := fmt.Fprintf(w, "rationale:\n%s\n", output.SafeBlock(*d.Rationale, math.MaxInt, "")); err != nil {
			return err
		}
	}
	return nil
}
