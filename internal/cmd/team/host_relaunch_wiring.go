package team

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/hostrelaunch"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// wireRelaunch has no independent trigger or RPC. An explicitly typed Orca
// config enables the periodic owner; the fresh server APPLY/desired proofs
// still decide every action. Every worker launches through Orca (cli#2914), so every host wires it.
func wireRelaunch(p *hostpoller.Poller, cfg *hostpoller.Config, server *hostServer) error {
	if !cfg.UsesOrcaLaunch() {
		return nil
	}
	return p.EnableRelaunch(hostpoller.RelaunchDependencies{
		Source:       server,
		ReportSweep:  server.RecordRecoverySweep,
		Ready:        managedDaemonProbe(cfg),
		Notice:       server.ReportRelaunch,
		EndAgentless: server.EndAgentless,
		OpenTasks:    server.OpenTasks,
	})
}

func configuredOrcaBin(cfg *hostpoller.Config) string {
	bin := cfg.OrcaLaunch.OrcaBin
	if bin == "" {
		bin = cfg.Delivery.OrcaBin
	}
	if bin == "" {
		bin = "orca"
	}
	return bin
}

// managedDaemonProbe is shared by the C5 owner and the C1 queue-only sweep.
// It checks readiness; it never creates a terminal or starts a daemon.
func managedDaemonProbe(cfg *hostpoller.Config) func(context.Context) error {
	client := orcaterm.NewClient(orcaRunner(configuredOrcaBin(cfg)))
	return func(ctx context.Context) error {
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return relaunchDaemonReady(checkCtx, func(ctx context.Context) ([]byte, error) {
			return listDaemonScopes(ctx, os.Environ())
		}, func(ctx context.Context) error { _, err := client.List(ctx); return err })
	}
}

// relaunchDaemonReady implements the Linux-only, fail-closed C5 preflight
// by design: a restart must never act on a daemon it cannot prove is the one
// running here, so absence of proof is a refusal, not a guess. Scope evidence is
// local to the poller user and host.
// A successful serve status or an empty terminal list alone proves nothing.
// Every refusal names its missing proof (hostrelaunch.MissingProof, cli#3783).
func relaunchDaemonReady(ctx context.Context, scopes func(context.Context) ([]byte, error), list func(context.Context) error) error {
	missing := func(condition string, err error) error {
		return &hostrelaunch.MissingProof{Condition: condition, Err: err}
	}
	raw, err := scopes(ctx)
	if err != nil {
		return missing(hostrelaunch.ConditionOf(err, hostrelaunch.UnprovenSystemd), fmt.Errorf("daemon scope proof unavailable: %w", err))
	}
	if strings.TrimSpace(string(raw)) == "" {
		return missing(hostrelaunch.UnprovenDaemonScope, fmt.Errorf("%w: no managed daemon scope", hostpoller.ErrOrcaDown))
	}
	if !oneRunningDaemonScope(string(raw)) {
		return missing(hostrelaunch.UnprovenDaemonScope, errors.New("daemon scope proof requires exactly one running scope"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := list(ctx); err != nil {
		return missing(hostrelaunch.UnprovenTerminalList, fmt.Errorf("%w: terminal list unavailable", hostpoller.ErrOrcaDown))
	}
	return nil
}

func oneRunningDaemonScope(raw string) bool {
	rows := strings.Split(strings.TrimSpace(raw), "\n")
	if len(rows) != 1 {
		return false
	}
	fields := strings.Fields(rows[0])
	return len(fields) >= 4 && strings.HasPrefix(fields[0], "orca-daemon-") && strings.HasSuffix(fields[0], ".scope") && fields[1] == "loaded" && fields[2] == "active" && fields[3] == "running"
}

// listDaemonScopes is systemd's list of running orca-daemon scopes, asked with
// env. Only systemctl saying it cannot reach a bus is a missing user bus (the
// poller run as a system unit has none unless its unit sets it); any other
// failure leaves the bus unproven either way. Its first line travels along.
func listDaemonScopes(ctx context.Context, env []string) ([]byte, error) {
	c := exec.CommandContext(ctx, "systemctl", "--user", "list-units", "orca-daemon-*.scope", "--state=running", "--no-legend", "--plain", "--no-pager")
	c.Env = env
	out, err := c.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return out, err
	}
	said, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
	if said != "" {
		err = fmt.Errorf("%w: %s", err, said)
	}
	if busRefusal(said) {
		return nil, &hostrelaunch.MissingProof{Condition: hostrelaunch.UnprovenUserBus, Err: fmt.Errorf("no user bus: %w", err)}
	}
	return out, err
}

// userBusVars are the two variables systemctl --user finds its bus through.
var userBusVars = []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"}

// busRefusal matches systemctl's "Failed to connect to bus" and its newer
// "Failed to connect to user scope bus".
func busRefusal(stderr string) bool {
	return strings.Contains(stderr, "Failed to connect to") && strings.Contains(stderr, "bus")
}
