package team

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/hostcred"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// cli#4631: the host record's resetWorktreeOnStart is read in its own query, and every way of not having
// a true answer (an error such as an older server's schema skew, no row, null, false) is OFF.
func TestResetSettingFromIsOnOnlyForATrueAnswer4631(t *testing.T) {
	yes, no := true, false
	row := func(v *bool) *gen.HostResetSettingResponse {
		return &gen.HostResetSettingResponse{AgentTeamHost: &gen.HostResetSettingAgentTeamHost{ResetWorktreeOnStart: v}}
	}
	for name, tc := range map[string]struct {
		resp *gen.HostResetSettingResponse
		err  error
		want bool
	}{
		"true":         {row(&yes), nil, true},
		"false":        {row(&no), nil, false},
		"null":         {row(nil), nil, false},
		"no host row":  {&gen.HostResetSettingResponse{}, nil, false},
		"nil response": {nil, nil, false},
		"older server": {row(&yes), errors.New("Cannot query field \"resetWorktreeOnStart\" on type \"AgentTeamHost\""), false},
	} {
		if got := resetSettingFrom(tc.resp, tc.err); (got != nil && *got) != tc.want {
			t.Errorf("%s: on = %v, want %v", name, got, tc.want)
		}
	}
}

// The line that connects the host record to the workers: the read answers true, the worker resets; every
// other answer, a failed read included, leaves it off and says so once.
func TestPlatformConfigWithResetConnectsTheHostRecordToTheWorkers4631(t *testing.T) {
	for name, tc := range map[string]struct {
		answer   string
		want     bool
		wantSaid bool
	}{
		"true":   {`{"data":{"agentTeamHost":{"resetWorktreeOnStart":true}}}`, true, false},
		"false":  {`{"data":{"agentTeamHost":{"resetWorktreeOnStart":false}}}`, false, false},
		"null":   {`{"data":{"agentTeamHost":{"resetWorktreeOnStart":null}}}`, false, false},
		"failed": {`{"errors":[{"message":"Cannot query field \"resetWorktreeOnStart\" on type \"AgentTeamHost\"."}]}`, false, true},
	} {
		srv, _ := fakeServer3237(t, func(op string, _ json.RawMessage) string {
			if op == "HostResetSetting" {
				return tc.answer
			}
			return ""
		})
		h := platformHost{entry: hostcred.Entry{HostID: "host-1", AppID: "app-1"}, client: graphql.NewClient(srv.URL, srv.Client())}
		resp := platformResponse3534(t, platformAnswer3237("app-1", "host-1", "SERVER"))
		var events []hostpoller.Event
		last := &lastFacts{}
		for i := 0; i < 2; i++ { // twice: a failure is said once
			c := platformConfigWithReset(context.Background(), h, resp, hostcred.Entry{AppID: "app-1", HostID: "host-1"}, facts3237(t), "/opt/orca/bin/orca", t.TempDir(),
				func(e hostpoller.Event) { events = append(events, e) }, last)
			if len(c.Workers) == 0 {
				t.Fatalf("%s: no workers built", name)
			}
			for ref, w := range c.Workers {
				if got := w.ResetOnStart; got != tc.want {
					t.Errorf("%s: worker %s ResetOnStart = %v, want %v", name, ref, got, tc.want)
				}
			}
		}
		said := 0
		for _, e := range events {
			if e.Kind == "reset-setting-unreadable" {
				said++
			}
		}
		if (said == 1) != tc.wantSaid || said > 1 {
			t.Errorf("%s: unreadable said %d times, want once=%v", name, said, tc.wantSaid)
		}
	}
}
