//go:build linux

package hostpoller

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// cli#3752, the real /proc scan: an interactive bash on a pty of its own, as
// Orca opens one beside a worktree. Each case states what the start scan
// (occupiedForStart) and the remove scan (occupied) say about it.

type ptyOutput struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *ptyOutput) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(b)
}

func (o *ptyOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// shellOnPTY starts bash with argv[1:] in dir on a fresh pty and waits until
// it has printed its prompt and answered a command (idle, at its prompt).
func shellOnPTY(t *testing.T, dir string, args ...string) (*exec.Cmd, *os.File, *ptyOutput) {
	t.Helper()
	c, master, out := spawnOnPTY(t, dir, args...)
	typeAndWait(t, master, out, "echo ready-$((1+1))", "ready-2")
	return c, master, out
}

// spawnOnPTY starts bash on a fresh pty without waiting for it.
func spawnOnPTY(t *testing.T, dir string, args ...string) (*exec.Cmd, *os.File, *ptyOutput) {
	t.Helper()
	requireProc(t, procRoot)
	master, slave, err := openPTY()
	if err != nil {
		t.Skipf("no pty here: %v", err)
	}
	c := exec.Command("bash", args...)
	c.Dir = dir
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "TERM=dumb"}
	c.Stdin, c.Stdout, c.Stderr = slave, slave, slave
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	_ = slave.Close()
	out := &ptyOutput{}
	go func() { _, _ = io.Copy(out, master) }()
	t.Cleanup(func() {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		_ = c.Wait()
		_ = master.Close()
	})
	return c, master, out
}

func typeAndWait(t *testing.T, master *os.File, out *ptyOutput, line, want string) {
	t.Helper()
	if _, err := master.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "output "+want, func() bool { return strings.Contains(out.String(), want) })
}

func hasChild(pid int) bool {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			if ppid, _, ok := procStat(n); ok && ppid == pid {
				return true
			}
		}
	}
	return false
}

