package resete2e

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ConfigHome is a throwaway agent config directory and settings home for one run (cli#4579 re-gate, condition 2). The clause
// and hook cases install an instructions file and a hook into it, so they can never touch the operator's real CLAUDE.md,
// AGENTS.md or settings.
type ConfigHome struct{ Root string }

// NewConfigHome makes a fresh home inside the scratch root.
func NewConfigHome(scratchRoot string) (*ConfigHome, error) {
	if scratchRoot == "" || !filepath.IsAbs(scratchRoot) || filepath.Clean(scratchRoot) == string(filepath.Separator) {
		return nil, fmt.Errorf("%s: no scratch root for a throwaway config home", ReasonNotDisposable)
	}
	root, err := os.MkdirTemp(scratchRoot, "home-")
	if err != nil {
		return nil, err
	}
	for _, d := range []string{"claude", "codex", "xdg"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o700); err != nil {
			_ = os.RemoveAll(root)
			return nil, err
		}
	}
	return &ConfigHome{Root: root}, nil
}

// Env is what points each agent at the throwaway home.
func (h *ConfigHome) Env() []string {
	return []string{
		"CLAUDE_CONFIG_DIR=" + filepath.Join(h.Root, "claude"),
		"CODEX_HOME=" + filepath.Join(h.Root, "codex"),
		// The person's amalit login (auth.json) lives under XDG_CONFIG_HOME; the worker session's own credential lives under
		// XDG_STATE_HOME, which is not redirected. So the agent sees a config home that holds no credential (Xan, #223102).
		"XDG_CONFIG_HOME=" + filepath.Join(h.Root, "xdg"),
		"RESET_E2E_CONFIG_HOME=" + h.Root,
	}
}

// Cleanup removes the home.
func (h *ConfigHome) Cleanup() { _ = os.RemoveAll(h.Root) }

// RealConfigPaths are the operator's own instruction and settings files a run must leave byte-identical.
func RealConfigPaths(home string) []string {
	return []string{
		filepath.Join(home, ".claude", "CLAUDE.md"),
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(home, ".claude", "settings.local.json"),
		filepath.Join(home, ".claude.json"),
		filepath.Join(home, ".codex", "AGENTS.md"),
		filepath.Join(home, ".codex", "config.toml"),
		filepath.Join(home, ".codex", "hooks.json"),
		filepath.Join(home, ".config", "amalit", "auth.json"),
		filepath.Join(home, ".config", "amalit", "config.toml"),
	}
}

// Snapshot is the digest of each watched file; a file that does not exist is "absent".
type Snapshot map[string]string

func digest(path string) string {
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "absent"
	case err != nil:
		return "unreadable"
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SnapshotFiles records the files as they are now.
func SnapshotFiles(paths []string) (Snapshot, error) {
	s := Snapshot{}
	for _, p := range paths {
		s[p] = digest(p)
	}
	return s, nil
}

// Changed lists the watched files that differ from the snapshot now.
func (s Snapshot) Changed(paths []string) []string {
	var out []string
	for _, p := range paths {
		if was, ok := s[p]; ok && digest(p) != was {
			out = append(out, p)
		}
	}
	return out
}

// CollectVersions asks each tool for its version. A tool that is not there is recorded "absent".
func CollectVersions(run func(name string, args ...string) (string, error)) Versions {
	v := Versions{}
	for _, t := range []string{"claude", "codex", "orca", "amalit"} {
		out, err := run(t, "--version")
		line := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
		if err != nil || line == "" {
			line = "absent"
		}
		v[t] = line
	}
	return v
}

// State is what a host keeps between runs: the versions last seen, and the model-using runs of the day.
type State struct {
	Versions Versions `json:"versions,omitempty"`
	Day      string   `json:"day,omitempty"`
	Used     int      `json:"used,omitempty"`
}

// Allow counts one model-using run for the UTC day of now and says whether it is within cap. A cap of 0 sets none.
func (s *State) Allow(now time.Time, cap int) bool {
	if cap <= 0 {
		return true
	}
	day := now.UTC().Format("2006-01-02")
	if s.Day != day {
		s.Day, s.Used = day, 0
	}
	if s.Used >= cap {
		return false
	}
	s.Used++
	return true
}

// LoadState reads the state file; a missing one is an empty state.
func LoadState(path string) (State, error) {
	var s State
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// SaveState writes the state file through a temporary file.
func SaveState(path string, s State) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
