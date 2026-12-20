package team

// hadron-cli#4142: `team host run` on a machine that is not Linux. With no --config it runs as a delivery-only
// host (messages and task wakes are delivered; nothing is launched, relaunched or stopped), it says so once at
// start, and it reports at start whether this build is out of date. A host file that asks for supervised launch
// is still refused, naming the setting and the way out. Linux is unchanged.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/upgrade"
	"github.com/amalitlab/amalit-cli/v2/internal/hostcred"
	"github.com/amalitlab/amalit-cli/v2/internal/hostfacts"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

type depCounts4142 struct {
	wired, delivered, versionChecks atomic.Int32
}

// withDepsOS4142 swaps the platform seams for a host on the named OS, counting what is wired. The version check
// answers `check` and is counted: a test never reaches GitHub.
func withDepsOS4142(t *testing.T, goos string, entries []hostcred.Entry, check upgrade.VersionCheck) *depCounts4142 {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", stateHome3237(t))
	c := &depCounts4142{}
	old, oldCheck := platformDepsFor, hostVersionCheck
	platformDepsFor = func() platformDeps {
		return platformDeps{
			goos:        goos,
			credentials: func() ([]hostcred.Entry, error) { return append([]hostcred.Entry{}, entries...), nil },
			facts:       func() *hostfacts.Facts { return facts3237(t) },
			wire: func(*hostpoller.Poller, *hostpoller.Config, *hostServer, hostpoller.ProfileSource) error {
				c.wired.Add(1)
				return nil
			},
			delivery: func(*hostpoller.Poller, *hostpoller.Config, *hostServer, func(hostpoller.Event)) {
				c.delivered.Add(1)
			},
			worktreeRun: func(string) orcaterm.Runner {
				return func(context.Context, []string) orcaterm.Result { return orcaterm.Result{Code: 1} }
			},
		}
	}
	hostVersionCheck = func(context.Context) upgrade.VersionCheck {
		c.versionChecks.Add(1)
		return check
	}
	t.Cleanup(func() { platformDepsFor, hostVersionCheck = old, oldCheck })
	return c
}

type event4142 struct {
	Kind, Outcome, Detail string
}

// eventsOf reads `--json` output: one JSON object per line, the events of the run.
func eventsOf(t *testing.T, out, kind string) []event4142 {
	t.Helper()
	var got []event4142
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var e event4142
		if json.Unmarshal([]byte(line), &e) == nil && e.Kind == kind {
			got = append(got, e)
		}
	}
	return got
}

var current4142 = upgrade.VersionCheck{Outcome: upgrade.CheckCurrent, Current: "2.1.0", Latest: "2.1.0"}

func TestPlatformHostRunsDeliveryOnlyOnDarwin4142(t *testing.T) {
	srv, _ := goodServer3237(t, "app-1", "host-1")
	c := withDepsOS4142(t, "darwin", []hostcred.Entry{{Server: srv.URL, AppID: "app-1", HostID: "host-1", Key: key1}}, current4142)
	out, errOut, err := run3237(t, true, "--once")
	if err != nil {
		t.Fatalf("a delivery-only host runs on macOS: %v\nstdout:\n%s\nstderr:\n%s", err, out, errOut)
	}
	ev := eventsOf(t, out, "delivery-only")
	if len(ev) != 1 {
		t.Fatalf("one delivery-only event at start, got %d in:\n%s", len(ev), out)
	}
	for _, want := range []string{"launch", "relaunch", "stop", "host move", "duplicate", "Linux"} {
		if !strings.Contains(ev[0].Detail, want) {
			t.Errorf("the event says what needs Linux; %q is missing from %q", want, ev[0].Detail)
		}
	}
	if n := c.wired.Load(); n != 0 {
		t.Errorf("a delivery-only host wires no launch, end prompt or relaunch; wire was called %d times", n)
	}
	if n := c.delivered.Load(); n != 1 {
		t.Errorf("delivery of messages and task wakes is wired once; got %d", n)
	}
}

func TestPlatformHostOnLinuxStillWiresLaunchAndRelaunch4142(t *testing.T) {
	srv, _ := goodServer3237(t, "app-1", "host-1")
	c := withDepsOS4142(t, "linux", []hostcred.Entry{{Server: srv.URL, AppID: "app-1", HostID: "host-1", Key: key1}}, current4142)
	out, errOut, err := run3237(t, true, "--once")
	if err != nil {
		t.Fatalf("linux: %v\nstdout:\n%s\nstderr:\n%s", err, out, errOut)
	}
	if n := c.wired.Load(); n != 1 {
		t.Errorf("on Linux the launch is wired once per host; got %d", n)
	}
	if ev := eventsOf(t, out, "delivery-only"); len(ev) != 0 {
		t.Errorf("a Linux host is not delivery-only: %+v", ev)
	}
}

