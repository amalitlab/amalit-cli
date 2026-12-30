package team

import (
	"errors"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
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
