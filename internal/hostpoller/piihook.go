package hostpoller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The personal-data access hook (hadron-cli#3792): a pre-tool hook that posts
// one row for a tool call matching the App's list. It shares the model-report
// hook's files and its add-only installer.

// LaunchFamilyEnvVar tells a launched agent's hook which harness family it is.
const LaunchFamilyEnvVar = "AMALIT_LAUNCH_FAMILY"

// piiHookTimeout is the hook's own bound, in seconds. It is longer than the
// bound `record-pii-access` keeps itself to.
const piiHookTimeout = 10

// piiHook is the hook for a tool, "claude" or "codex".
//
// `|| exit 0`: exit code 2 from a pre-tool hook DENIES the tool call in both
// tools, and it is also this CLI's usage error, which an older release on PATH
// gives for a command it does not know. That one also prints, so the line
// discards all output itself. Codex trusts a hook by its exact
// definition: a changed command, or only a changed timeout, holds every launch
// until a person trusts it again (measured, codex-cli 0.174.0). So the whole
// hook is pinned by a test and must not change between releases.
func piiHook(tool string) toolHook {
	return toolHook{event: "PreToolUse", command: "amalit team session record-pii-access --tool " + tool + " >/dev/null 2>&1 || exit 0", timeout: piiHookTimeout}
}

// piiHookCodexSkip is why the poller does not touch a Codex home.
const piiHookCodexSkip = "Codex workers on this account record no personal-data access until a person runs `amalit team session install-pii-hook --tool codex` and trusts the hook with /hooks; " +
	"the poller does not add it, because an untrusted hook holds every Codex launch at a dialog"

// writePIIHook installs the hook for the Claude family and logs what happened.
// For Codex it writes nothing (ruled on hadron-cli#3792) and says so, unless a
// person has installed it.
func (p *Poller) writePIIHook(ctx context.Context, opID, opType string, t modelHookTarget) {
	switch {
	case t.skip != "" && t.rel == "":
		p.log("pii-hook-skipped", opID, opType, "", "personal-data access hook not installed: "+t.skip)
		return
	case t.root == "":
		return
	case t.rel == codexHookRel:
		if found, err := hasPIIHook(t, "codex"); err != nil || !found {
			p.log("pii-hook-skipped", opID, opType, "", piiHookCodexSkip)
		}
		return
	}
	ctx, cancel := context.WithTimeout(ctx, modelHookTimeout)
	defer cancel()
	wrote, err := installToolHook(ctx, t, piiHook("claude"))
	name := filepath.Join(t.root, filepath.FromSlash(t.rel))
	switch {
	case err != nil:
		p.log("pii-hook-skipped", opID, opType, "", fmt.Sprintf("personal-data access hook not installed in %s: %s", name, err))
	case wrote:
		p.log("pii-hook", opID, opType, "", "added the personal-data access hook to "+name)
	}
}

// PIIHookFile is the config file the hook goes in for a tool, under root: the
// worktree for claude, the Codex home for codex.
func PIIHookFile(tool, root string) (string, error) {
	t, err := piiHookTarget(tool, root)
	return filepath.Join(t.root, filepath.FromSlash(t.rel)), err
}

func piiHookTarget(tool, root string) (modelHookTarget, error) {
	switch {
	case root == "":
		return modelHookTarget{}, errors.New("no directory to install the hook in")
	case tool == "claude":
		return modelHookTarget{root: root, rel: claudeHookRel, worktree: true}, nil
	case tool == "codex":
		return modelHookTarget{root: root, rel: codexHookRel}, nil
	}
	return modelHookTarget{}, fmt.Errorf("no pre-tool hook is known for %q", tool)
}

// HasPIIHook reports whether the tool's config under root already has the hook.
// It cannot tell whether Codex trusts it.
func HasPIIHook(tool, root string) (bool, error) {
	t, err := piiHookTarget(tool, root)
	if err != nil {
		return false, err
	}
	return hasPIIHook(t, tool)
}

func hasPIIHook(t modelHookTarget, tool string) (bool, error) {
	return fileHasToolHook(t, piiHook(tool))
}

// fileHasToolHook reports whether t's file already has h exactly as the installer
// would add it. It cannot tell whether Codex trusts it.
func fileHasToolHook(t modelHookTarget, h toolHook) (bool, error) {
	root, err := os.OpenRoot(t.root)
	if err != nil {
		return false, err
	}
	defer func() { _ = root.Close() }()
	old, _, exists, err := readHookConfig(root, t.rel)
	if err != nil || !exists {
		return false, err
	}
	_, changed, err := mergeToolHook(old, h)
	return err == nil && !changed, err
}

// legacyPIIHookCommand is the start of the command a hook installed before
// v2.0.0 runs. That binary no longer exists, and the hook's `|| exit 0` keeps it
// silent, so it records nothing (hadron-cli#4130).
const legacyPIIHookCommand = "hadron team session record-pii-access"

// HasLegacyPIIHook reports whether the tool's config under root still has the
// hook as installed by `hadron`: an entry that runs a command which no longer
// exists. Neither the poller nor install-pii-hook removes it; the file is the
// person's to change.
func HasLegacyPIIHook(tool, root string) (bool, error) {
	t, err := piiHookTarget(tool, root)
	if err != nil {
		return false, err
	}
	r, err := os.OpenRoot(t.root)
	if err != nil {
		return false, err
	}
	defer func() { _ = r.Close() }()
	raw, _, exists, err := readHookConfig(r, t.rel)
	if err != nil || !exists {
		return false, err
	}
	var cfg struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return false, err
	}
	for _, groups := range cfg.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if strings.HasPrefix(strings.TrimSpace(h.Command), legacyPIIHookCommand) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// InstallPIIHook adds the hook to the tool's config under root, for
// `amalit team session install-pii-hook`. wrote is false when it is there.
func InstallPIIHook(ctx context.Context, tool, root string) (wrote bool, err error) {
	t, err := piiHookTarget(tool, root)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, modelHookTimeout)
	defer cancel()
	return installToolHook(ctx, t, piiHook(tool))
}

// The states of the hook for a configured worker, as `team host status` shows them.
const (
	PIIHookAtLaunch   = "at-launch"   // the poller adds it when it launches the worker
	PIIHookInstalled  = "installed"   // in the Codex home; whether Codex trusts it is not known
	PIIHookNeedsSetup = "needs-setup" // a person must install it
	PIIHookNotCovered = "not-covered" // the worker's tool has no known pre-tool hook
)

// PIIHookState is the hook's state for a configured worker, and what to do
// about it when the worker's accesses may not be recorded ("" otherwise).
func (c *Config) PIIHookState(ref string) (state, detail string) {
	w := c.Workers[ref]
	prof, acct, ok, err := ConfigProfiles{Cfg: c}.Profile(ref)
	if err != nil || !ok {
		prof, acct = LauncherProfile{Family: w.Family}, AccountProfile{}
	}
	switch launchTool(prof, acct) {
	case "claude":
		return PIIHookAtLaunch, ""
	case "codex":
		if home := firstNonEmpty(acct.CodexHome, w.CodexHome); home != "" {
			if found, err := HasPIIHook("codex", home); err == nil && found {
				return PIIHookInstalled, "it records only if the hook is trusted, which is not known here: check /hooks in codex"
			}
		}
		return PIIHookNeedsSetup, "run `amalit team session install-pii-hook --tool codex` once for its Codex home, then trust the hook with /hooks in codex"
	}
	return PIIHookNotCovered, "no pre-tool hook is known for this family"
}
