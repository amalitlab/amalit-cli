// Package lists reads the top-level lists that have page siblings (amalit-server#9357, cor:api:120:04, cli#4632).
//
// Each function keeps the signature and the answer type of the generated operation it replaces, so a command moves to
// the page by changing the package it calls: the rows come back as the old operation's rows, every one of them, and
// `--json` cannot tell the difference. The page field is read to hasMore false (api.ListPaged); only an older server,
// which answers the exact "Cannot query field" rejection for the page field, is read through the old field.
package lists

import (
	"context"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// errNoPage is a page field the server answered with nothing: the answer is malformed, and an empty list must not be
// shown for it (the field is not nullable).
func errNoPage(field string) error {
	return exitcode.Newf(exitcode.Error, "server returned no %s answer; the answer is malformed, not empty", field)
}

// AgentTeamHosts is gen.AgentTeamHosts read through agentTeamHostsPage.
func AgentTeamHosts(ctx context.Context, client graphql.Client, appRef string) (*gen.AgentTeamHostsResponse, error) {
	rows, err := api.ListPagedUpTo("agentTeamHostsPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.AgentTeamHostsPage(ctx, client, appRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.AgentTeamHostsPage == nil {
				return nil, false, errNoPage("agentTeamHostsPage")
			}
			return r.AgentTeamHostsPage.Items, r.AgentTeamHostsPage.HasMore, nil
		},
		func() ([]*gen.AgentTeamHostsAgentTeamHostsAgentTeamHost, error) {
			r, err := gen.AgentTeamHosts(ctx, client, appRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.AgentTeamHosts, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.AgentTeamHostsResponse{AgentTeamHosts: rows}, nil
}

// AgentTaskTree is gen.AgentTaskTree read through agentTaskTreePage.
func AgentTaskTree(ctx context.Context, client graphql.Client, root string) (*gen.AgentTaskTreeResponse, error) {
	rows, err := api.ListPagedUpTo("agentTaskTreePage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.AgentTaskTreePage(ctx, client, root, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.AgentTaskTreePage == nil {
				return nil, false, nil
			}
			return r.AgentTaskTreePage.Items, r.AgentTaskTreePage.HasMore, nil
		},
		func() ([]*gen.AgentTaskTreeAgentTaskTreeAgentTask, error) {
			r, err := gen.AgentTaskTree(ctx, client, root)
			if err != nil || r == nil {
				return nil, err
			}
			return r.AgentTaskTree, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.AgentTaskTreeResponse{AgentTaskTree: rows}, nil
}

// AgentTaskIndexList is gen.AgentTaskIndexList read through agentTaskListPage.
func AgentTaskIndexList(ctx context.Context, client graphql.Client, ref string) (*gen.AgentTaskIndexListResponse, error) {
	rows, err := api.ListPagedUpTo("agentTaskListPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.AgentTaskIndexListPage(ctx, client, ref, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.AgentTaskListPage == nil {
				return nil, false, errNoPage("agentTaskListPage")
			}
			return r.AgentTaskListPage.Items, r.AgentTaskListPage.HasMore, nil
		},
		func() ([]*gen.AgentTaskIndexListAgentTaskListAgentListedTask, error) {
			r, err := gen.AgentTaskIndexList(ctx, client, ref)
			if err != nil || r == nil {
				return nil, err
			}
			return r.AgentTaskList, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.AgentTaskIndexListResponse{AgentTaskList: rows}, nil
}

// AgentProcessIndexList is gen.AgentProcessIndexList read through agentProcessListPage.
func AgentProcessIndexList(ctx context.Context, client graphql.Client, ref string) (*gen.AgentProcessIndexListResponse, error) {
	rows, err := api.ListPagedUpTo("agentProcessListPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.AgentProcessIndexListPage(ctx, client, ref, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.AgentProcessListPage == nil {
				return nil, false, errNoPage("agentProcessListPage")
			}
			return r.AgentProcessListPage.Items, r.AgentProcessListPage.HasMore, nil
		},
		func() ([]*gen.AgentProcessIndexListAgentProcessListAgentListedProcess, error) {
			r, err := gen.AgentProcessIndexList(ctx, client, ref)
			if err != nil || r == nil {
				return nil, err
			}
			return r.AgentProcessList, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.AgentProcessIndexListResponse{AgentProcessList: rows}, nil
}

// RouterRegister is gen.RouterRegister read through attendeeRegisterPage.
func RouterRegister(ctx context.Context, client graphql.Client, workerRef string, appRef string) (*gen.RouterRegisterResponse, error) {
	rows, err := api.ListPagedUpTo("attendeeRegisterPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.RouterRegisterPage(ctx, client, workerRef, appRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.AttendeeRegisterPage == nil {
				return nil, false, errNoPage("attendeeRegisterPage")
			}
			return r.AttendeeRegisterPage.Items, r.AttendeeRegisterPage.HasMore, nil
		},
		func() ([]*gen.RouterRegisterAttendeeRegisterRegisterViewRow, error) {
			r, err := gen.RouterRegister(ctx, client, workerRef, appRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.AttendeeRegister, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.RouterRegisterResponse{AttendeeRegister: rows}, nil
}

// TeamAttendeeRegister is gen.TeamAttendeeRegister read through attendeeRegisterPage.
func TeamAttendeeRegister(ctx context.Context, client graphql.Client, appRef string, agentRef *string, workerRef *string) (*gen.TeamAttendeeRegisterResponse, error) {
	rows, err := api.ListPagedUpTo("attendeeRegisterPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.TeamAttendeeRegisterPage(ctx, client, appRef, agentRef, workerRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.AttendeeRegisterPage == nil {
				return nil, false, errNoPage("attendeeRegisterPage")
			}
			return r.AttendeeRegisterPage.Items, r.AttendeeRegisterPage.HasMore, nil
		},
		func() ([]*gen.TeamAttendeeRegisterAttendeeRegisterRegisterViewRow, error) {
			r, err := gen.TeamAttendeeRegister(ctx, client, appRef, agentRef, workerRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.AttendeeRegister, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.TeamAttendeeRegisterResponse{AttendeeRegister: rows}, nil
}

// EffectiveModelGroups is gen.EffectiveModelGroups read through effectiveModelGroupsPage.
func EffectiveModelGroups(ctx context.Context, client graphql.Client, appRef string) (*gen.EffectiveModelGroupsResponse, error) {
	rows, err := api.ListPagedUpTo("effectiveModelGroupsPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.EffectiveModelGroupsPage(ctx, client, appRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.EffectiveModelGroupsPage == nil {
				return nil, false, errNoPage("effectiveModelGroupsPage")
			}
			return r.EffectiveModelGroupsPage.Items, r.EffectiveModelGroupsPage.HasMore, nil
		},
		func() ([]*gen.EffectiveModelGroupsEffectiveModelGroupsEffectiveModelGroup, error) {
			r, err := gen.EffectiveModelGroups(ctx, client, appRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.EffectiveModelGroups, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.EffectiveModelGroupsResponse{EffectiveModelGroups: rows}, nil
}

// AgentModelGroups is gen.AgentModelGroups read through agentModelGroupsPage.
func AgentModelGroups(ctx context.Context, client graphql.Client, agentRef string) (*gen.AgentModelGroupsResponse, error) {
	rows, err := api.ListPagedUpTo("agentModelGroupsPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.AgentModelGroupsPage(ctx, client, agentRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.AgentModelGroupsPage == nil {
				return nil, false, errNoPage("agentModelGroupsPage")
			}
			return r.AgentModelGroupsPage.Items, r.AgentModelGroupsPage.HasMore, nil
		},
		func() ([]*gen.AgentModelGroupsAgentModelGroupsModelGroup, error) {
			r, err := gen.AgentModelGroups(ctx, client, agentRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.AgentModelGroups, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.AgentModelGroupsResponse{AgentModelGroups: rows}, nil
}

// AgentTickerSubscriptions is gen.AgentTickerSubscriptions read through agentTickerSubscriptionsPage.
func AgentTickerSubscriptions(ctx context.Context, client graphql.Client, agentRef string) (*gen.AgentTickerSubscriptionsResponse, error) {
	rows, err := api.ListPagedUpTo("agentTickerSubscriptionsPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.AgentTickerSubscriptionsPage(ctx, client, agentRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.AgentTickerSubscriptionsPage == nil {
				return nil, false, errNoPage("agentTickerSubscriptionsPage")
			}
			return r.AgentTickerSubscriptionsPage.Items, r.AgentTickerSubscriptionsPage.HasMore, nil
		},
		func() ([]*gen.AgentTickerSubscriptionsAgentTickerSubscriptionsAgentTickerSubscription, error) {
			r, err := gen.AgentTickerSubscriptions(ctx, client, agentRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.AgentTickerSubscriptions, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.AgentTickerSubscriptionsResponse{AgentTickerSubscriptions: rows}, nil
}

// QuestionLogs is gen.QuestionLogs read through questionLogsPage.
func QuestionLogs(ctx context.Context, client graphql.Client, appRef *string, memoryRef *string) (*gen.QuestionLogsResponse, error) {
	rows, err := api.ListPagedUpTo("questionLogsPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.QuestionLogsPage(ctx, client, appRef, memoryRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.QuestionLogsPage == nil {
				return nil, false, errNoPage("questionLogsPage")
			}
			return r.QuestionLogsPage.Items, r.QuestionLogsPage.HasMore, nil
		},
		func() ([]*gen.QuestionLogsQuestionLogsQuestionLog, error) {
			r, err := gen.QuestionLogs(ctx, client, appRef, memoryRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.QuestionLogs, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.QuestionLogsResponse{QuestionLogs: rows}, nil
}

// MemoryUsageSummary is gen.MemoryUsageSummary read through memoryUsageSummaryPage.
func MemoryUsageSummary(ctx context.Context, client graphql.Client, memoryRef string) (*gen.MemoryUsageSummaryResponse, error) {
	rows, err := api.ListPagedUpTo("memoryUsageSummaryPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.MemoryUsageSummaryPage(ctx, client, memoryRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.MemoryUsageSummaryPage == nil {
				return nil, false, errNoPage("memoryUsageSummaryPage")
			}
			return r.MemoryUsageSummaryPage.Items, r.MemoryUsageSummaryPage.HasMore, nil
		},
		func() ([]*gen.MemoryUsageSummaryMemoryUsageSummaryUsageSummaryEntry, error) {
			r, err := gen.MemoryUsageSummary(ctx, client, memoryRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.MemoryUsageSummary, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.MemoryUsageSummaryResponse{MemoryUsageSummary: rows}, nil
}

// SecretChangeRequests is gen.SecretChangeRequests read through secretChangeRequestsPage.
func SecretChangeRequests(ctx context.Context, client graphql.Client) (*gen.SecretChangeRequestsResponse, error) {
	rows, err := api.ListPagedUpTo("secretChangeRequestsPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.SecretChangeRequestsPage(ctx, client, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.SecretChangeRequestsPage == nil {
				return nil, false, errNoPage("secretChangeRequestsPage")
			}
			return r.SecretChangeRequestsPage.Items, r.SecretChangeRequestsPage.HasMore, nil
		},
		func() ([]*gen.SecretChangeRequestsSecretChangeRequestsSecretChangeRequest, error) {
			r, err := gen.SecretChangeRequests(ctx, client)
			if err != nil || r == nil {
				return nil, err
			}
			return r.SecretChangeRequests, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.SecretChangeRequestsResponse{SecretChangeRequests: rows}, nil
}

// MyPasskeys is gen.MyPasskeys read through myPasskeysPage.
func MyPasskeys(ctx context.Context, client graphql.Client) (*gen.MyPasskeysResponse, error) {
	rows, err := api.ListPagedUpTo("myPasskeysPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.MyPasskeysPage(ctx, client, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.MyPasskeysPage == nil {
				return nil, false, errNoPage("myPasskeysPage")
			}
			return r.MyPasskeysPage.Items, r.MyPasskeysPage.HasMore, nil
		},
		func() ([]*gen.MyPasskeysMyPasskeysPasskeyCredential, error) {
			r, err := gen.MyPasskeys(ctx, client)
			if err != nil || r == nil {
				return nil, err
			}
			return r.MyPasskeys, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.MyPasskeysResponse{MyPasskeys: rows}, nil
}

// ChatAiConfigChoices is gen.ChatAiConfigChoices read through chatAiConfigChoicesPage.
func ChatAiConfigChoices(ctx context.Context, client graphql.Client, appRef string) (*gen.ChatAiConfigChoicesResponse, error) {
	rows, err := api.ListPagedUpTo("chatAiConfigChoicesPage", 0,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.ChatAiConfigChoicesPage(ctx, client, appRef, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.ChatAiConfigChoicesPage == nil {
				return nil, false, errNoPage("chatAiConfigChoicesPage")
			}
			return r.ChatAiConfigChoicesPage.Items, r.ChatAiConfigChoicesPage.HasMore, nil
		},
		func() ([]*gen.ChatAiConfigChoicesChatAiConfigChoicesChatAiConfigChoice, error) {
			r, err := gen.ChatAiConfigChoices(ctx, client, appRef)
			if err != nil || r == nil {
				return nil, err
			}
			return r.ChatAiConfigChoices, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.ChatAiConfigChoicesResponse{ChatAiConfigChoices: rows}, nil
}

// HostSweepRuns is gen.HostSweepRuns read through hostSweepRunsPage.
func HostSweepRuns(ctx context.Context, client graphql.Client, appRef string, hostId string, limit *int) (*gen.HostSweepRunsResponse, error) {
	max := 20
	if limit != nil {
		max = *limit
	}
	rows, err := api.ListPagedUpTo("hostSweepRunsPage", max,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.HostSweepRunsPage(ctx, client, appRef, hostId, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.HostSweepRunsPage == nil {
				return nil, false, errNoPage("hostSweepRunsPage")
			}
			return r.HostSweepRunsPage.Items, r.HostSweepRunsPage.HasMore, nil
		},
		func() ([]*gen.HostSweepRunsHostSweepRunsHostSweepRun, error) {
			r, err := gen.HostSweepRuns(ctx, client, appRef, hostId, limit)
			if err != nil || r == nil {
				return nil, err
			}
			return r.HostSweepRuns, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.HostSweepRunsResponse{HostSweepRuns: rows}, nil
}

// MyHostLaunchConsents is gen.MyHostLaunchConsents read through myHostLaunchConsentsPage.
func MyHostLaunchConsents(ctx context.Context, client graphql.Client, limit *int) (*gen.MyHostLaunchConsentsResponse, error) {
	max := 100
	if limit != nil {
		max = *limit
	}
	rows, err := api.ListPagedUpTo("myHostLaunchConsentsPage", max,
		func(limit, offset int) (any, bool, error) {
			r, err := gen.MyHostLaunchConsentsPage(ctx, client, &limit, &offset)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.MyHostLaunchConsentsPage == nil {
				return nil, false, errNoPage("myHostLaunchConsentsPage")
			}
			return r.MyHostLaunchConsentsPage.Items, r.MyHostLaunchConsentsPage.HasMore, nil
		},
		func() ([]*gen.MyHostLaunchConsentsMyHostLaunchConsentsHostLaunchConsent, error) {
			r, err := gen.MyHostLaunchConsents(ctx, client, limit)
			if err != nil || r == nil {
				return nil, err
			}
			return r.MyHostLaunchConsents, nil
		})
	if err != nil {
		return nil, err
	}
	return &gen.MyHostLaunchConsentsResponse{MyHostLaunchConsents: rows}, nil
}
