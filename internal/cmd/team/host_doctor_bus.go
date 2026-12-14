package team

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/hostrelaunch"
)

// The two relaunch proofs a host's operator can get wrong in setup (cli#3783):
// the poller's user bus, and the one running orca-daemon scope. Doctor judges
// the environment of a RUNNING poller, not its own shell: a login shell has a
// user bus while a poller run as a system unit may have none.

// hostPollerProcess is one running `team host run` of this user. Env is nil
// when its environment could not be read.
type hostPollerProcess struct {
	PID int
	Env []string
}

// runningHostPollers scans proc for this user's `hadron … team host run`.
func runningHostPollers(proc string) []hostPollerProcess {
	found := []hostPollerProcess{}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return found
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		dir := filepath.Join(proc, entry.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || !isHostPollerCmdline(string(raw)) || !ownedByThisUser(dir) {
			continue
		}
		p := hostPollerProcess{PID: pid}
		if env, err := os.ReadFile(filepath.Join(dir, "environ")); err == nil {
			p.Env = strings.Split(strings.TrimRight(string(env), "\x00"), "\x00")
		}
		found = append(found, p)
	}
	return found
}

func isHostPollerCmdline(cmdline string) bool {
	argv := strings.Split(strings.TrimRight(cmdline, "\x00"), "\x00")
	if !strings.HasPrefix(filepath.Base(argv[0]), "hadron") {
		return false
	}
	for i := 1; i+2 < len(argv); i++ {
		if argv[i] == "team" && argv[i+1] == "host" && argv[i+2] == "run" {
			return true
		}
	}
	return false
}

// withBusOf is base with its user-bus variables replaced by those of env, so
// systemctl is asked the way that process would ask it.
func withBusOf(base, env []string) []string {
	isBus := func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(userBusVars, name)
	}
	out := slices.DeleteFunc(slices.Clone(base), isBus)
	for _, kv := range env {
		if isBus(kv) {
			out = append(out, kv)
		}
	}
	return out
}

const (
	factUserBus     = "user bus"
	factDaemonScope = "orca daemon scope"
)

// doctorRelaunchFacts is the "user bus" and "orca daemon scope" facts.
func doctorRelaunchFacts(ctx context.Context, env hostDoctorEnv) (bus, scope doctorFact) {
	bus = doctorFact{Fact: factUserBus, Status: "FOUND", Needed: true}
	scope = doctorFact{Fact: factDaemonScope, Status: "UNKNOWN", Needed: true, Reason: doctorStr("no user bus to ask")}

	pollers := env.Pollers()
	type subject struct {
		name string
		env  []string
	}
	subjects, unread := []subject{}, []string{}
	for _, p := range pollers {
		name := fmt.Sprintf("the running host poller (pid %d)", p.PID)
		if p.Env == nil {
			unread = append(unread, name)
			continue
		}
		subjects = append(subjects, subject{name, withBusOf(env.ShellEnv, p.Env)})
	}
	if len(pollers) == 0 {
		subjects = append(subjects, subject{"this shell (no host poller of this user is running)", env.ShellEnv})
	}

	// proven answered; unanswered failed for another reason, which shows
	// neither a working bus nor a missing one.
	proven, without, unanswered := []string{}, []string{}, []string{}
	var raw []byte
	var listErr error
	for _, s := range subjects {
		bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
		out, err := env.DaemonScopes(bounded, s.env)
		cancel()
		if hostrelaunch.ConditionOf(err, "") == hostrelaunch.UnprovenUserBus {
			without = append(without, s.name)
			continue
		}
		if err != nil {
			unanswered, listErr = append(unanswered, s.name), err
			continue
		}
		proven, raw = append(proven, s.name), out
	}

	switch {
	case len(without) > 0:
		bus.Status = "MISSING"
		bus.Reason = doctorStr("no user bus in " + strings.Join(without, ", ") + ": systemctl --user cannot connect, so relaunch refuses " + hostrelaunch.UnprovenUserBus)
		bus.Fix = doctorStr("give the poller XDG_RUNTIME_DIR=/run/user/<uid> and DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/<uid>/bus (in its unit), and keep that bus alive with `loginctl enable-linger <user>`")
	case len(unread) > 0:
		bus.Status = "UNKNOWN"
		bus.Reason = doctorStr("the environment of " + strings.Join(unread, ", ") + " could not be read")
	case len(unanswered) > 0:
		bus.Status = "UNKNOWN"
		bus.Reason = doctorStr("systemctl --user failed in " + strings.Join(unanswered, ", "))
	default:
		bus.Value = doctorStr("in " + strings.Join(proven, ", "))
	}

	switch {
	case listErr != nil:
		scope.Status = "MISSING"
		scope.Reason = doctorStr("the user scopes could not be listed: " + listErr.Error())
		scope.Fix = doctorStr("make `systemctl --user list-units` work for this user (relaunch needs systemd user units)")
	case len(proven) == 0: // no bus to ask
	case !oneRunningDaemonScope(string(raw)):
		scope.Status = "MISSING"
		scope.Reason = doctorStr("relaunch needs exactly one running orca-daemon-*.scope of this user")
		scope.Fix = doctorStr("run one Orca daemon as this user: `systemctl --user list-units 'orca-daemon-*.scope'` shows what runs now")
	default:
		scope.Status, scope.Reason = "FOUND", nil
		scope.Value = doctorStr(strings.Fields(string(raw))[0])
	}
	return bus, scope
}
