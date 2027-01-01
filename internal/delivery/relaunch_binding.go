package delivery

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
)

// LaunchBindingIdentity is a complete local binding, required for relaunch.
// Older incomplete bindings remain usable by legacy readers but prove nothing
// for a new process launch. Reading it never refreshes or rewrites a session.
type LaunchBindingIdentity struct {
	WorkerID  string `json:"workerId"`
	SessionID string `json:"sessionId"`
	AppID     string `json:"appId"`
	Server    string `json:"server"`
	Usable    bool   `json:"-"`
	// NotTrusted is why the binding was found and not believed (a link, a FIFO, another owner with both uids, a loose mode): a
	// relaunch refuses with it, never reads it as no binding (cli#4771).
	NotTrusted string `json:"-"`
}

func WorktreeBindingIdentity(worktree string) LaunchBindingIdentity {
	dir, state := bindingDir(worktree)
	switch state {
	case bindingDirPlain:
		dir = filepath.Join(worktree, plainCacheName)
	case bindingDirGit:
	case bindingDirUnusable:
		// A .git pointer that cannot be read (a FIFO, oversize, unreadable) is found and not believed: never no binding, so a
		// move does not take the directory as free (cli#4771).
		return LaunchBindingIdentity{NotTrusted: filepath.Join(worktree, ".git") + " cannot be read as a binding location (not a regular, readable, bounded file or directory)"}
	default:
		return LaunchBindingIdentity{}
	}
	var raw []byte
	var err error
	if state == bindingDirPlain {
		raw, err = cacheReader.ReadPlain(dir, bindingFileName, true, maxTerminalRecord)
	} else {
		raw, err = cacheReader.ReadGitFile(filepath.Join(dir, bindingFileName), maxTerminalRecord)
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return LaunchBindingIdentity{}
		}
		return LaunchBindingIdentity{NotTrusted: err.Error()}
	}
	var b LaunchBindingIdentity
	if json.Unmarshal(raw, &b) != nil {
		return LaunchBindingIdentity{NotTrusted: filepath.Join(dir, bindingFileName) + " is not a readable binding (not valid JSON)"}
	}
	b.Usable = b.WorkerID != "" && b.SessionID != "" && b.AppID != "" && b.Server != ""
	return b
}
