package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	urnlib "github.com/amalitlab/urn-lib-go"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/chatlimits"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// updateAppDTO is the stable --json shape of `app update` (cli#1058). It names
// WHICH fields changed, never their values.
type updateAppDTO struct {
	App                   string   `json:"app"`
	ID                    string   `json:"id"`
	URN                   string   `json:"urn"`
	Name                  string   `json:"name"`
	SessionTimeoutSeconds *int     `json:"sessionTimeoutSeconds"`
	Status                string   `json:"status"`
	Changed               []string `json:"changed"`
	// ChatTurnLimits (cli#3709) is what the App stores after a --chat-limit write; absent otherwise.
	ChatTurnLimits chatlimits.Limits `json:"chatTurnLimits,omitempty"`
}

// errNoUpdatedApp marks a reply that carries no error and no App (updateApp is
// non-null in the schema, so this is a malformed answer, not a result).
var errNoUpdatedApp = errors.New("the server's reply named no App")

func newCmdUpdate(f *cmdutil.Factory) *cobra.Command {
	var settings settingsFlags
	var chatLimits chatlimits.Flags
	var newURN, appType string
	var (
		name, description     string
		policyFile            string
		clearDescription, yes bool
		clearPolicy           bool
		timeout, darkWindow   int
	)
	cmd := &cobra.Command{
		Use:   "update <app-ref>",
		Short: "Update an App's settings",
		Long: `Change an App's settings. Surfaces are descriptive strings, not authorization
boundaries; the portal shows its chat tab when the list contains chat. Updating
surfaces or Agent tools replaces the whole list; their clear flags send [].
Changing type does not change surfaces. Legacy AI keys are not exposed here
(use ai-config for AI configuration). The settings flags
(--create-user-permission, --identify-user-method, --training-mode and the
others) mean the same as on "amalit app install", and each flag's help says what
it sets.

--policy-file <path> sets the App's action-policy link, the App layer of the
chain every run of the App must pass (a run may do an action only if every
layer allows it): a JSON allow-list such as {"allow":["run.execute"]};
{"allow":[]} allows nothing. --clear-policy removes the link (sends null). The
flags are mutually exclusive, and an empty file, a file that is not exactly one
JSON value, or a JSON null is refused locally (exit 2, nothing sent): a null
would clear the link, so only --clear-policy does that. Neither flag sends no
policy at all, so an older server keeps working. The server owns who may set
it (the App's owner, or an org ADMIN for an org-owned App) and the shape; see
which layer denies an action with amalit policy explain.

--team-dark-window-seconds sets how long the whole team may be silent before
it counts as dark: ` + cmdutil.DarkWindowRangeHelp + ` seconds, ` + cmdutil.DarkWindowDefaultHelp + ` by default (see amalit team dark,
which shows the App's window). The value is sent as given; the server rules on
the range and on who may set it (whoever manages the App). It is written as its
own request, before the other settings. Needs a server at 0.92.0 or later; a
server without the setting rejects that request before it runs (exit 2, the CLI
and server schema versions are out of sync), so the window and the other
settings are not written; chat limits, which go first, stay written and the
command says so.

Only the flags you pass are sent; every other field keeps its stored value.
description can also be CLEARED, with a separate explicit
flag (--clear-description); name and the timeout have
no clear. Passing no flag changes nothing and is refused. The server stays
the only authority: its validation and authorization refusals are shown as
returned, and the CLI invents no timeout default and clamps nothing.

The target App (as resolved) and the NAMES of the fields to change are shown
for confirmation; a rename also shows the old and new full URNs. Without a terminal, pass
--yes. If the connection drops after the request is sent, the outcome is
unknown: nothing is retried and no success is claimed — read the App back
before trying again.`,
		Example: `  amalit app update hrn:app:acme.com:support --name "Support Desk" --yes
  amalit app update acme.com:support --session-timeout-seconds 3600
  amalit app update acme.com:support --clear-description --yes
  amalit app update acme.com:support --policy-file app-policy.json --yes
  amalit app update acme.com:support --clear-policy --yes
  amalit app update acme.com:support --team-dark-window-seconds 3600 --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fl := cmd.Flags()
			if fl.Changed("description") && clearDescription {
				return exitcode.Newf(exitcode.Usage, "--description and --clear-description are mutually exclusive")
			}
			if fl.Changed("policy-file") && clearPolicy {
				return exitcode.Newf(exitcode.Usage, "--policy-file and --clear-policy are mutually exclusive")
			}

			prepared, err := settings.prepare(cmd)
			if err != nil {
				return err
			}
			var urnPtr *string
			var typePtr *gen.AppType
			if fl.Changed("urn") {
				if err := cmdutil.ValidateURNSlug("--urn", newURN); err != nil {
					return err
				}
				urnPtr = &newURN
				prepared.changed = append(prepared.changed, "urn")
			}
			if fl.Changed("type") {
				v := gen.AppType(appType)
				if !slices.Contains(gen.AllAppType, v) {
					return exitcode.Newf(exitcode.Usage, "invalid --type")
				}
				typePtr = &v
				prepared.changed = append(prepared.changed, "appType")
			}
			var (
				namePtr    *string
				descJSON   json.RawMessage
				timeoutPtr *int
				changed    = prepared.changed
			)
			if fl.Changed("name") {
				namePtr = &name
				changed = append(changed, "name")
			}
			switch {
			case fl.Changed("description"):
				descJSON = mustJSONString(description)
				changed = append(changed, "description")
			case clearDescription:
				descJSON = json.RawMessage("null")
				changed = append(changed, "description (cleared)")
			}
			if fl.Changed("session-timeout-seconds") {
				timeoutPtr = &timeout
				changed = append(changed, "sessionTimeoutSeconds")
			}
			// cli#1640: absent unless a policy flag is given, so the request
			// and the document never mention it for an older server.
			var policyJSON json.RawMessage
			switch {
			case fl.Changed("policy-file"):
				policyJSON, err = readPolicyFile(policyFile, adviseClearPolicy)
				if err != nil {
					return err
				}
				changed = append(changed, "policy")
			case clearPolicy:
				policyJSON = json.RawMessage("null")
				changed = append(changed, "policy (cleared)")
			}
			// cli#3709: validated here, so a bad value sends nothing.
			limitsPlan, err := chatLimits.Plan()
			if err != nil {
				return err
			}
			if limitsPlan != nil {
				changed = append(changed, limitsPlan.Names()...)
			}
			setDarkWindow := fl.Changed("team-dark-window-seconds")
			if setDarkWindow {
				changed = append(changed, "teamDarkWindowSeconds")
			}
			if len(changed) == 0 {
				return exitcode.Newf(exitcode.Usage, "nothing to update: pass a setting flag or a true --clear-* flag")
			}

			appRef, err := cmdutil.CanonicalAppRef("<app-ref>", args[0])
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			prompt := fmt.Sprintf("Update App %s: %s?", appRef, strings.Join(changed, ", "))
			if urnPtr != nil && !yes && f.IOStreams.IsInputTerminal() {
				metadata, err := gen.GetAppRenameURN(cmd.Context(), client, appRef)
				if err != nil {
					return api.MapError(err)
				}
				if metadata.App == nil {
					return exitcode.Newf(exitcode.NotFound, "App not found")
				}
				oldURN := metadata.App.Urn
				parsed, err := urnlib.ParseUrn(oldURN)
				if err != nil || len(parsed.PathSegments) < 2 {
					return exitcode.Newf(exitcode.Error, "server returned an invalid App URN")
				}
				renamed, err := urnlib.ComposeUrnV2("app", parsed.PathSegments[0], newURN)
				if err != nil {
					return exitcode.Newf(exitcode.Usage, "invalid App rename")
				}
				prompt = fmt.Sprintf("Update App %s -> %s: %s?", oldURN, renamed, strings.Join(changed, ", "))
			}
			if err := cmdutil.Confirm(f.IOStreams, yes, prompt); err != nil {
				return err
			}
			// cli#3709: the lower chat limits go first, as their own pair of requests (read
			// the stored object, write it merged), so a value the server refuses leaves the
			// rest of this command unsent.
			var limitsOut chatlimits.Limits
			var limitsApp *gen.SetAppChatTurnLimitsUpdateApp
			var written []string   // what earlier requests of this command already stored
			writtenPlural := false // whether the note's subject takes "were"
			var darkApp *gen.SetAppTeamDarkWindowUpdateApp
			limitsHidden := false // the reply held limits this CLI cannot show: no "none set" over them (#4172)
			// One update can be several requests. When a later one fails, say what was
			// already written, so a failed command is not read as "nothing changed".
			fail := func(e error) error {
				if len(written) > 0 {
					verb := "was"
					if writtenPlural {
						verb = "were"
					}
					fmt.Fprintf(f.IOStreams.ErrOut, "note: %s %s already written before this failure; the remaining changes may not have been applied\n", strings.Join(written, " and "), verb)
				}
				return e
			}
			// writeFailed words the failure of a sent mutation.
			writeFailed := func(err error) error {
				if errors.Is(err, errNoUpdatedApp) {
					// The request was sent and answered without an error but with no
					// App: whether it applied is unknown, so nothing is claimed.
					return fail(exitcode.New(exitcode.Unavailable, fmt.Errorf("app update outcome unknown (sent once, not retried; read the App back before retrying): %w", err)))
				}
				mapped := api.MapError(err)
				if exitcode.FromError(mapped) == exitcode.Unavailable {
					return fail(exitcode.New(exitcode.Unavailable, fmt.Errorf("app update outcome unknown (sent once, not retried; read the App back before retrying): %w", mapped)))
				}
				if api.IsInternalFaultOnWrite(mapped) {
					// cli#4300: an internal fault after a sent write is an unknown outcome too; exit 1 stays (#898).
					return fail(exitcode.New(exitcode.Error, fmt.Errorf("app update outcome unknown (sent once, not retried; read the App back before retrying): %w", mapped)))
				}
				return fail(mapped)
			}
			if limitsPlan != nil {
				cur, err := gen.GetAppChatTurnLimits(cmd.Context(), client, appRef)
				if err != nil {
					return api.MapError(err)
				}
				if cur.App == nil {
					return exitcode.Newf(exitcode.NotFound, "App not found")
				}
				// Null reads as unset. The server withholds the field only from a member, and a
				// member's write is refused by the server before it changes anything.
				var stored json.RawMessage
				if cur.App.ChatTurnLimits != nil {
					stored = *cur.App.ChatTurnLimits
				}
				merged, err := limitsPlan.Merge(stored)
				if err != nil {
					return err
				}
				resp, err := gen.SetAppChatTurnLimits(cmd.Context(), client, appRef, &merged)
				if err != nil {
					return api.MapError(err)
				}
				if resp.UpdateApp == nil {
					return exitcode.Newf(exitcode.Error, "server returned no App")
				}
				if resp.UpdateApp.ChatTurnLimits != nil {
					limitsOut = chatlimits.ParseOrNote(f.IOStreams.ErrOut, *resp.UpdateApp.ChatTurnLimits)
					limitsHidden = chatlimits.Hidden(*resp.UpdateApp.ChatTurnLimits)
				}
				limitsApp = resp.UpdateApp
				written, writtenPlural = append(written, "the chat turn limits"), true
			}
			// cli#3912: its own document, so no other update names the argument.
			if setDarkWindow {
				resp, err := gen.SetAppTeamDarkWindow(cmd.Context(), client, appRef, darkWindow)
				if err == nil && resp.UpdateApp == nil {
					err = errNoUpdatedApp
				}
				if err != nil {
					return writeFailed(err)
				}
				darkApp = resp.UpdateApp
				written = append(written, "the dark-team window")
			}
			var dto updateAppDTO
			dto.ChatTurnLimits = limitsOut
			dto.App = appRef
			dto.Status = "updated"
			dto.Changed = changed
			otherChanges := len(changed)
			if limitsPlan != nil {
				otherChanges -= len(limitsPlan.Names())
			}
			if setDarkWindow {
				otherChanges--
			}
			if otherChanges == 0 && darkApp != nil {
				dto.ID, dto.URN, dto.Name, dto.SessionTimeoutSeconds = darkApp.Id, darkApp.Urn, darkApp.Name, darkApp.SessionTimeoutSeconds
			} else if otherChanges == 0 {
				// Only chat limits were asked for, and they are written.
				dto.ID, dto.URN, dto.Name, dto.SessionTimeoutSeconds = limitsApp.Id, limitsApp.Urn, limitsApp.Name, limitsApp.SessionTimeoutSeconds
			} else if policyJSON != nil {
				resp, callErr := gen.UpdateAppSettingsPolicy(cmd.Context(), client, appRef, namePtr, descJSON, timeoutPtr, urnPtr, typePtr, prepared.expiresJSON, prepared.dormancy, prepared.expire, prepared.permission, prepared.identify, prepared.ttl, prepared.training, prepared.tools, prepared.surfaces, policyJSON)
				err = callErr
				if err == nil {
					if u := resp.UpdateApp; u == nil {
						err = errNoUpdatedApp
					} else {
						dto.ID = u.Id
						dto.URN = u.Urn
						dto.Name = u.Name
						dto.SessionTimeoutSeconds = u.SessionTimeoutSeconds
					}
				}
			} else if len(prepared.changed) > 0 {
				resp, callErr := gen.UpdateAppSettings(cmd.Context(), client, appRef, namePtr, descJSON, timeoutPtr, urnPtr, typePtr, prepared.expiresJSON, prepared.dormancy, prepared.expire, prepared.permission, prepared.identify, prepared.ttl, prepared.training, prepared.tools, prepared.surfaces)
				err = callErr
				if err == nil {
					if u := resp.UpdateApp; u == nil {
						err = errNoUpdatedApp
					} else {
						dto.ID = u.Id
						dto.URN = u.Urn
						dto.Name = u.Name
						dto.SessionTimeoutSeconds = u.SessionTimeoutSeconds
					}
				}
			} else {
				resp, callErr := gen.UpdateApp(cmd.Context(), client, appRef, namePtr, descJSON, timeoutPtr)
				err = callErr
				if err == nil {
					if u := resp.UpdateApp; u == nil {
						err = errNoUpdatedApp
					} else {
						dto.ID = u.Id
						dto.URN = u.Urn
						dto.Name = u.Name
						dto.SessionTimeoutSeconds = u.SessionTimeoutSeconds
					}
				}
			}
			if err != nil {
				return writeFailed(err)
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if _, err := fmt.Fprintf(w, "✓ Updated App %s (%s)\n", appRef, strings.Join(changed, ", ")); err != nil {
					return err
				}
				if limitsPlan == nil || limitsHidden {
					return nil
				}
				return chatlimits.Write(w, dto.ChatTurnLimits, nil)
			})
		},
	}
	settings.flags(cmd, false)
	fl := cmd.Flags()
	fl.StringVar(&newURN, "urn", "", "new App slug; confirmation names the old and new full URNs")
	fl.StringVar(&appType, "type", "", "App type: AGENT|AUTOMATION|CHATBOT|CLOUD|IOT|WORKSTATION; leaves surfaces unchanged")
	fl.StringVar(&name, "name", "", "the App's new name")
	fl.StringVar(&description, "description", "", "the App's new description")
	fl.BoolVar(&clearDescription, "clear-description", false, "clear the description (sends null)")
	fl.StringVar(&policyFile, "policy-file", "", "path to a JSON file holding the App's action-policy link, e.g. {\"allow\":[\"run.execute\"]}; null is refused (use --clear-policy)")
	fl.BoolVar(&clearPolicy, "clear-policy", false, "remove the App's action-policy link (sends null)")
	fl.IntVar(&timeout, "session-timeout-seconds", 0, "the session timeout in seconds (the server validates the value)")
	fl.IntVar(&darkWindow, "team-dark-window-seconds", 0, "seconds the whole team may be silent before it is dark: "+cmdutil.DarkWindowRangeHelp+", default "+cmdutil.DarkWindowDefaultHelp+" (the server validates the value)")
	chatLimits.Register(cmd, "App")
	fl.BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	cmdutil.RetireFlags(cmd, "an installed Agent's boot prompt is now a node: write the source in the App install memory (role boot-prompt, amalit node update), compile it with `amalit app agent compile`, then have the App's manager approve the compiled node with `amalit node approve <compiled-node-ref>`",
		cmdutil.RetiredFlag{Name: "system-prompt"}, cmdutil.RetiredFlag{Name: "system-prompt-file"}, cmdutil.RetiredFlag{Name: "clear-system-prompt", Bool: true})
	return cmd
}

func mustJSONString(s string) json.RawMessage {
	b, _ := json.Marshal(s) // a string always marshals
	return b
}
