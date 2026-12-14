package team

import (
	"context"
	"errors"
	"testing"
)

type busMissing3783 struct{}

func (busMissing3783) Error() string             { return "no user bus" }
func (busMissing3783) RelaunchCondition() string { return "RELAUNCH_UNPROVEN_USER_BUS" }

// Every pass is still recorded; only the poller's log line is deduplicated.
func TestSweepRecordsTheMissingProofOnEveryRun3783(t *testing.T) {
	unavailableSweep2056(t, busMissing3783{}, "RELAUNCH_UNPROVEN_USER_BUS", 2)
}

func TestDaemonReadinessNamesTheMissingProof3783(t *testing.T) {
	one := "orca-daemon-one.scope loaded active running\n"
	for _, tc := range []struct {
		name, scopes, want string
		scopeErr, listErr  error
	}{
		{name: "no systemd", scopeErr: errors.New("exec: systemctl: not found"), want: "RELAUNCH_UNPROVEN_SYSTEMD"},
		{name: "no scope", want: "RELAUNCH_UNPROVEN_DAEMON_SCOPE"},
		{name: "two scopes", scopes: one + one, want: "RELAUNCH_UNPROVEN_DAEMON_SCOPE"},
		{name: "not running", scopes: "orca-daemon-one.scope loaded active exited\n", want: "RELAUNCH_UNPROVEN_DAEMON_SCOPE"},
		{name: "list fails", scopes: one, listErr: errors.New("daemon missing"), want: "RELAUNCH_UNPROVEN_TERMINAL_LIST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := relaunchDaemonReady(context.Background(), func(context.Context) ([]byte, error) { return []byte(tc.scopes), tc.scopeErr }, func(context.Context) error { return tc.listErr })
			var named interface{ RelaunchCondition() string }
			if !errors.As(err, &named) || named.RelaunchCondition() != tc.want {
				t.Fatalf("err = %v, want condition %s", err, tc.want)
			}
		})
	}
}
