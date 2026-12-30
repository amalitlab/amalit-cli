package team

import (
	"context"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/hostcred"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// cli#4631: the reset at start follows the host record's resetWorktreeOnStart; a record without it,
// or with it null or false, resets nothing.
func TestPlatformConfigResetFollowsTheHostRecord4631(t *testing.T) {
	base := platformAnswer3237("app-1", "host-1", "SERVER")
	for name, tc := range map[string]struct {
		answer string
		want   bool
	}{
		"true":          {strings.Replace(base, `"deliveryEnabled":true`, `"deliveryEnabled":true,"resetWorktreeOnStart":true`, 1), true},
		"false":         {strings.Replace(base, `"deliveryEnabled":true`, `"deliveryEnabled":true,"resetWorktreeOnStart":false`, 1), false},
		"null":          {strings.Replace(base, `"deliveryEnabled":true`, `"deliveryEnabled":true,"resetWorktreeOnStart":null`, 1), false},
		"field missing": {base, false},
		"no host row":   {strings.Replace(base, `"agentTeamHost":{`, `"x":{`, 1), false},
	} {
		resp := platformResponse3534(t, tc.answer)
		c := platformConfig(context.Background(), resp, hostcred.Entry{AppID: "app-1", HostID: "host-1"}, facts3237(t), "/opt/orca/bin/orca", t.TempDir(), func(hostpoller.Event) {}, &lastFacts{})
		if len(c.Workers) == 0 {
			t.Fatalf("%s: no workers built", name)
		}
		for ref, w := range c.Workers {
			if w.ResetOnStart != tc.want {
				t.Errorf("%s: worker %s ResetOnStart = %v, want %v", name, ref, w.ResetOnStart, tc.want)
			}
		}
	}
}
