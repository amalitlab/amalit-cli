// Package approster holds the App-agents read — the AppAgent join
// (cor:dmo:050:03) that answers "which Agents are installed in this App?".
//
// Under the Worker model (#428, cor:agt:020:01) this is the INSTALL roster:
// the agents available to cast. The App's STAFF — its named workers — is
// `amalit team worker list`, which reads the Workers query. `amalit app agent
// list` is this read's command surface; the former second surface,
// `amalit team roster`, retired with the persona model (#407/#428).
//
// The DTO is an explicit struct, never a genqlient type, so regeneration
// cannot move it (it is the one DTO shared across command packages, and
// deliberately so).
package approster

import (
	"context"
	"fmt"
	"io"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/bootpreview"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// MemberDTO is the stable --json shape of one installed Agent. `personaRole`
// is the agent's persona DRESSING (null for an undressed agent — a Team
// Agent, or any agent in a non-team App); named identities are Workers and
// deliberately not part of this read.
type MemberDTO struct {
	bootpreview.Fields
	preview        *bootpreview.Preview
	ID             string  `json:"id"`
	URN            string  `json:"urn"`
	AgentName      string  `json:"agentName"`
	PersonaRole    *string `json:"personaRole"`
	Description    *string `json:"description"`
	OrganizationID *string `json:"organizationId"`
	CreatedAt      string  `json:"createdAt"`
	// The install's boot-prompt pointer (cli#916 C2, AppAgent.bootPromptRef),
	// joined by agent id. NOT omitempty: both null means unset, withheld, or
	// no readable join row for this Agent.
	BootPromptRef           *string `json:"bootPromptRef"`
	BootPromptTargetDeleted *bool   `json:"bootPromptTargetDeleted"`
	// Explicit nulls preserve the server's whole-App visibility decision.
	InstallMethod *string      `json:"installMethod"`
	Importer      *ImporterDTO `json:"importer"`
	// cli#4542: true for the row whose id equals App.mainAgent.id and false for every other listed row; left out when the
	// server has no App.mainAgent to ask. Never inferred from the first or oldest install.
	IsMainAgent *bool `json:"isMainAgent,omitempty"`
}

// ImporterDTO identifies the installed Agent supplying a derived installation.
type ImporterDTO struct {
	ID   string `json:"id"`
	URN  string `json:"urn"`
	Name string `json:"name"`
}

// Result is one App plus its installed agents.
type Result struct {
	AppName string
	AppURN  string
	Members []MemberDTO
	// Withheld is independent of the known installation count.
	Withheld  bool
	Installed *int
	Hidden    int
	// Main is the App's main Agent as read (cli#4542); see ApplyMain.
	Main Main
}

// Fetch reads the AppAgent join for one App. No paging: App.agents is the
// 023-app-shape convenience over App.appAgents, and an App's installed set is
// small and bounded — unlike agents().
func Fetch(ctx context.Context, client graphql.Client, appRef string) (*Result, error) {
	resp, err := gen.AppAgentRoster(ctx, client, appRef)
	if err != nil {
		return nil, api.MapError(err)
	}
	if resp.App == nil {
		return nil, exitcode.Newf(exitcode.NotFound, "App %q not found", appRef)
	}
	return rosterDTO(&resp.App.AppAgentRosterData), nil
}

// FetchInstallations adds provenance only for the App listing. The role-warning
// consumer of Fetch keeps its original operation and provider requirements.
func FetchInstallations(ctx context.Context, client graphql.Client, appRef string) (*Result, error) {
	resp, err := gen.AppAgentInstallationRoster(ctx, client, appRef)
	if err != nil {
		return nil, api.MapError(err)
	}
	if resp.App == nil {
		return nil, exitcode.Newf(exitcode.NotFound, "App %q not found", appRef)
	}
	result := rosterDTO(&resp.App.AppAgentRosterData)
	type provenance struct {
		method   *string
		importer *ImporterDTO
	}
	byID := map[string]provenance{}
	for _, row := range resp.App.AppAgents {
		if row == nil || row.Agent == nil {
			continue
		}
		var p provenance
		if row.InstallMethod != nil {
			method := string(*row.InstallMethod)
			p.method = &method
		}
		if row.Importer != nil {
			p.importer = &ImporterDTO{ID: row.Importer.Id, URN: row.Importer.Urn, Name: row.Importer.Name}
		}
		byID[row.Agent.Id] = p
	}
	for i := range result.Members {
		p := byID[result.Members[i].ID]
		result.Members[i].InstallMethod, result.Members[i].Importer = p.method, p.importer
	}
	return result, nil
}

// effectiveRow is one installation row of the listing's own read, whichever of its two documents answered.
type effectiveRow struct {
	agentID       string
	installMethod *string
	importer      *ImporterDTO
	serve         *gen.BootPromptPreviewFields
}

// FetchEffective opts only the listing into next-bind projection and the App's main Agent (cli#4542), in one request.
// A server before App.mainAgent refuses that whole document, naming only the field: the listing then sends the same
// document without it (AppAgentEffectiveRosterBase) and knows no main Agent. A server before the preview too names both
// fields and the legacy operation is issued, at most once, only for the exact initial missing-field validation refusal.
func FetchEffective(ctx context.Context, client graphql.Client, appRef string) (*Result, error) {
	guard := &bootpreview.ValidationRead{Client: client}
	resp, err := gen.AppAgentEffectiveRoster(ctx, guard, appRef)
	if err != nil {
		fields, ok := guard.MissingFields(err, "AppAgentEffectiveRoster")
		switch {
		case ok && fields["bootPromptServe"]:
			return FetchInstallations(ctx, client, appRef)
		case ok && fields["mainAgent"]:
			return fetchEffectiveBase(ctx, client, appRef)
		}
		return nil, api.MapError(err)
	}
	if resp == nil || resp.App == nil {
		return nil, exitcode.Newf(exitcode.NotFound, "App %q not found", appRef)
	}
	rows := make([]effectiveRow, 0, len(resp.App.AppAgents))
	for _, row := range resp.App.AppAgents {
		if row != nil && row.Agent != nil {
			rows = append(rows, effectiveRow{row.Agent.Id, installMethodOf(row.InstallMethod), importerOfMain(row.Importer), row.BootPromptServe})
		}
	}
	result := effectiveResult(&resp.App.AppAgentRosterData, rows)
	// A server that has App.mainAgent answers the key, null or not; a fixture or server without it leaves it out.
	if guard.AppHasField("mainAgent") {
		m := Main{Known: true}
		if a := resp.App.MainAgent; a != nil {
			m.Agent = &MainAgent{ID: a.Id, URN: a.Urn, Name: a.Name}
		}
		result.ApplyMain(m)
	}
	return result, nil
}

// fetchEffectiveBase is the listing before App.mainAgent: the preview, no main Agent.
func fetchEffectiveBase(ctx context.Context, client graphql.Client, appRef string) (*Result, error) {
	guard := &bootpreview.ValidationRead{Client: client}
	resp, err := gen.AppAgentEffectiveRosterBase(ctx, guard, appRef)
	if err != nil {
		if guard.MissingField(err, "AppAgentEffectiveRosterBase", "AppAgent") {
			return FetchInstallations(ctx, client, appRef)
		}
		return nil, api.MapError(err)
	}
	if resp == nil || resp.App == nil {
		return nil, exitcode.Newf(exitcode.NotFound, "App %q not found", appRef)
	}
	rows := make([]effectiveRow, 0, len(resp.App.AppAgents))
	for _, row := range resp.App.AppAgents {
		if row != nil && row.Agent != nil {
			rows = append(rows, effectiveRow{row.Agent.Id, installMethodOf(row.InstallMethod), importerOfBase(row.Importer), row.BootPromptServe})
		}
	}
	return effectiveResult(&resp.App.AppAgentRosterData, rows), nil
}

// effectiveResult joins the listing's installation rows onto the roster by Agent id.
func effectiveResult(app *gen.AppAgentRosterData, rows []effectiveRow) *Result {
	result := rosterDTO(app)
	byID := map[string]effectiveRow{}
	for _, row := range rows {
		byID[row.agentID] = row
	}
	for i := range result.Members {
		m := &result.Members[i]
		var outcome *gen.BootPromptPreviewFields
		if row, ok := byID[m.ID]; ok {
			m.InstallMethod = row.installMethod
			m.Importer = row.importer
			outcome = row.serve
		}
		preview := bootpreview.Project(outcome, "APP_AGENT", m.BootPromptRef)
		m.Fields = preview.Fields
		m.preview = &preview
	}
	return result
}

func importerOfMain(i *gen.AppAgentEffectiveRosterAppAppAgentsAppAgentImporterAgent) *ImporterDTO {
	if i == nil {
		return nil
	}
	return &ImporterDTO{ID: i.Id, URN: i.Urn, Name: i.Name}
}

func importerOfBase(i *gen.AppAgentEffectiveRosterBaseAppAppAgentsAppAgentImporterAgent) *ImporterDTO {
	if i == nil {
		return nil
	}
	return &ImporterDTO{ID: i.Id, URN: i.Urn, Name: i.Name}
}

func installMethodOf(m *gen.InstallMethod) *string {
	if m == nil {
		return nil
	}
	v := string(*m)
	return &v
}

// Complete reports whether counts grounded in this roster may drive warnings.
func (r *Result) Complete() bool { return !r.Withheld && r.Hidden == 0 }

func rosterDTO(app *gen.AppAgentRosterData) *Result {
	result := &Result{AppName: app.Name, AppURN: app.Urn, Withheld: app.Agents == nil || app.AppAgents == nil}
	if app.AppAgents != nil {
		n := len(app.AppAgents)
		result.Installed = &n
		for _, row := range app.AppAgents {
			if row == nil || row.Agent == nil {
				result.Hidden++
			}
		}
	}
	if result.Withheld {
		return result
	}

	type pointer struct {
		ref     *string
		deleted *bool
	}
	pointers := map[string]pointer{}
	for _, aa := range app.AppAgents {
		if aa == nil || aa.Agent == nil {
			continue
		}
		pointers[aa.Agent.Id] = pointer{aa.BootPromptRef, aa.BootPromptTargetDeleted}
	}
	members := []MemberDTO{}
	for _, a := range app.Agents {
		if a == nil {
			continue
		}
		members = append(members, MemberDTO{
			ID: a.Id, URN: a.Urn, AgentName: a.Name,
			PersonaRole: a.PersonaRole,
			Description: a.Description, OrganizationID: a.OrganizationId,
			CreatedAt:               a.CreatedAt,
			BootPromptRef:           pointers[a.Id].ref,
			BootPromptTargetDeleted: pointers[a.Id].deleted,
		})
	}
	result.Members = members
	return result
}

// Render writes the human table. The ROLE column stays even for an App with
// no dressed agents: a blank column is the honest answer for a plain
// single-agent App.
func Render(w io.Writer, r *Result) error {
	label := fmt.Sprintf("%d readable agents", len(r.Members))
	if r.Withheld {
		label = "roster withheld (not visible to you)"
	}
	if r.Installed != nil && (r.Hidden > 0 || r.Withheld) {
		label = fmt.Sprintf("%d installed (%d not visible to you)", *r.Installed, r.Hidden)
		if r.Withheld {
			label += "; roster withheld (not visible to you)"
		}
	}
	if _, err := fmt.Fprintf(w, "%s (%s) — %s\n", output.SafeCell(r.AppName), output.SafeCell(r.AppURN), label); err != nil {
		return err
	}
	if line := r.mainLine(); line != "" {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	if r.Withheld {
		return nil
	}
	header := "BOOT PROMPT"
	for _, m := range r.Members {
		if m.preview != nil {
			header = "BOOT PROMPT (NEXT BIND)"
			break
		}
	}
	columns := []string{"AGENT", "ROLE", "AGENT URN", "ID", header, "INSTALL", "IMPORTER"}
	if r.Main.Known {
		columns = append(columns, "MAIN") // only when the server reports a main Agent: an older one's table is unchanged
	}
	t := output.NewTable(w, columns...)
	for _, m := range r.Members {
		label := cmdutil.BootPromptLabel(m.BootPromptRef, m.BootPromptTargetDeleted)
		if m.preview != nil {
			label = m.preview.Label()
			if m.BootPromptTargetDeleted != nil && *m.BootPromptTargetDeleted {
				label += "; own pointer: " + cmdutil.BootPromptLabel(m.BootPromptRef, m.BootPromptTargetDeleted)
			}
		}
		cells := []string{output.SafeCell(m.AgentName), output.SafeCell(dash(m.PersonaRole)), output.SafeCell(m.URN), output.SafeCell(m.ID), output.SafeCell(label), output.SafeCell(installLabel(m.InstallMethod)), output.SafeCell(importerLabel(m.Importer, m.InstallMethod))}
		if r.Main.Known {
			cells = append(cells, mainCell(m.IsMainAgent))
		}
		t.Row(cells...)
	}
	return t.Flush()
}

func dash(s *string) string {
	if s == nil || *s == "" {
		return "—"
	}
	return *s
}

func installLabel(method *string) string {
	if method == nil {
		return "?"
	}
	switch *method {
	case "ROW":
		return "installed"
	case "DERIVED":
		return "derived"
	default:
		return *method
	}
}

func importerLabel(importer *ImporterDTO, method *string) string {
	if method == nil {
		return "?"
	}
	if importer == nil {
		return "—"
	}
	return importer.Name + " (" + importer.URN + ")"
}

// MainAgent is App.mainAgent: the Agent the caller may read that the App names as its main one.
type MainAgent struct {
	ID   string
	URN  string
	Name string
}

// Main is one read of App.mainAgent. Known is false when the server predates the field; Agent is nil when the App has
// no main Agent or the caller may not read it (the server does not say which).
type Main struct {
	Known bool
	Agent *MainAgent
}

// FetchMain reads App.mainAgent in a query of its own (cli#4542), so a server without the field still answers the
// command that asks: that refusal alone reads as "unknown"; any other failure is the command's failure.
func FetchMain(ctx context.Context, client graphql.Client, appRef string) (Main, error) {
	resp, err := gen.GetAppMainAgent(ctx, client, appRef)
	if err != nil {
		if api.IsFrameworkValidationOnlyFor(err, "mainAgent") {
			return Main{}, nil
		}
		return Main{}, api.MapError(err)
	}
	if resp == nil || resp.App == nil {
		return Main{}, nil
	}
	m := Main{Known: true}
	if a := resp.App.MainAgent; a != nil {
		m.Agent = &MainAgent{ID: a.Id, URN: a.Urn, Name: a.Name}
	}
	return m, nil
}

// ApplyMain records the main Agent on the roster: a row is marked only when its id equals the main Agent's id, so a
// main Agent that is not a listed row marks nothing (cli#4542). With no known main Agent every marker stays null.
func (r *Result) ApplyMain(m Main) {
	r.Main = m
	for i := range r.Members {
		if !m.Known {
			r.Members[i].IsMainAgent = nil
			continue
		}
		is := m.Agent != nil && m.Agent.ID == r.Members[i].ID
		r.Members[i].IsMainAgent = &is
	}
}

// mainLine is the one line saying which Agent is the App's main one. A null is "none" only for a roster the caller sees
// whole: a main Agent always has an installation of its own, behind the same read gate, so with every install readable
// a null means there is none. Otherwise the server's null may be a withheld Agent, and the line says both.
func (r *Result) mainLine() string {
	switch {
	case !r.Main.Known:
		return ""
	case r.Main.Agent != nil:
		return fmt.Sprintf("main agent: %s (%s)", output.SafeCell(r.Main.Agent.Name), output.SafeCell(r.Main.Agent.URN))
	case r.Complete():
		return "main agent: none"
	default:
		return "main agent: none, or not visible to you"
	}
}

func mainCell(is *bool) string {
	if is != nil && *is {
		return "main"
	}
	return ""
}
