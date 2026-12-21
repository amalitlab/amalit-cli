package cmdutil

import "testing"

func TestInstallRef(t *testing.T) {
	for _, tc := range []struct {
		ref, kind, want string
		invalid         bool
	}{
		{"ama:app:acme.com:team", "app", "ama:app:acme.com:team", false},
		{"ama:app:acme.com::team", "app", "ama:app:acme.com:team", false},
		{"urn:agent:acme.com::bot", "agent", "urn:agent:acme.com::bot", false},
		{"ama:agent:acme.com:bot", "agent", "ama:agent:acme.com:bot", false},
		{"01a1815f9fc375348c31188474140ad5", "app", "01a1815f9fc375348c31188474140ad5", false},
		{"", "app", "", true}, {"team", "app", "", true},
		{"ama:agent:acme.com:bot", "app", "", true},
		{"ama:app:acme.com:team", "agent", "", true},
		{"ama:agent:acme.com:", "agent", "", true},
		{"ama:app:acme.com:team:extra", "app", "", true},
	} {
		t.Run(tc.ref+tc.kind, func(t *testing.T) {
			got, err := InstallRef(tc.ref, tc.kind)
			if (err != nil) != tc.invalid || got != tc.want {
				t.Fatalf("got %q, %v; want %q invalid=%t", got, err, tc.want, tc.invalid)
			}
		})
	}
}

func TestParseInstallTarget(t *testing.T) {
	target, err := ParseInstallTarget("ama:app:acme.com:team/ama:agent:acme.com:bot")
	if err != nil || target.AppRef != "ama:app:acme.com:team" || target.AgentRef != "ama:agent:acme.com:bot" {
		t.Fatalf("wrong target: %#v %v", target, err)
	}
	for _, raw := range []string{"", "team/bot", "ama:app:acme.com:team", "/ama:agent:acme.com:bot", "ama:app:acme.com:team/", "ama:app:acme.com:team/ama:agent:acme.com:bot/extra", "ama:agent:acme.com:bot/ama:app:acme.com:team"} {
		if got, err := ParseInstallTarget(raw); err == nil || got != nil {
			t.Fatalf("accepted %q: %#v %v", raw, got, err)
		}
	}
}
