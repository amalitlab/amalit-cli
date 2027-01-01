package delivery

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/bindingcache"
)

// trimGitdir reads a linked worktree's `.git` file: "gitdir: <path>".
func trimGitdir(s string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "gitdir:"))
}

// unusableBinding is what a binding reader returns for a binding file that
// exists but cannot be trusted: unreadable, not JSON, or naming no worker. It
// is deliberately no worker's id, so every comparison against a recipient
// holds. Only a file that does not exist is "no binding" (""): a hold costs
// delay, typing into another worker's terminal breaches the floor.
const unusableBinding = "\x00unreadable-binding"

// cacheReader is the reader of every binding cache file here (internal/bindingcache). A variable so a test in this package can
// read as another uid: nothing outside the package can change whose cache is trusted.
var cacheReader bindingcache.Reader

// readBindingIDs is the workerId a session binding file names, read from a git dir: "" when the file does not exist,
// unusableBinding when it exists but is unusable (a FIFO, a file that is too large, not JSON, naming no worker), plus the
// session id the same file names and, for an unusable file, why (cli#4771). It never waits on a FIFO.
func readBindingIDs(path string) (worker, session, why string) {
	b, err := cacheReader.ReadGitFile(path, maxTerminalRecord)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", "", ""
		}
		return unusableBinding, "", err.Error()
	}
	worker, session = parseBinding(b)
	return worker, session, whyIfUnusable(worker, path)
}

// whyIfUnusable says why a parsed binding is unusable ("" when it is usable).
func whyIfUnusable(worker, path string) string {
	if worker == unusableBinding {
		return path + " is not a session binding (not JSON, or it names no worker)"
	}
	return ""
}

// parseBinding reads a binding file's worker and session ids: unusableBinding
// for anything that is not JSON naming a worker.
func parseBinding(b []byte) (worker, session string) {
	var binding struct {
		WorkerID  string `json:"workerId"`
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(b, &binding) != nil || binding.WorkerID == "" {
		return unusableBinding, ""
	}
	return binding.WorkerID, binding.SessionID
}
