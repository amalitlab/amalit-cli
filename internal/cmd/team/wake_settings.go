package team

// `team wake-settings` — one worker's wake settings (cli#1292 over server
// #1747, cor:agt:080:03). `get` is any App participant's read; `set` is the
// worker itself, its holder or whoever manages the App (cor:agt:080:21).
// Retired isolation surfaces are absent (cli#1743).

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

type wakeTickerDTO struct {
	ID             string  `json:"id"`
	URN            *string `json:"urn"`
	Name           string  `json:"name"`
	CadenceSeconds int     `json:"cadenceSeconds"`
	Enabled        bool    `json:"enabled"`
}

type wakeSubscriptionDTO struct {
	ID        string         `json:"id"`
	Ticker    *wakeTickerDTO `json:"ticker"`
	ViaGrant  bool           `json:"viaGrant"`
	CreatedAt string         `json:"createdAt"`
}

type wakeSettingsDTO struct {
	Worker                  taskPartyDTO          `json:"worker"`
	Mentions                string                `json:"mentions"`
	PausedUntil             *string               `json:"pausedUntil"`
	Subscriptions           []wakeSubscriptionDTO `json:"subscriptions"`
	EffectiveCadenceSeconds *int                  `json:"effectiveCadenceSeconds"`
	Dormant                 bool                  `json:"dormant"`
	// Absent on a server without opt-outs; [] means none (cli#3944).
	OptOuts *[]wakeOptOutDTO `json:"optOuts,omitempty"`
}

// wakeOptOutDTO is one role-Agent ticker the worker ended for itself
// (cor:agt:080:20).
type wakeOptOutDTO struct {
	ID          string  `json:"id"`
	TickerID    string  `json:"tickerId"`
	TickerURN   *string `json:"tickerUrn"`
	TickerName  string  `json:"tickerName"`
	CreatedAt   string  `json:"createdAt"`
	EndedAt     *string `json:"endedAt"`
	EndedReason *string `json:"endedReason"`
}

func dropOptOutsForOldServer(c graphql.Client) graphql.Client {
	return api.DropUnknownFields(c, "WorkerWakeSettings.optOuts")
}

func wakeSettingsDTOFrom(s *gen.WorkerWakeSettingsFields) wakeSettingsDTO {
	dto := wakeSettingsDTO{
		Mentions:                string(s.Mentions),
		PausedUntil:             s.PausedUntil,
		Subscriptions:           []wakeSubscriptionDTO{},
		EffectiveCadenceSeconds: s.EffectiveCadenceSeconds,
		Dormant:                 s.Dormant,
	}
	if s.Worker != nil {
		n := s.Worker.DisplayName
		dto.Worker = taskPartyDTO{ID: s.Worker.Id, Kind: "WORKER", Name: &n, Urn: s.Worker.Urn}
	}
	for _, sub := range s.Subscriptions {
		if sub == nil {
			continue
		}
		d := wakeSubscriptionDTO{ID: sub.Id, ViaGrant: sub.ViaGrant, CreatedAt: sub.CreatedAt}
		if t := sub.Ticker; t != nil {
			d.Ticker = &wakeTickerDTO{ID: t.Id, URN: t.Urn, Name: t.Name, CadenceSeconds: t.CadenceSeconds, Enabled: t.Enabled}
		}
		dto.Subscriptions = append(dto.Subscriptions, d)
	}
	if s.OptOuts != nil {
		out := []wakeOptOutDTO{}
		for _, x := range s.OptOuts {
			if x == nil {
				continue
			}
			o := wakeOptOutDTO{ID: x.Id, CreatedAt: x.CreatedAt, EndedAt: x.EndedAt}
			if x.EndedReason != nil {
				r := *x.EndedReason
				o.EndedReason = &r
			}
			if t := x.Ticker; t != nil {
				o.TickerID, o.TickerURN, o.TickerName = t.Id, t.Urn, t.Name
			}
			out = append(out, o)
		}
		dto.OptOuts = &out
	}
	return dto
}

