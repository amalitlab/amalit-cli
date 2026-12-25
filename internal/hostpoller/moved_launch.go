package hostpoller

import "fmt"

// movedPrompt is the first prompt of an agent launched by `team host move`
// (hadron-cli#3784): its worktree is new, so it has no binding yet and
// `session recover` alone has nothing to read. The resume carries --force: the session is normally still live and was
// last driven from the source host, which amalit-server#8433 refuses without it (hadron-cli#4475). --force on a resume
// ends nothing and replaces no binding.
func movedPrompt(ref string) string {
	return "Hadron moved worker " + ref + " to this host. Its worker session is still open: do not start a new one and do not pass --as. " +
		"First run amalit team session start --force, which resumes it from this host (the move has already stopped the agent on the source host); then run amalit team session recover and act on what it reports; never resume an earlier conversation."
}

// MovedLaunchSpec is the Orca launch of a moved worker in dir: the host's own
// launcher profile for ref, no launch grant, and the worker's id and this CLI's
// server so the bare `session start` binds that worker's session, and only
// against that server (hadron-cli#3785).
func MovedLaunchSpec(c *Config, ref, workerID, server, dir string) (OrcaLaunchSpec, error) {
	w, ok := c.Worker(ref)
	if !ok || !w.launchesViaOrca() || w.Profile == nil {
		return OrcaLaunchSpec{}, fmt.Errorf("--config has no launcher_profile for this worker")
	}
	account, ok := c.Accounts[w.Profile.Account]
	if !ok {
		return OrcaLaunchSpec{}, fmt.Errorf("--config's launcher_profile names an account that is not in account_profiles")
	}
	spec, err := orcaProfileLaunchSpec(ref, launchedFor{WorkerID: workerID, Server: server}, w, dir, "", "", *w.Profile, account, Bind{})
	if err != nil {
		return OrcaLaunchSpec{}, err
	}
	spec.Prompt = movedPrompt(ref)
	return spec, nil
}

// MovedPlatformLaunchSpec is MovedLaunchSpec on a host that takes its workers
// from the platform (hadron-cli#3903): c is the config its poll builds, the
// profile is the worker's assignment there and the account is resolved through
// lookup, as that host's own relaunch resolves it.
func MovedPlatformLaunchSpec(c *Config, lookup AccountLookup, workerID, server, dir string) (OrcaLaunchSpec, error) {
	w, ok := c.Worker(workerID)
	if !ok || w.Profile == nil {
		return OrcaLaunchSpec{}, fmt.Errorf("the worker has no assignment on this host")
	}
	prof, account, _, err := AssignmentProfiles{Get: func() *Config { return c }, Lookup: lookup}.Profile(workerID)
	if err != nil {
		return OrcaLaunchSpec{}, err
	}
	spec, err := orcaProfileLaunchSpec(workerID, launchedFor{WorkerID: workerID, Server: server}, w, dir, "", "", prof, account, Bind{})
	if err != nil {
		return OrcaLaunchSpec{}, err
	}
	spec.Prompt = movedPrompt(workerID)
	return spec, nil
}