func orcaRcfile(t *testing.T) string {
	t.Helper()
	rc := filepath.Join(t.TempDir(), "shell-wrappers", "bf2baf02ac7f3ea4", "shell-ready", "bash", "rcfile")
	if err := os.MkdirAll(filepath.Dir(rc), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rc, []byte("PS1='$ '\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return rc
}

func workTree(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestStartScanIgnoresOnlyAnIdleOrcaShell3752(t *testing.T) {
	t.Run("idle Orca shell: start ignores it, remove still sees it", func(t *testing.T) {
		tree := workTree(t)
		c, _, _ := shellOnPTY(t, tree, "--rcfile", orcaRcfile(t))
		if got, err := occupiedForStart(tree); err != nil || got != "" {
			t.Errorf("start scan = %q, %v; an idle Orca shell must not occupy the tree", got, err)
		}
		if got, err := occupied(tree); err != nil || !strings.Contains(got, fmt.Sprintf("pid %d,", c.Process.Pid)) {
			t.Errorf("remove scan = %q, %v; worktree.remove must still see the shell", got, err)
		}
	})
	t.Run("a foreground child refuses", func(t *testing.T) {
		tree := workTree(t)
		c, master, _ := shellOnPTY(t, tree, "--rcfile", orcaRcfile(t))
		// The child leaves the tree, so only the shell can be the occupant.
		if _, err := master.WriteString("(cd / && exec sleep 300)\n"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the child", func() bool { return hasChild(c.Process.Pid) })
		if got, _ := occupiedForStart(tree); !strings.Contains(got, fmt.Sprintf("pid %d,", c.Process.Pid)) {
			t.Errorf("a shell running a foreground child must refuse the start, got %q", got)
		}
	})
	t.Run("a background child refuses", func(t *testing.T) {
		tree := workTree(t)
		c, master, out := shellOnPTY(t, tree, "--rcfile", orcaRcfile(t))
		typeAndWait(t, master, out, "(cd / && exec sleep 300) & echo bg-$((2+2))", "bg-4")
		waitFor(t, "the child", func() bool { return hasChild(c.Process.Pid) })
		if got, _ := occupiedForStart(tree); !strings.Contains(got, fmt.Sprintf("pid %d,", c.Process.Pid)) {
			t.Errorf("a shell with a background job must refuse the start, got %q", got)
		}
	})
	t.Run("a non-interactive command on a terminal refuses", func(t *testing.T) {
		tree := workTree(t)
		c, _, _ := spawnOnPTY(t, tree, "--rcfile", orcaRcfile(t), "-c", "read -rsn1")
		waitFor(t, "the shell", func() bool { got, _ := occupied(tree); return got != "" })
		if got, _ := occupiedForStart(tree); !strings.Contains(got, fmt.Sprintf("pid %d,", c.Process.Pid)) {
			t.Errorf("a non-interactive shell is not an idle prompt and must refuse, got %q", got)
		}
	})
	t.Run("a shell that is not Orca's refuses", func(t *testing.T) {
		tree := workTree(t)
		c, _, _ := shellOnPTY(t, tree, "--norc", "--noprofile", "-i")
		if got, _ := occupiedForStart(tree); !strings.Contains(got, fmt.Sprintf("pid %d,", c.Process.Pid)) {
			t.Errorf("a human's own idle shell must still refuse the start, got %q", got)
		}
	})
	t.Run("an rcfile outside Orca's wrapper directory refuses", func(t *testing.T) {
		tree := workTree(t)
		rc := filepath.Join(t.TempDir(), "rcfile")
		if err := os.WriteFile(rc, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		c, _, _ := shellOnPTY(t, tree, "--rcfile", rc)
		if got, _ := occupiedForStart(tree); !strings.Contains(got, fmt.Sprintf("pid %d,", c.Process.Pid)) {
			t.Errorf("only Orca's wrapper rcfile counts; got %q", got)
		}
	})
	t.Run("an Orca-argv shell with no terminal refuses", func(t *testing.T) {
		requireProc(t, procRoot)
		tree := workTree(t)
		// bash reading a script from a pipe nobody writes to: Orca's argv, no
		// child, no controlling terminal, so not "the foreground of a terminal".
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		c := exec.Command("bash", "--rcfile", orcaRcfile(t))
		c.Dir = tree
		c.Stdin = r
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		startFixture2078(t, c)
		var got string
		waitFor(t, "the shell", func() bool { got, _ = occupied(tree); return got != "" })
		if got, _ := occupiedForStart(tree); !strings.Contains(got, fmt.Sprintf("pid %d,", c.Process.Pid)) {
			t.Errorf("a shell with no terminal is not an idle terminal shell and must refuse, got %q", got)
		}
	})
	agentRefuses := func(t *testing.T, wantCut bool) {
		requireProc(t, procRoot)
		tree := workTree(t)
		c, bin := startAgentFixture3810(t, tree)
		var got string
		waitFor(t, "the agent", func() bool { got, _ = occupiedForStart(tree); return got != "" })
		if !namesOccupant4712(got, c.Process.Pid, bin) {
			t.Errorf("an agent process must refuse the start, got %q", got)
		}
		// The long case is only a pin if the command line really was cut: the line ends in the ellipsis.
		if wantCut && !strings.HasSuffix(got, "…") {
			t.Errorf("the long temp folder did not cut the command line (TMPDIR not in effect?), got %q", got)
		}
	}
	t.Run("an agent process refuses", func(t *testing.T) { agentRefuses(t, false) })
	// cli#4712: the occupant's command line is a bounded rendering (argvDisplayLimit), so a long temp folder cuts the
	// binary's path. The refusal must hold, and be judged, whatever TMPDIR is.
	t.Run("an agent process refuses under a long temp folder", func(t *testing.T) {
		// Not t.TempDir(): a test's temp root is fixed by its first call, and the fixture's folder must come
		// from the long TMPDIR set here.
		root, err := os.MkdirTemp("", "long4712")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		long := filepath.Join(root, strings.Repeat("d", 120), strings.Repeat("e", 60))
		if err := os.MkdirAll(long, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", long)
		agentRefuses(t, true)
	})
}

// namesOccupant4712 reports that a refusal line names the process pid running bin. The line is "pid N, <command line>"
// with the command line cut at argvDisplayLimit (backed off to a rune start, at most 3 bytes) and an ellipsis added.
// So either the line begins with the whole of bin, ending there or at an argument boundary (a sibling such as
// bin+"-evil" is not it), or bin is longer than the limit and the line is its cut: a start of bin of about
// argvDisplayLimit bytes, which is all production ever keeps of it.
func namesOccupant4712(line string, pid int, bin string) bool {
	rest, ok := strings.CutPrefix(line, fmt.Sprintf("pid %d, ", pid))
	if !ok {
		return false
	}
	if tail, ok := strings.CutPrefix(rest, bin); ok {
		return tail == "" || tail[0] == ' ' || strings.HasPrefix(tail, "…")
	}
	cut, ok := strings.CutSuffix(rest, "…")
	return ok && len(bin) > argvDisplayLimit && len(cut) >= argvDisplayLimit-3 && len(cut) <= argvDisplayLimit && strings.HasPrefix(bin, cut)
}

// The matcher itself: whole, cut, another pid, another binary, nothing.
func TestNamesOccupant4712(t *testing.T) {
	bin := "/tmp/" + strings.Repeat("x", 300) + "/claude"
	cut := "pid 7, " + bin[:argvDisplayLimit] + "…"
	for name, c := range map[string]struct {
		line string
		pid  int
		bin  string
		want bool
	}{
		"whole":          {"pid 7, /tmp/a/claude -test.run=x", 7, "/tmp/a/claude", true},
		"cut":            {cut, 7, bin, true},
		"another pid":    {"pid 8, /tmp/a/claude", 7, "/tmp/a/claude", false},
		"another binary": {"pid 7, /tmp/b/claude", 7, "/tmp/a/claude", false},
		"cut elsewhere":  {"pid 7, /usr/bin/" + strings.Repeat("y", 200) + "…", 7, bin, false},
		"nothing":        {"", 7, bin, false},
		"a sibling":      {"pid 7, /tmp/a/claude-evil -x", 7, "/tmp/a/claude", false},
		"cut too short":  {"pid 7, /tmp/…", 7, bin, false},
		"short bin cut":  {"pid 7, /tmp/a/cl…", 7, "/tmp/a/claude", false},
		"another cut":    {"pid 7, /usr/" + strings.Repeat("x", argvDisplayLimit-5) + "…", 7, bin, false},
		"rune back-off":  {"pid 7, " + bin[:argvDisplayLimit-3] + "…", 7, bin, true},
		"cut too long":   {"pid 7, " + bin[:argvDisplayLimit+5] + "…", 7, bin, false},
		"bare ellipsis":  {"pid 7, …", 7, bin, false},
	} {
		if got := namesOccupant4712(c.line, c.pid, c.bin); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

const agentFixtureEnv3810 = "HOSTPOLLER_AGENT_FIXTURE_3810"

// startAgentFixture3810 starts a long-lived process named claude in dir: this
// test binary under that name, running TestAgentFixtureProcess3810. Not a link
// to sleep, which may be a multicall binary that refuses the name (cli#3810).
// It returns once the process reports that it is running.
func startAgentFixture3810(t *testing.T, dir string) (*exec.Cmd, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink(self, bin); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(bin, "-test.run=^TestAgentFixtureProcess3810$")
	c.Dir = dir
	c.Env = append(os.Environ(), agentFixtureEnv3810+"=1")
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	startFixture2078(t, c)
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("the agent fixture did not start: %q, %v", line, err)
	}
	return c, bin
}

// Not a test: the body of the process startAgentFixture3810 starts.
func TestAgentFixtureProcess3810(t *testing.T) {
	if os.Getenv(agentFixtureEnv3810) != "1" {
		return
	}
	fmt.Println("ready")
	time.Sleep(5 * time.Minute) // the parent's cleanup kills it
}

// cli#3810: a multicall sleep (uutils) picks its function from the name it is
// run as, so a link to it named claude exits at once. The agent fixture must
// stay alive whatever `sleep` is on PATH.
func TestAgentFixtureOutlivesAMulticallSleep3810(t *testing.T) {
	requireProc(t, procRoot)
	shim := t.TempDir()
	script := "#!/bin/sh\n[ \"${0##*/}\" = sleep ] && exec /bin/sleep \"$@\"\nexit 1\n"
	if err := os.WriteFile(filepath.Join(shim, "sleep"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	tree := workTree(t)
	c, _ := startAgentFixture3810(t, tree)
	// Time for a fixture that is going to exit to have done it.
	time.Sleep(500 * time.Millisecond)
	if got, err := occupiedForStart(tree); err != nil || !strings.Contains(got, fmt.Sprintf("pid %d,", c.Process.Pid)) {
		t.Errorf("start scan = %q, %v; the agent fixture must still be running", got, err)
	}
}

// Childlessness must be PROVEN: a live process whose stat cannot be read is
// not evidence of "no child" (local P2 on #3757); only a process that has
// vanished is skipped.
func TestChildFreeFailsClosedOnAnUnreadableStat3752(t *testing.T) {
	read := func(m map[int]error, ppids map[int]int) func(int) (int, error) {
		return func(pid int) (int, error) { return ppids[pid], m[pid] }
	}
	pids := []int{10, 11, 12}
	if !childFree(10, pids, read(nil, map[int]int{11: 1, 12: 1})) {
		t.Error("unrelated processes leave the shell childless")
	}
	if childFree(10, pids, read(nil, map[int]int{11: 10, 12: 1})) {
		t.Error("a child must be seen")
	}
	if !childFree(10, pids, read(map[int]error{11: fmt.Errorf("gone: %w", os.ErrNotExist)}, map[int]int{12: 1})) {
		t.Error("a process that vanished is not a child")
	}
	if childFree(10, pids, read(map[int]error{11: syscall.EACCES}, map[int]int{12: 1})) {
		t.Error("an unreadable live process must fail closed")
	}
	if childFree(10, pids, read(map[int]error{11: fmt.Errorf("malformed stat")}, map[int]int{12: 1})) {
		t.Error("an unparsable stat must fail closed")
	}
}
