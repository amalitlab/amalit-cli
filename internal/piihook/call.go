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
// apply_patch with a here-document, once or several times in a row. Its last
// group is what else is on that line.
const patchTool = "apply_patch"

var shellPatch = regexp.MustCompile(`^\s*(?:cd\s+('[^']*'|"[^"$\x60\\]*"|[^\s'"$\x60\\;&|]+)\s*&&\s*)?(?:apply_patch|applypatch)\s*` +
	`<<(-?)[ \t]*(?:'([^'\n]+)'|"([^"\n]+)"|\\?([\w.-]+))([^<\n]*)\n`)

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
		c.Paths = shellPatchPaths(value)
	case patch:
		c.Paths = patchPaths(value)
	default:
		c.Paths = []string{value}
	}
	return c, nil
}

// shellPatchPaths are the files that the patches of a shellPatch command name.
// Only the body of apply_patch's own here-document is read as a patch. Anything
// else on its line may change the directory, so no later patch is read then.
func shellPatchPaths(command string) (paths []string) {
	dir := ""
	for {
		m := shellPatch.FindStringSubmatch(command)
		if m == nil {
			return paths
		}
		if cd := strings.Trim(m[1], `'"`); filepath.IsAbs(cd) {
			dir = cd
		} else {
			dir = filepath.Join(dir, cd)
		}
		var body string
		body, command = hereDocument(command[len(m[0]):], m[3]+m[4]+m[5], m[2] != "")
		for _, p := range patchPaths(body) {
			if !filepath.IsAbs(p) {
				p = filepath.Join(dir, p)
			}
			paths = append(paths, p)
		}
		if strings.TrimSpace(m[6]) != "" {
			return paths
		}
	}
}

// hereDocument splits text at the line that is end, as a shell does: tabs (<<-)
// drops leading tabs, and without that line the document is all of text.
func hereDocument(text, end string, tabs bool) (body, rest string) {
	var b strings.Builder
	for text != "" {
		var line string
		line, text, _ = strings.Cut(text, "\n")
		if tabs {
			line = strings.TrimLeft(line, "\t")
		}
		if line == end {
			return b.String(), text
		}
		b.WriteString(line + "\n")
	}
	return b.String(), ""
}

// patchPaths are the files a Codex patch names in its headers. It follows
// Codex's own reading (measured, codex-cli 0.174.0). The trimmed text must begin
// and end the patch, or Codex refuses it whole and it names no file. A header is
// trimmed too, so an indented one counts. A content line starts with +, - or,
// in an update, a space.
func patchPaths(patch string) (paths []string) {
	lines := strings.Split(strings.TrimSpace(patch), "\n")
	last := len(lines) - 1
	// Codex also takes a patch that is still wrapped in its here-document.
	switch lines[0] {
	case "<<EOF", "<<'EOF'", `<<"EOF"`:
		if last > 1 && strings.HasSuffix(lines[last], "EOF") {
			lines, last = lines[1:last], last-2
		}
	}
	if strings.TrimSpace(lines[0]) != patchBegin || strings.TrimSpace(lines[last]) != patchEnd {
		return nil
	}
	update := false
	for _, raw := range lines[1:last] {
		if update && strings.HasPrefix(raw, " ") {
			continue
		}
		line := strings.TrimSpace(raw)
		if line == patchEnd {
			return nil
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

const (
	patchBegin = "*** Begin Patch"
	patchEnd   = "*** End Patch"
)
