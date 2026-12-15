package hostpoller

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

// ErrNotDirectory is CheckDirectory's answer for a path that is something else.
var ErrNotDirectory = errors.New("it is not a directory")

// CheckDirectory is nil when path is a directory on this machine. A plain one
// counts: a worker may work in one (hadron-cli#1989). DirectoryAbsent tells a
// path known not to be one from a path that could not be checked.
func (ExecHost) CheckDirectory(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return ErrNotDirectory
	}
	return nil
}

// DirectoryAbsent reports whether a CheckDirectory error proves that no
// directory is there: nothing has the path, something else does, or a part of it
// is a file. Any other error (permissions, I/O) proves nothing.
func DirectoryAbsent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotDirectory) || errors.Is(err, syscall.ENOTDIR)
}

// treeCheck is what one registration found at one worktree: kind is the event
// that says it was left out, "" when it was listed.
type treeCheck struct{ key, kind, detail string }

// onDisk is the worktrees of ref to register: a registration says which exist
// on this host, and the server takes its word (cor:agt:070:01, hadron-cli#3946).
// One that cannot be checked is left out too: the host cannot say it exists. A
// host that runs from the platform registers what Orca lists. Nothing is said
// here: the checks are for reportTrees, once the registration has succeeded.
func (p *Poller) onDisk(c *Config, ref string, trees []string) ([]string, []treeCheck) {
	if c.FromPlatform() {
		return trees, nil
	}
	out, checks := make([]string, 0, len(trees)), make([]treeCheck, 0, len(trees))
	for _, token := range trees {
		path := c.WorktreePath(token)
		check := treeCheck{key: strconv.Quote(ref) + strconv.Quote(token)}
		switch err := p.host.CheckDirectory(path); {
		case err == nil:
			out = append(out, token)
			check.detail = fmt.Sprintf("%s: worktree %s is on disk now, so this host lists it when it registers (%s)", ref, token, path)
		case DirectoryAbsent(err):
			check.kind = "worktree-absent"
			check.detail = fmt.Sprintf("%s: worktree %s is left out of the registration until it is there: %v (%s)", ref, token, err, path)
		default:
			check.kind = "worktree-unchecked"
			check.detail = fmt.Sprintf("%s: worktree %s is left out of the registration until it can be checked, and may be there: %v (%s)", ref, token, err, path)
		}
		checks = append(checks, check)
	}
	return out, checks
}

// reportTrees says what changed since the last registration that succeeded: a
// worktree left out, once per reason, and one that is back. Each is what this
// host found and lists, not the platform's answer: a worker it refuses has its
// own event (reportRefused). It remembers only
// the worktrees of this registration, so one taken out of the configuration is
// new when it returns.
func (p *Poller) reportTrees(checks []treeCheck) {
	now := map[string]string{}
	for _, c := range checks {
		if c.kind != "" {
			now[c.key] = c.kind
		}
	}
	p.mu.Lock()
	before := p.leftOut
	p.leftOut = now
	p.mu.Unlock()
	for _, c := range checks {
		switch c.kind {
		case before[c.key]:
		case "":
			p.log("worktree-present", "", "", "", c.detail)
		default:
			p.log(c.kind, "", "", "", c.detail)
		}
	}
}
