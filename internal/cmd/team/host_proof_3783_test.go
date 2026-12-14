package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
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
			// Only an absent scope or an unreachable daemon is an outage the
			// sweep records as ORCA_DOWN; several scopes are not.
			down := tc.name == "no scope" || tc.name == "list fails"
			if errors.Is(err, hostpoller.ErrOrcaDown) != down {
				t.Errorf("errors.Is(%v, ErrOrcaDown) = %v, want %v", err, !down, down)
			}
		})
	}
}

// A systemctl that fails for want of a bus is its own condition.
func TestScopeListingNamesAMissingUserBus3783(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake systemctl is a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho \"$MESSAGE\" >&2; exit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"no bus variables", []string{"MESSAGE=Failed to connect to bus: No medium found"}, "RELAUNCH_UNPROVEN_USER_BUS"},
		{"no bus variables, another failure", []string{"MESSAGE=Access denied"}, "RELAUNCH_UNPROVEN_SYSTEMD"},
		{"bus refused", []string{"XDG_RUNTIME_DIR=/gone", "MESSAGE=Failed to connect to bus: No such file or directory"}, "RELAUNCH_UNPROVEN_USER_BUS"},
		{"newer wording", []string{"DBUS_SESSION_BUS_ADDRESS=unix:path=/gone", "MESSAGE=Failed to connect to user scope bus via local transport"}, "RELAUNCH_UNPROVEN_USER_BUS"},
		{"another failure", []string{"XDG_RUNTIME_DIR=/run/user/1", "MESSAGE=Access denied"}, "RELAUNCH_UNPROVEN_SYSTEMD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := relaunchDaemonReady(context.Background(), func(ctx context.Context) ([]byte, error) { return listDaemonScopes(ctx, tc.env) }, func(context.Context) error { return nil })
			var named interface{ RelaunchCondition() string }
			if !errors.As(err, &named) || named.RelaunchCondition() != tc.want {
				t.Fatalf("err = %v, want %s", err, tc.want)
			}
			// What systemctl said travels with the error, not only its status.
			if _, message, _ := strings.Cut(tc.env[len(tc.env)-1], "="); !strings.Contains(err.Error(), message) {
				t.Errorf("err = %v, want systemctl's %q", err, message)
			}
		})
	}
}

// Each poller's scope is judged: one good listing does not hide a poller that
// saw none, had no bus, or could not be read, whichever is asked last.
func TestDoctorJudgesEveryPollersScope3783(t *testing.T) {
	one := "orca-daemon-one.scope loaded active running Orca\n"
	answers := map[string]struct {
		raw string
		err error
	}{
		"good":   {raw: one},
		"none":   {},
		"nobus":  {err: busMissing3783{}},
		"denied": {err: errors.New("Access denied")},
	}
	for _, tc := range []struct{ other, bus, scope, says string }{
		{"good", "FOUND", "FOUND", ""},
		{"none", "FOUND", "MISSING", "pid 2"},
		{"denied", "UNKNOWN", "MISSING", "pid 2"},
		{"nobus", "MISSING", "UNKNOWN", "pid 2"},
		{"unread", "UNKNOWN", "UNKNOWN", "environment"},
	} {
		for _, order := range [][]int{{1, 2}, {2, 1}} {
			env := hostDoctorEnv{
				Pollers: func() ([]hostPollerProcess, error) {
					found := []hostPollerProcess{}
					for _, pid := range order {
						kind := "good"
						if pid == 2 {
							kind = tc.other
						}
						p := hostPollerProcess{PID: pid}
						if kind != "unread" {
							p.Env = []string{"XDG_RUNTIME_DIR=" + kind}
						}
						found = append(found, p)
					}
					return found, nil
				},
				DaemonScopes: func(_ context.Context, env []string) ([]byte, error) {
					_, kind, _ := strings.Cut(env[len(env)-1], "=")
					return []byte(answers[kind].raw), answers[kind].err
				},
			}
			bus, scope := doctorRelaunchFacts(context.Background(), env)
			if bus.Status != tc.bus || scope.Status != tc.scope {
				t.Errorf("%s %v: bus %s, scope %s; want %s, %s", tc.other, order, bus.Status, scope.Status, tc.bus, tc.scope)
			}
			if tc.says != "" && (scope.Reason == nil || !strings.Contains(*scope.Reason, tc.says)) {
				t.Errorf("%s %v: scope reason does not say %q", tc.other, order, tc.says)
			}
		}
	}
}

// With no environment readable, the reason says so, not "no user bus".
func TestDoctorSaysTheEnvironmentWasUnreadable3783(t *testing.T) {
	_, scope := doctorRelaunchFacts(context.Background(), hostDoctorEnv{
		Pollers: func() ([]hostPollerProcess, error) { return []hostPollerProcess{{PID: 7}}, nil },
	})
	if scope.Status != "UNKNOWN" || scope.Reason == nil || !strings.Contains(*scope.Reason, "environment of the running host poller (pid 7)") {
		t.Fatalf("scope = %+v", scope)
	}
}
