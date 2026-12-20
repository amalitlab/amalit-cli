package team

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// orcaLaunchCallTimeout bounds one `orca terminal create|close` call.
const orcaLaunchCallTimeout = 60 * time.Second

// OrcaLaunchPlatformError is the supervised launch's platform rule: only Linux (pidfd pins the launched
// agent), and every worker launches this way (cli#2914), so any other host launches none (it runs delivery-only, hadron-cli#4142). Exported so a
// test can pin every host OS.
func OrcaLaunchPlatformError(goos string) error {
	if goos != "linux" {
		return exitcode.Newf(exitcode.Usage, "a supervised launch goes through Orca, which needs Linux (the launched agent is pinned by pidfd)")
	}
	return nil
}

// configLaunchRefusal names, for a host file that asks for supervised launch off Linux, the worker that asks, the
// setting (launch_via) and the way out: run without --config, which delivers messages and launches nothing there
// (hadron-cli#4142). The exit code is the platform error's.
func configLaunchRefusal(cfg *hostpoller.Config, platform error) error {
	names := make([]string, 0, len(cfg.Workers))
	for n := range cfg.Workers {
		names = append(names, fmt.Sprintf("%q", n))
	}
	sort.Strings(names)
	return exitcode.Newf(exitcode.Usage, "%v. This host file starts worker %s through Orca (launch_via: orca, the default when unset). On a Mac run without --config instead, once the machine is a host (`amalit team host join`): it delivers chat messages and task wakes and launches no agent (see `amalit team host run --help`)", platform, strings.Join(names, ", "))
}

// wireOrcaLaunch lets worker.start launch the config's workers through Orca (hadron-cli#2058 C3).
// Nothing is wired when no worker asks for it. The per-launch environment and marker files live in a
// 0700 directory beside the poller's state on the home disk, never /tmp (RAM, shared inode cap).
func wireOrcaLaunch(p *hostpoller.Poller, cfg *hostpoller.Config) error {
	return wireOrcaLaunchFor(runtime.GOOS, p, cfg)
}

// wireOrcaLaunchFor is wireOrcaLaunch for a named OS, so a test reaches the platform refusal at the
// wiring for every host OS (cli#3026).
func wireOrcaLaunchFor(goos string, p *hostpoller.Poller, cfg *hostpoller.Config) error {
	if !cfg.UsesOrcaLaunch() {
		return nil
	}
	if err := OrcaLaunchPlatformError(goos); err != nil {
		return configLaunchRefusal(cfg, err)
	}
	p.EnableOrcaLaunch(orcaLaunchFunc(cfg), hostpoller.ConfigProfiles{Cfg: cfg, Get: p.Current})
	return nil
}

// orcaLaunchFunc is the Orca launcher over cfg's orca binary, its runs directory beside the state file.
func orcaLaunchFunc(cfg *hostpoller.Config) hostpoller.OrcaLaunchFunc {
	run := orcaterm.LaunchGuard(orcaterm.Exec(cfg.OrcaLaunch.OrcaBin, orcaLaunchCallTimeout))
	l := hostpoller.OrcaLauncher{
		Run: func(ctx context.Context, argv []string) (int, string, string) {
			r := run(ctx, argv)
			return r.Code, r.Stdout, r.Stderr
		},
		StateDir: filepath.Join(filepath.Dir(cfg.StateFile), "runs"),
		Proc:     hostpoller.LinuxProcessControl{},
	}
	return l.LaunchFunc()
}

// wirePlatformOrca wires a host that runs from the platform (hadron-cli#3237): every worker launches through
// Orca from the assignments' profiles, so the launch and the relaunch are wired whatever the first poll found
// (a worker assigned later launches without a restart). The caller has checked the platform is Linux.
func wirePlatformOrca(p *hostpoller.Poller, cfg *hostpoller.Config, srv *hostServer, profiles hostpoller.ProfileSource) error {
	p.EnableOrcaLaunch(orcaLaunchFunc(cfg), profiles)
	// worker.end types its built-in end prompt through Orca's terminal list, read and send (hadron-cli#3948).
	p.EnableEndPrompt(orcaterm.NewClient(orcaRunner(cfg.Delivery.OrcaBin)))
	return p.EnableRelaunch(hostpoller.RelaunchDependencies{
		Source:       srv,
		ReportSweep:  srv.RecordRecoverySweep,
		Ready:        managedDaemonProbe(cfg),
		Notice:       srv.ReportRelaunch,
		EndAgentless: srv.EndAgentless,
		OpenTasks:    srv.OpenTasks,
	})
}