func TestHostRunReportsTheVersionCheckAtStart4142(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check upgrade.VersionCheck
		want  string
		has   []string
	}{
		{"outdated", upgrade.VersionCheck{Outcome: upgrade.CheckOutdated, Current: "2.0.0", Latest: "2.1.0"}, "outdated", []string{"2.0.0", "2.1.0"}},
		{"current", current4142, "current", []string{"2.1.0"}},
		{"unknown", upgrade.VersionCheck{Outcome: upgrade.CheckUnknown, Current: "2.0.0", Err: "could not reach GitHub"}, "unknown", []string{"could not reach GitHub"}},
		{"skipped", upgrade.VersionCheck{Outcome: upgrade.CheckSkipped, Current: "dev"}, "skipped", []string{"dev"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := goodServer3237(t, "app-1", "host-1")
			c := withDepsOS4142(t, "linux", []hostcred.Entry{{Server: srv.URL, AppID: "app-1", HostID: "host-1", Key: key1}}, tc.check)
			out, errOut, err := run3237(t, true, "--once")
			if err != nil {
				t.Fatalf("%v\nstdout:\n%s\nstderr:\n%s", err, out, errOut)
			}
			ev := eventsOf(t, out, "cli-version")
			if len(ev) != 1 || ev[0].Outcome != tc.want {
				t.Fatalf("exactly one cli-version event with outcome %q; got %+v in:\n%s", tc.want, ev, out)
			}
			for _, s := range tc.has {
				if !strings.Contains(ev[0].Detail, s) {
					t.Errorf("the detail names %q: %q", s, ev[0].Detail)
				}
			}
			if n := c.versionChecks.Load(); n != 1 {
				t.Errorf("one check per process, got %d", n)
			}
		})
	}
}

func TestOneVersionCheckForTwoHosts4142(t *testing.T) {
	srv1, _ := goodServer3237(t, "app-1", "host-1")
	srv2, _ := goodServer3237(t, "app-2", "host-2")
	c := withDepsOS4142(t, "linux", []hostcred.Entry{
		{Server: srv1.URL, AppID: "app-1", HostID: "host-1", Key: key1},
		{Server: srv2.URL, AppID: "app-2", HostID: "host-2", Key: key2},
	}, current4142)
	out, errOut, err := run3237(t, true, "--once")
	if err != nil {
		t.Fatalf("both hosts run: %v\n%s\n%s", err, out, errOut)
	}
	if n := c.wired.Load(); n != 2 {
		t.Fatalf("both hosts started (launch wired once each); got %d", n)
	}
	if n := c.versionChecks.Load(); n != 1 {
		t.Errorf("the check runs once per process, not per host; got %d", n)
	}
}

func TestConfigHostOnDarwinNamesTheLaunchSetting4142(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "host.key")
	if err := os.WriteFile(key, []byte("hk_host_key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &hostpoller.Config{Workers: map[string]hostpoller.WorkerConfig{"iris": {Family: "claude"}}}
	err := wireOrcaLaunchFor("darwin", nil, cfg)
	if err == nil {
		t.Fatal("a host file that asks for supervised launch is refused off Linux")
	}
	for _, want := range []string{`"iris"`, "launch_via: orca", "default", "Linux", "--config", "delivers", "host join"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal names %q so the person knows what to change: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "cannot run workers") {
		t.Errorf("on macOS a host does run: it delivers; the refusal must not say it cannot run workers: %v", err)
	}
}

// The issue is about macOS. Any other OS keeps today's refusal: nothing starts, nothing is wired, no delivery-only
// event, and the Windows occupancy scan (which still answers "nobody") is never reached through a host run.
func TestPlatformHostIsRefusedOnEveryOSButLinuxAndDarwin4142(t *testing.T) {
	for _, goos := range []string{"windows", "freebsd"} {
		t.Run(goos, func(t *testing.T) {
			srv, _ := goodServer3237(t, "app-1", "host-1")
			c := withDepsOS4142(t, goos, []hostcred.Entry{{Server: srv.URL, AppID: "app-1", HostID: "host-1", Key: key1}}, current4142)
			out, _, err := run3237(t, true, "--once")
			if err == nil || !strings.Contains(err.Error(), "needs Linux") {
				t.Fatalf("%s: want the Linux refusal, got %v", goos, err)
			}
			if len(eventsOf(t, out, "delivery-only")) != 0 || c.wired.Load() != 0 || c.delivered.Load() != 0 {
				t.Errorf("%s: nothing starts: events %q, wired %d, delivery %d", goos, out, c.wired.Load(), c.delivered.Load())
			}
		})
	}
}
