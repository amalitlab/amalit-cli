package hostpoller

import (
	"errors"
	"fmt"
	"os"
	"strconv"
)

// DirProblem says why path is not a directory on this machine, "" when it is
// one. A plain directory counts: a worker may work in one (hadron-cli#1989).
func (ExecHost) DirProblem(path string) string {
	switch st, err := os.Stat(path); {
	case errors.Is(err, os.ErrNotExist):
		return "it does not exist"
	case err != nil:
		return "it cannot be read: " + err.Error()
	case !st.IsDir():
		return "it is not a directory"
	}
	return ""
}

// onDisk is the worktrees of ref to register: a registration says which exist
// on this host, and the server takes its word (cor:agt:070:01, hadron-cli#3946).
// One that is not there is said once, and once more when it is back. A host
// that runs from the platform registers what Orca lists.
func (p *Poller) onDisk(c *Config, ref string, trees []string) []string {
	if c.FromPlatform() {
		return trees
	}
	out := make([]string, 0, len(trees))
	for _, token := range trees {
		path := c.WorktreePath(token)
		why := p.host.DirProblem(path)
		key := strconv.Quote(ref) + strconv.Quote(token)
		p.mu.Lock()
		said := p.absentTrees[key]
		if why == "" {
			delete(p.absentTrees, key)
		} else {
			p.absentTrees[key] = true
		}
		p.mu.Unlock()
		switch {
		case why == "":
			out = append(out, token)
			if said {
				p.log("worktree-present", "", "", "", fmt.Sprintf("%s: worktree %s is on disk now and is registered (%s)", ref, token, path))
			}
		case !said:
			p.log("worktree-absent", "", "", "", fmt.Sprintf("%s: worktree %s is left out of the registration until it is there: %s (%s)", ref, token, why, path))
		}
	}
	return out
}
