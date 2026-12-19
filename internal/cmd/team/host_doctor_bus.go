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

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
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
	// NoConfig is a poller that runs from the platform: its command line names no --config.
	NoConfig bool
}

// runningHostPollers scans proc for this user's `amalit … team host run`. An
// error means no scan happened, which says nothing about whether a poller runs
// (cli#3804). One entry that cannot be read is skipped.
func runningHostPollers(proc string) ([]hostPollerProcess, error) {
	found := []hostPollerProcess{}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil, fmt.Errorf("the running host pollers could not be looked for: %w", err)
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
		p := hostPollerProcess{PID: pid, NoConfig: !slices.ContainsFunc(strings.Split(string(raw), "\x00"), func(a string) bool {
			return a == "--config" || strings.HasPrefix(a, "--config=")
		})}
		if env, err := os.ReadFile(filepath.Join(dir, "environ")); err == nil {
			p.Env = strings.Split(strings.TrimRight(string(env), "\x00"), "\x00")
		}
		found = append(found, p)
	}
	return found, nil
}

func isHostPollerCmdline(cmdline string) bool {
	argv := strings.Split(strings.TrimRight(cmdline, "\x00"), "\x00")
	// A poller started before the rename still runs as amalit until its host restarts it on amalit (#4130).
	if base := filepath.Base(argv[0]); !strings.HasPrefix(base, "amalit") && !strings.HasPrefix(base, "hadron") {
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
	scope = doctorFact{Fact: factDaemonScope, Status: "UNKNOWN", Needed: true}

	pollers, err := env.Pollers()
	if err != nil {
		// No poller was inspected, so this shell is not asked in its place.
		bus.Status, bus.Reason = "UNKNOWN", doctorStr(err.Error())
		scope.Reason = doctorStr(err.Error())
		return bus, scope
	}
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

	// Each poller's scope is judged on its own: one good listing hides no
	// other's missing or unknown answer. proven answered; unanswered failed for
	// another reason, which shows neither a working bus nor a missing one.
	proven, without, unanswered := []string{}, []string{}, []string{}
	wrongCount, listErrs, value := []string{}, []string{}, ""
	for _, s := range subjects {
		bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
		out, err := env.DaemonScopes(bounded, s.env)
		cancel()
		switch {
		case hostrelaunch.ConditionOf(err, "") == hostrelaunch.UnprovenUserBus:
			without = append(without, s.name)
		case err != nil:
			unanswered = append(unanswered, s.name)
			listErrs = append(listErrs, s.name+": "+err.Error())
		default:
			proven = append(proven, s.name)
			if oneRunningDaemonScope(string(out)) {
				value = strings.Fields(string(out))[0]
			} else {
				wrongCount = append(wrongCount, s.name)
			}
		}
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
	case len(listErrs) > 0:
		scope.Status = "MISSING"
		scope.Reason = doctorStr("the user scopes could not be listed by " + strings.Join(listErrs, "; "))
		scope.Fix = doctorStr("make `systemctl --user list-units` work for this user (relaunch needs systemd user units)")
	case len(wrongCount) > 0:
		scope.Status = "MISSING"
		scope.Reason = doctorStr("relaunch needs exactly one running orca-daemon-*.scope of this user; not so as seen by " + strings.Join(wrongCount, ", "))
		scope.Fix = doctorStr("run one Orca daemon as this user: `systemctl --user list-units 'orca-daemon-*.scope'` shows what runs now")
	case len(unread) > 0:
		scope.Reason = doctorStr("the environment of " + strings.Join(unread, ", ") + " could not be read")
	case len(without) > 0:
		scope.Reason = doctorStr("no user bus to ask in " + strings.Join(without, ", "))
	default:
		scope.Status, scope.Reason = "FOUND", nil
		scope.Value = doctorStr(value)
	}
	return bus, scope
}