// wakeSettingsRefusalCodes are the refusals these two calls document, kept as the
// message prefix; the exit code is the mapped one, unchanged.
var wakeSettingsRefusalCodes = []string{"WAKE_SETTINGS_FORBIDDEN", "FORBIDDEN", "WORKER_NOT_FOUND", "BAD_USER_INPUT"}

func wakeSettingsError(err error) error { return prefixedRefusal(err, wakeSettingsRefusalCodes) }

// prefixedRefusal maps err and, for a documented refusal code, keeps the code
// as the message prefix; the exit code is the mapped one, unchanged.
func prefixedRefusal(err error, codes []string) error {
	mapped := api.MapError(err)
	for _, code := range codes {
		if api.HasErrorCode(err, code) {
			return exitcode.Newf(exitcode.FromError(mapped), "%s: %s", code, mapped.Error())
		}
	}
	return mapped
}

// wakeWorkerRef takes the --worker value. The two operations take no App, so
// a bare NAME cannot be resolved: only an id or a worker URN names its worker.
func wakeWorkerRef(v string) (string, error) {
	ref := strings.TrimSpace(v)
	if !workerRefIsSelfSufficient(ref) {
		return "", exitcode.Newf(exitcode.Usage,
			"pass a worker id or fully-qualified ama:worker: URN (names are not addresses); `amalit team worker list` shows the refs; the value given is not shown")
	}
	return ref, nil
}

func newCmdTeamWakeSettings(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "wake-settings",
		Short: "Show or change a worker's wake settings",
		Long: `A wake is the nudge that makes an idle worker check the team chat. A worker's
wake settings say whether a mention wakes it at once or not at
all, whether it is paused until some time, which live ticker subscriptions it
has and the fastest cadence they give, and whether it is dormant (its mentions
are held back, never dropped). ` + "`get`" + ` shows them for any participant of the
App, with the server's defaults when the worker has none stored; ` + "`set`" + ` changes
the mention setting and the pause for the worker itself, its holder or whoever
manages the App, never the may-subscribe-workers grant (the
permission to subscribe other workers to tickers). Both take the worker's id or URN.

Which one to use:
  team wake-settings: one worker's own mention setting and pause.
  team pause: hold regular wakes for the whole App ("amalit team pause --help").
  team stop: stop signals for chosen workers at a level and scope.
  team wakes: read which wakes are due now ("amalit team wakes due --preview").`,
	}
	cmd.AddCommand(newCmdTeamWakeSettingsGet(f), newCmdTeamWakeSettingsSet(f))
	return cmd
}

