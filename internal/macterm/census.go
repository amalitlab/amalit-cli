package macterm

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Proc is one row of the process table.
type Proc struct {
	PID, PPID int
	TTY       string // "/dev/ttys005", "" when the process has none
	Start     string // the start time as `ps` prints it, so a reused pid never matches
	Command   string // the executable and its arguments
}

// Agent is a process that is a known agent, with where it runs.
type Agent struct {
	PID    int
	TTY    string
	Start  string
	Family string // "claude" or "codex"; "" when the caller named the pid without a known name
	Cwd    string
}

// Census reads the process table. A seam: tests stand in for it; the real one runs `ps` and `lsof`.
type Census interface {
	// Agents are the agent processes that have a tty.
	Agents(ctx context.Context) ([]Agent, error)
	// Procs is the whole table (for the ancestor walk).
	Procs(ctx context.Context) ([]Proc, error)
}

// FamilyOf names the agent an executable is: "claude", "codex" or "".
func FamilyOf(command string) string {
	exe, _, _ := strings.Cut(strings.TrimSpace(command), " ")
	switch filepath.Base(exe) {
	case "claude":
		return "claude"
	case "codex":
		return "codex"
	}
	return ""
}

// ExecCensus is the real census.
type ExecCensus struct{}

func run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output() // #nosec G204 -- fixed binaries and arguments
	return string(out), err
}

// parsePS reads `ps -axo pid=,ppid=,tty=,lstart=,command=`. lstart is five words ("Tue Jan  2 15:04:05 2027").
func parsePS(out string) []Proc {
	var procs []Proc
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		if len(f) < 9 {
			continue
		}
		pid, e1 := strconv.Atoi(f[0])
		ppid, e2 := strconv.Atoi(f[1])
		if e1 != nil || e2 != nil {
			continue
		}
		tty := ""
		if f[2] != "??" && f[2] != "?" && f[2] != "-" {
			tty = "/dev/" + strings.TrimPrefix(f[2], "/dev/")
		}
		procs = append(procs, Proc{PID: pid, PPID: ppid, TTY: tty, Start: strings.Join(f[3:8], " "), Command: strings.Join(f[8:], " ")})
	}
	return procs
}

func (ExecCensus) Procs(ctx context.Context) ([]Proc, error) {
	out, err := run(ctx, "ps", "-axo", "pid=,ppid=,tty=,lstart=,command=")
	if err != nil {
		return nil, err
	}
	return parsePS(out), nil
}

var cwdCache = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

// cwdOf is the process's working directory, read once per process (pid and start time): an agent's own directory does
// not change, and a list runs every poll cycle.
func cwdOf(ctx context.Context, pid int, start string) string {
	key := strconv.Itoa(pid) + "|" + start
	cwdCache.Lock()
	v, ok := cwdCache.m[key]
	cwdCache.Unlock()
	if ok {
		return v
	}
	v = lsofCwd(ctx, pid)
	if v != "" {
		cwdCache.Lock()
		if len(cwdCache.m) > 256 {
			cwdCache.m = map[string]string{}
		}
		cwdCache.m[key] = v
		cwdCache.Unlock()
	}
	return v
}

func lsofCwd(ctx context.Context, pid int) string {
	out, err := run(ctx, "lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn")
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(ln, "n"); ok {
			return p
		}
	}
	return ""
}

func (c ExecCensus) Agents(ctx context.Context) ([]Agent, error) {
	procs, err := c.Procs(ctx)
	if err != nil {
		return nil, err
	}
	var out []Agent
	for _, p := range procs {
		if fam := FamilyOf(p.Command); fam != "" && p.TTY != "" {
			out = append(out, Agent{PID: p.PID, TTY: p.TTY, Start: p.Start, Family: fam, Cwd: cwdOf(ctx, p.PID, p.Start)})
		}
	}
	return out, nil
}

// Target is the terminal an agent runs in, found from the process that asks.
type Target struct {
	App      App
	AgentPID int
	TTY      string
	Family   string
}

// exeOf is the executable of a command line: everything before the first " -" (an option) or " /" (a path argument). A
// path with spaces inside a name is kept whole; a program named only inside an argument is not the executable.
func exeOf(command string) string {
	c := strings.TrimSpace(command)
	cut := len(c)
	for _, sep := range []string{" -", " /"} {
		if i := strings.Index(c, sep); i >= 0 && i < cut {
			cut = i
		}
	}
	return c[:cut]
}

// AppOf names the terminal app an executable belongs to: "" for any other. It reads the executable, never an argument.
func AppOf(command string) App {
	exe := exeOf(command)
	switch {
	case strings.HasPrefix(exe, "/") && strings.Contains(exe, "/Terminal.app/Contents/MacOS/"):
		return Terminal
	case strings.HasPrefix(exe, "/") && (strings.Contains(exe, "/iTerm.app/Contents/MacOS/") || strings.Contains(filepath.Base(exe), "iTermServer")):
		return ITerm2
	}
	return ""
}

// FindTarget walks up from pid to the agent (the nearest ancestor that is a known agent with a tty) and on to the
// terminal app it runs in. ok is false when there is no agent above it, or the app is neither Terminal.app nor
// iTerm2 (Orca's own app is neither, so an Orca-run agent is never this path's). It reads the process table and nothing else.
func FindTarget(procs []Proc, pid int) (Target, bool) {
	by := map[int]Proc{}
	for _, p := range procs {
		by[p.PID] = p
	}
	var t Target
	seen := map[int]bool{}
	for cur, ok := by[pid]; ok && !seen[cur.PID] && cur.PID > 1; cur, ok = by[cur.PPID] {
		seen[cur.PID] = true
		if t.AgentPID == 0 {
			if fam := FamilyOf(cur.Command); fam != "" && cur.TTY != "" {
				t.AgentPID, t.TTY, t.Family = cur.PID, cur.TTY, fam
			}
			continue
		}
		if app := AppOf(cur.Command); app != "" {
			t.App = app
			return t, true
		}
	}
	return Target{}, false
}
