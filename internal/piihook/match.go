package piihook

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// MatchPath reports whether a PATH entry of an App's list matches path, which
// is relative to the worktree root or absolute outside it (see PathOf). The
// dialect is hadron-server's (listPatterns.ts, #6321), and both halves test the
// same table: `*` is any run within one segment, `**` any number of whole
// segments, `?` one character; case-sensitive, nothing else is special. A
// pattern that starts with `/` matches absolute paths only.
func MatchPath(pattern, path string) bool {
	segs := strings.Split(path, "/")
	// reach[i]: the pattern so far matches the first i segments.
	reach := make([]bool, len(segs)+1)
	reach[0] = true
	for _, p := range strings.Split(pattern, "/") {
		next := make([]bool, len(reach))
		for i, ok := range reach {
			switch {
			case p == "**":
				next[i] = ok || i > 0 && next[i-1]
			case i > 0 && reach[i-1]:
				next[i] = matchSegment(p, segs[i-1])
			}
		}
		reach = next
	}
	return reach[len(segs)]
}

// matchSegment matches one segment. The empty segment before an absolute
// path's first `/` is matched by the empty pattern segment only: `*/a` is not
// an absolute pattern.
func matchSegment(pattern, seg string) bool {
	if seg == "" {
		return pattern == ""
	}
	p, s := []rune(pattern), []rune(seg)
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case pi < len(p) && (p[pi] == '?' || p[pi] == s[si]):
			pi++
			si++
		case star >= 0:
			mark++
			pi, si = star+1, mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// PathOf is the string a row holds for a path as the tool call wrote it:
// relative to the worktree root when it is inside, absolute and normalized when
// it is outside, `/`-separated. Only the spelling is normalized. A symlink
// inside the worktree is not followed, so a link to a listed file is judged by
// the link's own path.
func PathOf(root, cwd, path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	path = filepath.Clean(path)
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	// The call may spell the root itself differently (/tmp and /private/tmp on
	// macOS, a symlinked home): the outermost directory that IS the root counts.
	if rootInfo, err := os.Stat(root); err == nil {
		var above []string
		for d := path; ; d = filepath.Dir(d) {
			above = append(above, d)
			if filepath.Dir(d) == d {
				break
			}
		}
		for _, d := range slices.Backward(above) {
			fi, err := os.Stat(d)
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			if err == nil && os.SameFile(fi, rootInfo) {
				if rel, err := filepath.Rel(d, path); err == nil {
					return filepath.ToSlash(rel)
				}
			}
		}
	}
	return filepath.ToSlash(path)
}

// SameTool reports whether a TOOL entry names the tool a call used. Exact
// names match, and so do the two spellings of one Hadron tool: the server
// renamed hadron_X to amalit_X (amalit-server#7715, step 4 of the rename epic #4534) and a stored entry can
// carry either, while a client calls whichever its host serves. The prefix is
// read at the start of the name or after the last "__", which covers the MCP
// form mcp__<server>__hadron_X.
func SameTool(entry, tool string) bool {
	return entry == tool || toolKey(entry) == toolKey(tool)
}

func toolKey(name string) string {
	head, base := "", name
	if i := strings.LastIndex(name, "__"); i >= 0 {
		head, base = name[:i+2], name[i+2:]
	}
	if rest, ok := strings.CutPrefix(base, "hadron_"); ok {
		base = "amalit_" + rest
	}
	return head + base
}

// Entry is one entry of an App's list.
type Entry struct {
	Kind    string `json:"kind"` // PATH or TOOL
	Pattern string `json:"pattern"`
}

// List is an App's list at one revision. Revision 0 means the App has none.
type List struct {
	Revision int     `json:"revision"`
	Entries  []Entry `json:"entries"`
}

// paths are the paths of c to record under l, and whether there is anything to
// record at all: a listed tool that names no path is recorded without one. A
// call that names several files gives one path each, once. unchecked is how many
// it did not get to before ctx ended.
func (l List) paths(ctx context.Context, c Call, pathOf func(string) string) (paths []string, record bool, unchecked int) {
	tool := slices.ContainsFunc(l.Entries, func(e Entry) bool { return e.Kind == "TOOL" && SameTool(e.Pattern, c.Tool) })
	for i, raw := range c.Paths {
		if ctx.Err() != nil {
			unchecked = len(c.Paths) - i
			break
		}
		p := pathOf(raw)
		listed := tool || slices.ContainsFunc(l.Entries, func(e Entry) bool { return e.Kind == "PATH" && MatchPath(e.Pattern, p) })
		if listed && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths, tool || len(paths) > 0, unchecked
}