func newCmdTeamWakeSettingsGet(f *cmdutil.Factory) *cobra.Command {
	var worker string
	cmd := &cobra.Command{
		Use:   "get --worker <id-or-URN>",
		Short: "Show a worker's wake settings",
		Long: `Show one worker's wake settings exactly as the server returns them: the
mention setting (IMMEDIATE or OFF), the pause, the live ticker subscriptions
and the effective cadence they give, dormant, and the role Agent's tickers the
worker has opted out of (left out by a server without them). A
worker with no stored settings shows the server's defaults.`,
		Example: `  amalit team wake-settings get --worker hrn:worker:acme.com:ops:iris
  amalit team wake-settings get --worker <worker-id> --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := wakeWorkerRef(worker)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.WorkerWakeSettings(cmd.Context(), dropOptOutsForOldServer(client), ref)
			if err != nil {
				return wakeSettingsError(err)
			}
			if resp.WorkerWakeSettings == nil {
				return exitcode.Newf(exitcode.NotFound, "the server returned no wake settings for the worker (the ref given is not shown)")
			}
			dto := wakeSettingsDTOFrom(&resp.WorkerWakeSettings.WorkerWakeSettingsFields)
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return renderWakeSettings(w, dto) })
		},
	}
	cmd.Flags().StringVar(&worker, "worker", "", "Worker ID or fully-qualified worker URN (required)")
	_ = cmd.MarkFlagRequired("worker")
	return cmd
}

func newCmdTeamWakeSettingsSet(f *cmdutil.Factory) *cobra.Command {
	var worker, mentions, pausedUntil string
	var clearPause bool
	cmd := &cobra.Command{
		Use:   "set --worker <id-or-URN> [--mentions immediate|off] [--paused-until <RFC3339>] [--clear-pause]",
		Short: "Change a worker's mention setting or pause",
		Long: `Change one worker's wake settings and print the settings the server returns.
Only the flags you give are sent: a setting you do not name is kept. --mentions
is immediate or off. --paused-until (RFC 3339, a time in the future) pauses the worker's wakes until
that time; --clear-pause ends a pause and cannot be combined with
--paused-until. At least one of the three is required. Without --instruction
this is the person's write. With --instruction the write goes out through this
worktree's worker session when that binding is complete, for this server, and
unchanged since the command started; otherwise it goes out as the signed-in
person with the claim still sent (a note on stderr says why). This command
names no App: the server resolves the target, so the CLI cannot check the
worker's App here. A binding for another App is sent as it is, with no note,
and the server accepts or refuses it. Who may change them is
the server's rule: the worker itself, its holder or whoever
manages the App.`,
		Example: `  amalit team wake-settings set --worker hrn:worker:acme.com:ops:iris --mentions off
  amalit team wake-settings set --worker <worker-id> --paused-until <future RFC 3339 time>
  amalit team wake-settings set --worker <worker-id> --clear-pause`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// cli#2774: parse the claim first; the write names no App, so the
			// server resolves the target and the binding is verified locally
			// (BeginServerTargetInstructedWrite), never inferred from the ref.
			var claim *gen.ActInstructionInput
			var instructed func(context.Context) (context.Context, bool, error)
			if cmd.Flags().Changed("instruction") {
				raw, err := cmd.Flags().GetString("instruction")
				if err != nil {
					return err
				}
				if claim, err = parseInstruction(raw); err != nil {
					return err
				}
				instructed = BeginServerTargetInstructedWrite(f)(cmd.Context())
			}
			ref, err := wakeWorkerRef(worker)
			if err != nil {
				return err
			}
			input := gen.WorkerWakeSettingsInput{}
			if cmd.Flags().Changed("mentions") {
				m := gen.MentionWake(strings.ToUpper(strings.TrimSpace(mentions)))
				if m != gen.MentionWakeImmediate && m != gen.MentionWakeOff {
					return exitcode.Newf(exitcode.Usage, "--mentions takes immediate or off")
				}
				input.Mentions = &m
			}
			if cmd.Flags().Changed("paused-until") {
				if _, err := time.Parse(time.RFC3339, pausedUntil); err != nil {
					return exitcode.Newf(exitcode.Usage, "--paused-until takes an RFC 3339 timestamp, e.g. 2026-11-01T00:00:00Z")
				}
				input.PausedUntil = &pausedUntil
			}
			if clearPause {
				if input.PausedUntil != nil {
					return exitcode.Newf(exitcode.Usage, "--clear-pause and --paused-until contradict each other: give one")
				}
				input.ClearPause = &clearPause
			}
			if input.Mentions == nil && input.PausedUntil == nil && input.ClearPause == nil {
				return exitcode.Newf(exitcode.Usage, "nothing to change: give --mentions, --paused-until or --clear-pause")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if claim != nil {
				// cli#2491 F1, as on host issue: an explicit instruction owns
				// attribution, so the authored-write middleware must not
				// attach a binding the claim did not verify — including when
				// the helper below falls back to the person (then this write
				// carries the claim, headerless, never the unverified session).
				ctx = withAsPerson(ctx)
				// Order: withAsPerson only makes the middleware skip its own
				// ambient binding (it is a flag the middleware reads per request);
				// it does not remove a session already on ctx, so the session header
				// instructed attaches next still goes out with the claim.
				var e error
				ctx, _, e = instructed(ctx)
				if e != nil {
					return e
				}
			}
			resp, err := sendWorkerWakeSettings(ctx, client, ref, &input, claim)
			if err != nil {
				return wakeSettingsError(err)
			}
			if resp.SetWorkerWakeSettings == nil {
				return exitcode.Newf(exitcode.Error, "server returned no wake settings; read them with `team wake-settings get` before retrying")
			}
			dto := wakeSettingsDTOFrom(&resp.SetWorkerWakeSettings.WorkerWakeSettingsFields)
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return renderWakeSettings(w, dto) })
		},
	}
	cmd.Flags().StringVar(&worker, "worker", "", "Worker ID or fully-qualified worker URN (required)")
	cmd.Flags().StringVar(&mentions, "mentions", "", "immediate or off")
	cmd.Flags().StringVar(&pausedUntil, "paused-until", "", "pause the worker's wakes until this future RFC 3339 time")
	cmd.Flags().BoolVar(&clearPause, "clear-pause", false, "end the worker's pause (not with --paused-until)")
	addManagerInstruction(cmd)
	_ = cmd.MarkFlagRequired("worker")
	return cmd
}

func renderWakeSettings(w io.Writer, d wakeSettingsDTO) error {
	name := "(unnamed)"
	if d.Worker.Name != nil {
		name = output.SafeCell(*d.Worker.Name)
	}
	line := func(k, v string) error { _, err := fmt.Fprintf(w, "%-24s %s\n", k+":", v); return err }
	cadence := "none"
	if d.EffectiveCadenceSeconds != nil {
		cadence = fmt.Sprintf("%d s", *d.EffectiveCadenceSeconds)
	}
	for _, kv := range [][2]string{
		{"worker", name},
		{"worker id", d.Worker.ID},
		{"worker urn", strOr(d.Worker.Urn)},
		{"mentions", d.Mentions},
		{"paused until", strOr(d.PausedUntil)},
		{"effective cadence", cadence},
		{"dormant", yesNo(d.Dormant)},
	} {
		if err := line(kv[0], kv[1]); err != nil {
			return err
		}
	}
	if d.OptOuts != nil {
		if len(*d.OptOuts) == 0 {
			if err := line("opted out of", "none"); err != nil {
				return err
			}
		}
		for _, o := range *d.OptOuts {
			if err := line("opted out of", optOutText(o)); err != nil {
				return err
			}
		}
	}
	if len(d.Subscriptions) == 0 {
		return line("subscriptions", "none")
	}
	t := output.NewTable(w, "SUBSCRIPTION", "TICKER", "TICKER ID", "TICKER URN", "CADENCE", "ENABLED", "VIA GRANT", "CREATED")
	for _, s := range d.Subscriptions {
		tk, tkID, tkURN, cad, en := "-", "-", "-", "-", "-"
		if s.Ticker != nil {
			tk, tkID, tkURN = output.SafeCell(s.Ticker.Name), s.Ticker.ID, strOr(s.Ticker.URN)
			cad, en = fmt.Sprintf("%d s", s.Ticker.CadenceSeconds), yesNo(s.Ticker.Enabled)
		}
		t.Row(s.ID, tk, tkID, tkURN, cad, en, yesNo(s.ViaGrant), s.CreatedAt)
	}
	return t.Flush()
}

// optOutText is one opt-out as a line: the ticker (its name and URN or id, or
// that the server named none), when it began, and, once it has ended, when and
// why (cli#4220 F8). Every value from the server goes through SafeCell.
func optOutText(o wakeOptOutDTO) string {
	ref := o.TickerID
	if o.TickerURN != nil {
		ref = *o.TickerURN
	}
	var b strings.Builder
	switch name := output.SafeCell(o.TickerName); {
	case o.TickerName == "" && ref == "":
		b.WriteString("a ticker the server did not name")
	case ref == "":
		b.WriteString(name)
	case o.TickerName == "":
		b.WriteString(output.SafeCell(ref))
	default:
		b.WriteString(name + " (" + output.SafeCell(ref) + ")")
	}
	b.WriteString(" since " + output.SafeCell(o.CreatedAt))
	if o.EndedAt != nil {
		b.WriteString(", ended " + output.SafeCell(*o.EndedAt))
		if o.EndedReason != nil && *o.EndedReason != "" {
			b.WriteString(" (" + output.SafeCell(*o.EndedReason) + ")")
		}
	}
	return b.String()
}
