package piihook

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
)

// Call is all the hook keeps of one tool call: the harness's own session id,
// the directory relative paths start from, the tool, and the paths it names.
// No other argument leaves ParseCall.
type Call struct {
	SessionID string
	Cwd       string
	Tool      string
	Paths     []string
}

// pathInput is the tool input that names a file, by tool. A tool that is not
// here names none, whatever its arguments are called: an MCP tool's `path` may
// be anything. A shell command is not matched (documented as not covered), but
// for shellPatch.
var pathInput = map[string]map[string]string{
	"claude": {"Read": "file_path", "Edit": "file_path", "Write": "file_path", "MultiEdit": "file_path", "NotebookEdit": "notebook_path"},
	"codex":  {"view_image": "path"},
}

// patchTool is Codex's file edit; its one input is the patch text. A model
// without that tool edits by running it through the shell, which Codex reports
// as a Bash call (measured, codex-cli 0.174.0 with gpt-6.3-astra). shellPatch is
// that one form, the only shell command whose text is read: an optional cd, then
// apply_patch with a here-document.
const patchTool = "apply_patch"

var shellPatch = regexp.MustCompile(`^\s*(?:cd\s+('[^']*'|"[^"$\x60\\]*"|[^\s'"$\x60\\;&|]+)\s*&&\s*)?(?:apply_patch|applypatch)\s*<<`)

// ParseCall reads a pre-tool payload of harness tool ("claude" or "codex").
func ParseCall(tool string, payload []byte) (Call, error) {
	var in struct {
		SessionID string          `json:"session_id"`
		Cwd       string          `json:"cwd"`
		ToolName  string          `json:"tool_name"`
		ToolInput json.RawMessage `json:"tool_input"`
	}
	// The decoder's error can quote the payload, so it is not passed on.
	if json.Unmarshal(payload, &in) != nil || in.ToolName == "" {
		return Call{}, errors.New("the payload is not a pre-tool call")
	}
	c := Call{SessionID: in.SessionID, Cwd: in.Cwd, Tool: in.ToolName}
	key := pathInput[tool][in.ToolName]
	patch := tool == "codex" && in.ToolName == patchTool
	shell := tool == "codex" && in.ToolName == "Bash"
	if patch || shell {
		key = "command"
	}
	if key == "" {
		return c, nil
	}
	var input map[string]json.RawMessage
	var value string
	if json.Unmarshal(in.ToolInput, &input) != nil || json.Unmarshal(input[key], &value) != nil || strings.TrimSpace(value) == "" {
		return c, nil
	}
	switch {
	case shell:
		m := shellPatch.FindStringSubmatch(value)
		if m == nil {
			return c, nil
		}
		c.Paths = patchPaths(value)
		if dir := strings.Trim(m[1], `'"`); dir != "" {
			for i, p := range c.Paths {
				if !filepath.IsAbs(p) {
					c.Paths[i] = filepath.Join(dir, p)
				}
			}
		}
	case patch:
		c.Paths = patchPaths(value)
	default:
		c.Paths = []string{value}
	}
	return c, nil
}

// patchPaths are the files a Codex patch names in its headers. Codex trims a
// header before it reads it, so an indented one counts (measured, codex-cli
// 0.174.0). A content line starts with +, - or, in an update, a space. A shell
// command can hold other text around the patch, which is never read as a path.
func patchPaths(patch string) (paths []string) {
	in, update := false, false
	lines := strings.Split(patch, "\n")
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		switch {
		case !in:
			in, update = line == "*** Begin Patch", false
			continue
		case line == "*** End Patch" && (!update || raw[0] != ' ' || patchEndsAt(lines[i+1:])):
			in = false
			continue
		case update && strings.HasPrefix(raw, " "):
			continue
		}
		for _, header := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "} {
			if p, ok := strings.CutPrefix(line, header); ok {
				update = header == "*** Update File: " || header == "*** Move to: "
				if p = strings.TrimSpace(p); p != "" {
					paths = append(paths, p)
				}
			}
		}
	}
	return paths
}

// patchEndsAt tells an indented end line from content that reads like one: the
// patch is over when what follows it is not a line a patch can hold.
func patchEndsAt(rest []string) bool {
	return len(rest) == 0 || rest[0] != "" && !strings.ContainsRune(" +-@*\t\r", rune(rest[0][0]))
}
