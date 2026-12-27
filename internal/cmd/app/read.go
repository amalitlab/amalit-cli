package app

import (
	"fmt"
	"io"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/approster"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/chatlimits"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// Deliberately separate from the list DTO: this gate exposes identity only.
type appGetDTO struct {
	SelfJoin    *selfJoinDTO `json:"selfJoin"`
	ID          string       `json:"id"`
	URN         string       `json:"urn"`
	Name        string       `json:"name"`
	AppType     string       `json:"appType"`
	Description *string      `json:"description"`
	// cli#1913: the App's chatbot AI config pin (an id, never a key), the
	// server-returned name when the App's enabled choices carry it, and whether
	// they did. A pin they do not carry is shown by id and is not called in use.
	ChatbotAiConfigID     *string `json:"chatbotAiConfigId"`
	ChatbotAiConfigName   *string `json:"chatbotAiConfigName"`
	ChatbotAiConfigListed *bool   `json:"chatbotAiConfigListed"`
	// cli#4542: the App's main Agent. Null means none, or one the caller may not read (the server does not say
	// which), and also a server before App.mainAgent; the keys are always present.
	MainAgentID   *string `json:"mainAgentId"`
	MainAgentURN  *string `json:"mainAgentUrn"`
	MainAgentName *string `json:"mainAgentName"`
	// cli#3709: the lower chat limits this App stores, by key, and the platform's
	// maximums. Both are absent when none is set, when the server withholds them from a
	// member, or when it predates hadron-server#6103.
	ChatTurnLimits        chatlimits.Limits `json:"chatTurnLimits,omitempty"`
	ChatTurnLimitMaximums chatlimits.Limits `json:"chatTurnLimitMaximums,omitempty"`
}

type appKeyMetadataDTO struct {
	ID         string  `json:"id"`
	KeyPreview string  `json:"keyPreview"`
	Label      *string `json:"label"`
	CreatedAt  string  `json:"createdAt"`
	LastUsedAt *string `json:"lastUsedAt"`
	RevokedAt  *string `json:"revokedAt"`
}

func requiredReadAppRef(ref string) (string, error) {
	canonical, err := cmdutil.CanonicalAppRef("<app-ref>", ref)
	if err != nil {
		return "", err
	}
	if canonical == "" {
		return "", exitcode.Newf(exitcode.Usage, "an App reference is required; pass an App ID or hrn:app:<root>:<slug>")
	}
	return canonical, nil
}

func newCmdGet(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <app-ref>",
		Short: "Read one App's identity",
		Long: `Read one App's ID, URN, name, type and nullable description.

Pass an App ID, hrn:app:<root>:<slug>, or the <root>:<slug> short form.
This read does not request settings or nested keys. It shows the App's chatbot
AI config (id, and the name when the App's enabled choices carry it; see
app chatbot-ai-config) and never a key. It names the App's main Agent,
the one Agent the App names as its own (set it with app agent set-main):
"main agent: <name> (<urn>)", and mainAgentId, mainAgentUrn and mainAgentName in
--json, always present. When there is none, or you may not read it, the line
reads "main agent: none, or not visible to you" and the --json fields are null;
the server does not say which. A server that does not report a main Agent
prints no line, and the fields are null. A null description stays null in JSON and displays as - in text; it does not say
whether the value is unset or withheld. The server decides access.
Self-join shows OPEN, CLOSED or MEMBER, with the role for OPEN; null means
the server did not provide an answer (withheld or unsupported). OPEN does not
guarantee a join: capacity is not disclosed.`,
		Example: `  amalit app get hrn:app:acme.com:support
  amalit app get acme.com:support --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := requiredReadAppRef(args[0])
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.GetAppMetadata(cmd.Context(), client, ref)
			if err != nil {
				return api.MapError(err)
			}
			a := resp.App
			if a == nil {
				return exitcode.Newf(exitcode.NotFound, "no App found (the App ref given is not shown)")
			}
			selfJoin, err := readSelfJoin(cmd.Context(), client, ref)
			if err != nil {
				return err
			}
			pinID, pinWithheld, err := readChatbotPin(cmd.Context(), client, ref, true)
			if err != nil {
				return err
			}
			pin := resolveChatbotPin(cmd.Context(), f, client, ref, pinID, pinWithheld)
			// cli#3709: its own read, so a server before #6103 still answers app get.
			limitsResp, limitsErr := gen.GetAppChatTurnLimits(cmd.Context(), client, ref)
			if limitsErr != nil && !api.IsFrameworkValidationOnlyFor(limitsErr, "chatTurnLimits", "chatTurnLimitMaximums") {
				return api.MapError(limitsErr)
			}
			var storedLimits, maxLimits chatlimits.Limits
			if limitsErr == nil && limitsResp != nil && limitsResp.App != nil {
				if limitsResp.App.ChatTurnLimits != nil {
					storedLimits = chatlimits.ParseOrNote(f.IOStreams.ErrOut, *limitsResp.App.ChatTurnLimits)
				}
				maxLimits = chatlimits.ParseOrNote(f.IOStreams.ErrOut, limitsResp.ChatTurnLimitMaximums)
			}
			// cli#4542: its own read, so a server before App.mainAgent still answers app get.
			main, err := approster.FetchMain(cmd.Context(), client, ref)
			if err != nil {
				return err
			}
			dto := appGetDTO{ChatTurnLimits: storedLimits, ChatTurnLimitMaximums: maxLimits, SelfJoin: selfJoin, ID: a.Id, URN: a.Urn, Name: a.Name, AppType: string(a.AppType), Description: a.Description,
				ChatbotAiConfigID: pin.ID, ChatbotAiConfigName: pin.Name, ChatbotAiConfigListed: pin.Listed}
			if main.Agent != nil {
				dto.MainAgentID, dto.MainAgentURN, dto.MainAgentName = &main.Agent.ID, &main.Agent.URN, &main.Agent.Name
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "id: %s\nurn: %s\nname: %s\ntype: %s\ndescription: %s\nchatbot AI config: %s\n", output.SafeCell(dto.ID), output.SafeCell(dto.URN), output.SafeCell(dto.Name), output.SafeCell(dto.AppType), output.SafeCell(optionalReadText(dto.Description)), chatbotPinText(pin))
				if err != nil {
					return err
				}
				if len(dto.ChatTurnLimits) > 0 {
					if err := chatlimits.Write(w, dto.ChatTurnLimits, dto.ChatTurnLimitMaximums); err != nil {
						return err
					}
				}
				if main.Known {
					line := "main agent: none, or not visible to you"
					if main.Agent != nil {
						line = fmt.Sprintf("main agent: %s (%s)", output.SafeCell(main.Agent.Name), output.SafeCell(main.Agent.URN))
					}
					if _, err := fmt.Fprintln(w, line); err != nil {
						return err
					}
				}
				return writeSelfJoin(w, dto.SelfJoin)
			})
		},
	}
}

// appKeyUseDTO is one host-key use. One GraphQL request is one use however many root fields it selects
// (hadron-server#6234), so Actions and OperationIDs list every distinct action and every operation it named, in the
// server's order; Action and OperationID are the first of them, kept for existing readers. The lists are [] and
// never null.
type appKeyUseDTO struct {
	HostID       string   `json:"hostId"`
	Action       string   `json:"action"`
	Actions      []string `json:"actions"`
	Count        *int     `json:"count"`
	OperationID  *string  `json:"operationId"`
	OperationIDs []string `json:"operationIds"`
	RefusedCode  *string  `json:"refusedCode"`
	UsedAt       string   `json:"usedAt"`
}

// appKeyDetailDTO is the --scopes row: the metadata fields plus what the key
// holds. The HostUses fields are pointers so they are absent unless --host-uses
// asked for them.
type appKeyDetailDTO struct {
	appKeyMetadataDTO
	Scopes          []appKeyScopeDTO `json:"scopes"`
	HostUses        *[]appKeyUseDTO  `json:"hostUses,omitempty"`
	HostUsesTotal   *int             `json:"hostUsesTotal,omitempty"`
	HostUsesHasMore *bool            `json:"hostUsesHasMore,omitempty"`
}

// maxHostUses is the server's page cap for AppKey.hostUsesPage: a larger limit
// is served as this many, never refused. The cap is stated in that field's
// description in schema/schema.graphql; TestMaxHostUsesMatchesTheSchema fails
// when a schema refresh changes it.
const maxHostUses = 200

func newCmdKeyList(f *cmdutil.Factory) *cobra.Command {
	var scopes bool
	var hostUses int
	cmd := &cobra.Command{
		Use:     "list <app-ref> [--scopes [--host-uses <n>]]",
		Aliases: []string{"ls"},
		Short:   "List an App's active key metadata",
		Long: `List the active keys of an App: which keys can still sign in as it? An App key
is a credential a program uses to act as the App. Give the App as an ID,
hrn:app:<root>:<slug>, or the <root>:<slug> short form. Only whoever manages the
App may list its keys; the server refuses anyone else.

The table has the columns ID (what "amalit app key revoke" takes), PREVIEW (a
short preview of the key, so you can tell keys apart), LABEL, CREATED, LAST
USED and REVOKED. The key itself is never returned. Revoked keys are not
listed, so REVOKED is normally empty and this is the keys in use, not a
history. An empty value shows as - in text and null in --json; an empty list is
[] (text: "no active App keys returned"). Text cells have control and invisible
characters replaced by a space and are cut at 256 characters; --json keeps
every value as it is.

--scopes adds what each key may do beyond signing in as the App: its scopes,
with granted-at and granted-by, and for host:operate the id of the host it acts
as (a host is a machine that launches a team App's workers; see "amalit app key
scope --help" and "amalit team host --help"). A key with none shows [].
--host-uses <n> (with --scopes) also adds each key's newest n uses as a host
(host, every action and operation id, count, refusedCode, usedAt), a refused use
included. One GraphQL request is one use however many root fields it selects, so
a use lists every distinct action and every operation it named (comma-separated
in the text, first use first); --json carries them as actions and operationIds
(both [] when none) beside action and operationId, which stay the first of each.
An action the CLI does not know is shown as the server sent it. This needs
hadron-server 0.119.0 or later: an older one is refused (exit 1), never shown as
its first action alone. Text says
how many of the key's uses are shown, such as "host uses: 10 of 214 (more
remain)"; --json adds hostUsesTotal and hostUsesHasMore beside hostUses. The
server serves at most 200 per key: a larger n is served as 200, with a note on
stderr.

The command reads every page of keys by the server's cursor, so a key present
throughout the read is neither skipped nor listed twice. A key created while it
runs may be missing, since the list is newest first and the key can sort before
the pages already read. The count may move between pages. A page that fails, a cursor that does not
advance or a page the server contradicts makes the whole command fail, so you never get
a partial inventory. It sends no offset and needs hadron-server 0.94.0 or
later (the cursor), whatever flags you give; an older one is refused, never read
by offset. --host-uses is covered by that same floor.`,
		Example: `  amalit app key list hrn:app:acme.com:support
  amalit app key list acme.com:support --json
  amalit app key list acme.com:ops --scopes --host-uses 10`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			instr, err := credentialInstruction(cmd, f)
			if err != nil {
				return err
			}
			ref, err := requiredReadAppRef(args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("host-uses") {
				if !scopes {
					return exitcode.Newf(exitcode.Usage, "--host-uses needs --scopes")
				}
				if hostUses < 1 {
					return exitcode.Newf(exitcode.Usage, "--host-uses must be at least 1")
				}
			}
			client, err := credentialClient(cmd, f, instr)
			if err != nil {
				return err
			}
			if scopes {
				return listKeysDetail(cmd, f, client, ref, instr, cmd.Flags().Changed("host-uses"), hostUses)
			}
			rows, err := keysMetadata(cmd.Context(), client, ref, instr)
			if err != nil {
				if instr == nil {
					return api.MapError(err)
				}
				return api.MapErrorKeepingCode(err)
			}
			dto := []appKeyMetadataDTO{}
			for _, k := range rows {
				if k == nil {
					return exitcode.Newf(exitcode.Error, "the server returned an invalid App-key metadata row")
				}
				dto = append(dto, appKeyMetadataDTO{ID: k.Id, KeyPreview: k.KeyPreview, Label: k.Label, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt})
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if len(dto) == 0 {
					_, err := fmt.Fprintln(w, "no active App keys returned")
					return err
				}
				table := output.NewTable(w, "ID", "PREVIEW", "LABEL", "CREATED", "LAST USED", "REVOKED")
				for _, k := range dto {
					table.Row(output.SafeCell(k.ID), output.SafeCell(k.KeyPreview), output.SafeCell(optionalReadText(k.Label)),
						output.SafeCell(k.CreatedAt), output.SafeCell(optionalReadText(k.LastUsedAt)), output.SafeCell(optionalReadText(k.RevokedAt)))
				}
				return table.Flush()
			})
		},
	}
	cmd.Flags().BoolVar(&scopes, "scopes", false, "also show the scopes each key holds")
	cmd.Flags().IntVar(&hostUses, "host-uses", 0, "with --scopes: also show each key's newest <n> host uses (the server serves at most 200)")
	addCredentialInstruction(cmd)
	return cmd
}

// listKeysDetail is `list --scopes [--host-uses n]`: paged App-key reads whose
// selection carries scopes, and host uses only when asked for.
func listKeysDetail(cmd *cobra.Command, f *cmdutil.Factory, client graphql.Client, ref string, instr *gen.ActInstructionInput, withUses bool, usesLimit int) error {
	dto := []appKeyDetailDTO{}
	newRow := func(m appKeyMetadataDTO, sc []*scopeRow) appKeyDetailDTO {
		row := appKeyDetailDTO{appKeyMetadataDTO: m, Scopes: []appKeyScopeDTO{}}
		for _, s := range sc {
			if s != nil {
				row.Scopes = append(row.Scopes, appKeyScopeDTO{Scope: s.Scope, HostID: s.HostId, GrantedAt: s.GrantedAt, GrantedBy: s.GrantedBy})
			}
		}
		return row
	}
	if withUses {
		rows, err := keysHostUses(cmd.Context(), client, ref, usesLimit, instr)
		if err != nil {
			// No fallback to the unpaged hostUses: it cannot say whether the list
			// is whole.
			if api.IsFrameworkValidationOnlyFor(err, "actions", "operationIds") {
				return api.WithServerCode(exitcode.Newf(exitcode.Error, "this hadron-server is too old to list every action and operation of a host use (no HostKeyUse.actions or operationIds; needs hadron-server 0.119.0 or later): leave --host-uses out, or upgrade the server"), err)
			}
			if api.IsFrameworkValidationOnlyFor(err, "hostUsesPage") {
				return api.WithServerCode(exitcode.Newf(exitcode.Error, "this hadron-server is too old for --host-uses (no AppKey.hostUsesPage field; needs server 2026-11-24 or later): leave --host-uses out, or upgrade the server"), err)
			}
			return api.WithServerCode(api.MapError(err), err)
		}
		for _, k := range rows {
			if k == nil || k.HostUsesPage == nil {
				return exitcode.Newf(exitcode.Error, "the server returned an invalid App-key row")
			}
			uses := []appKeyUseDTO{}
			for _, u := range k.HostUsesPage.Items {
				if u != nil {
					uses = append(uses, appKeyUseDTO{HostID: u.HostId, Action: u.Action, Actions: nonNilStrings(u.Actions), Count: u.Count,
						OperationID: u.OperationId, OperationIDs: nonNilStrings(u.OperationIds), RefusedCode: u.RefusedCode, UsedAt: u.UsedAt})
				}
			}
			sc := make([]*scopeRow, 0, len(k.Scopes))
			for _, s := range k.Scopes {
				if s != nil {
					sc = append(sc, &scopeRow{Scope: s.Scope, HostId: s.HostId, GrantedAt: s.GrantedAt, GrantedBy: s.GrantedBy})
				}
			}
			row := newRow(appKeyMetadataDTO{ID: k.Id, KeyPreview: k.KeyPreview, Label: k.Label, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt}, sc)
			row.HostUses, row.HostUsesTotal, row.HostUsesHasMore = &uses, &k.HostUsesPage.Total, &k.HostUsesPage.HasMore
			dto = append(dto, row)
		}
	} else {
		rows, err := keysScopes(cmd.Context(), client, ref, instr)
		if err != nil {
			return api.WithServerCode(api.MapError(err), err)
		}
		for _, k := range rows {
			if k == nil {
				return exitcode.Newf(exitcode.Error, "the server returned an invalid App-key row")
			}
			sc := make([]*scopeRow, 0, len(k.Scopes))
			for _, s := range k.Scopes {
				if s != nil {
					sc = append(sc, &scopeRow{Scope: s.Scope, HostId: s.HostId, GrantedAt: s.GrantedAt, GrantedBy: s.GrantedBy})
				}
			}
			dto = append(dto, newRow(appKeyMetadataDTO{ID: k.Id, KeyPreview: k.KeyPreview, Label: k.Label, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt}, sc))
		}
	}
	if withUses && usesLimit > maxHostUses {
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: the server serves at most %d host uses per key, so --host-uses %d is served as %d\n", maxHostUses, usesLimit, maxHostUses)
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		if len(dto) == 0 {
			_, err := fmt.Fprintln(w, "no active App keys returned")
			return err
		}
		for i, k := range dto {
			if i > 0 {
				if _, err := fmt.Fprintln(w); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintf(w, "%s  %s  label %s  created %s  last used %s\n", output.SafeCell(k.ID), output.SafeCell(k.KeyPreview),
				output.SafeCell(optionalReadText(k.Label)), output.SafeCell(k.CreatedAt), output.SafeCell(optionalReadText(k.LastUsedAt))); err != nil {
				return err
			}
			if err := renderKeyScopes(w, appKeyScopesDTO{Scopes: k.Scopes}); err != nil {
				return err
			}
			if k.HostUses != nil {
				if err := renderHostUsesCount(w, len(*k.HostUses), *k.HostUsesTotal, *k.HostUsesHasMore); err != nil {
					return err
				}
				if len(*k.HostUses) == 0 {
					continue
				}
				t := output.NewTable(w, "HOST", "ACTIONS", "OPERATIONS", "COUNT", "REFUSED", "USED")
				for _, u := range *k.HostUses {
					count := "-"
					if u.Count != nil {
						count = fmt.Sprint(*u.Count)
					}
					t.Row(output.SafeCell(u.HostID), output.SafeCell(joinUseValues(u.Actions, u.Action)), output.SafeCell(joinUseValues(u.OperationIDs, optionalReadText(u.OperationID))),
						count, output.SafeCell(optionalReadText(u.RefusedCode)), output.SafeCell(u.UsedAt))
				}
				if err := t.Flush(); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// renderHostUsesCount says how many of a key's host uses are shown, and whether
// more remain. "none" needs the server's own word that there are none. Counts
// that contradict each other (such as "0 of 0 (more remain)", or fewer shown
// than the total with nothing remaining) are printed as the server sent them,
// on purpose: do not correct them here.
func renderHostUsesCount(w io.Writer, shown, total int, more bool) error {
	if shown == 0 && total == 0 && !more {
		_, err := fmt.Fprintln(w, "host uses: none")
		return err
	}
	suffix := ""
	if more {
		suffix = " (more remain)"
	}
	_, err := fmt.Fprintf(w, "host uses: %d of %d%s\n", shown, total, suffix)
	return err
}

// scopeRow is one scope of a key, copied out of whichever generated type the
// selection produced so the two --scopes operations share one rendering.
type scopeRow struct {
	Scope     string
	HostId    *string
	GrantedAt string
	GrantedBy string
}

func optionalReadText(value *string) string {
	if value == nil {
		return "-"
	}
	return *value
}

// nonNilStrings is the server's list, or [] when the answer carries none, so --json never prints null.
func nonNilStrings(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// joinUseValues is every value of a use's list, comma-separated; the first value alone (the singular field) when the
// list came back empty, which a server that follows hadron-server#6234 does not do for an action.
func joinUseValues(list []string, first string) string {
	if len(list) == 0 {
		return first
	}
	return strings.Join(list, ", ")
}
