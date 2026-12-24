//go:build !windows

package team

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// amalit-cli#4173: a standing helper is told from a dead one by its pid AND a start token, the request follows the
// latest checkpoint, and reading, judging and writing the request happen under one lock.

const (
	cpOne = "hrn:node:o:m:checkpoints:2026-12-21-100000"
	cpTwo = "hrn:node:o:m:checkpoints:2026-12-21-100005"
)

type fakeHelpers4173 struct {
	starts atomic.Int32
	pid    int
	alive  map[int]bool
	token  map[int]string
	tokErr map[int]bool
	delay  time.Duration
}

// install stands in for the process table and the helper's start.
func (h *fakeHelpers4173) install(t *testing.T) {
	t.Helper()
	t.Cleanup(SetClearHelperStarterWithPidForTest(func(string, string) (int, error) {
		h.starts.Add(1)
		time.Sleep(h.delay)
		return h.pid, nil
	}))
	t.Cleanup(SetHelperProcessForTest(
		func(pid int) bool { return h.alive[pid] },
		func(pid int) (string, error) {
			if h.tokErr[pid] {
				return "", errors.New("no start token")
			}
			return h.token[pid], nil
		}))
}

func req4173(cp string, startedAgo time.Duration) clearRequest {
	return clearRequest{Version: 1, SessionID: "sess-1", WorkerID: "w", Checkpoint: cp, Handle: "term_c", Worktree: "/w", StartedAt: time.Now().Add(-startedAgo).UTC()}
}

func launch4173(t *testing.T, loc bindingLoc, req clearRequest) clearLaunch {
	t.Helper()
	return launchClear(context.Background(), loc, req, time.Now)
}

func stored4173(t *testing.T, loc bindingLoc) clearRequest {
	t.Helper()
	r, ok, err := readClearRequest(loc)
	if err != nil || !ok {
		t.Fatalf("a request stands: %v %v", ok, err)
	}
	return r
}

// The first launch records the helper's pid and start token in the request.
func TestLaunchRecordsTheHelpersPidAndStartToken4173(t *testing.T) {
	h := &fakeHelpers4173{pid: 4242, token: map[int]string{4242: "T1"}}
	h.install(t)
	loc := bindingLoc{dir: t.TempDir()}
	if got := launch4173(t, loc, req4173(cpOne, 0)); got != clearLaunched {
		t.Fatalf("the first reset launches: %v", got)
	}
	if r := stored4173(t, loc); r.HelperPid != 4242 || r.HelperStart != "T1" {
		t.Fatalf("the request names the helper process: %+v", r)
	}
}

// (a) A helper killed after its request was written: the next reset starts a new one at once.
func TestDeadHelperDoesNotBlockASecondReset4173(t *testing.T) {
	h := &fakeHelpers4173{pid: 4242, token: map[int]string{4242: "T1"}, alive: map[int]bool{}}
	h.install(t)
	loc := bindingLoc{dir: t.TempDir()}
	launch4173(t, loc, req4173(cpOne, 0))
	h.pid = 5555 // the second helper
	h.token[5555] = "T9"
	if got := launch4173(t, loc, req4173(cpTwo, 0)); got != clearLaunched || h.starts.Load() != 2 {
		t.Fatalf("a request whose pid is not running starts a new helper: %v, %d starts", got, h.starts.Load())
	}
	if r := stored4173(t, loc); r.Checkpoint != cpTwo || r.HelperPid != 5555 || r.HelperStart != "T9" {
		t.Fatalf("the request is rewritten for the new helper: %+v", r)
	}
}

// (b) A pid that is running but is another process (reused): the helper is dead.
func TestReusedPidReadsAsDead4173(t *testing.T) {
	h := &fakeHelpers4173{pid: 4242, token: map[int]string{4242: "T1"}, alive: map[int]bool{4242: true}}
	h.install(t)
	loc := bindingLoc{dir: t.TempDir()}
	launch4173(t, loc, req4173(cpOne, 0))
	h.token[4242] = "ANOTHER" // the pid now belongs to a different process
	h.pid = 6000
	h.token[6000] = "T2"
	if got := launch4173(t, loc, req4173(cpTwo, 0)); got != clearLaunched || h.starts.Load() != 2 {
		t.Fatalf("a reused pid is a dead helper: %v, %d starts", got, h.starts.Load())
	}
}

// (c) A live helper: no second one, and the request now names the checkpoint take-checkpoint will return.
func TestLiveHelperKeepsOneHelperAndTheRequestFollowsTheLatestCheckpoint4173(t *testing.T) {
	h := &fakeHelpers4173{pid: 4242, token: map[int]string{4242: "T1"}, alive: map[int]bool{4242: true}}
	h.install(t)
	loc := bindingLoc{dir: t.TempDir()}
	launch4173(t, loc, req4173(cpOne, 0))
	before := stored4173(t, loc)
	if got := launch4173(t, loc, req4173(cpTwo, 0)); got != clearStandingHelper || h.starts.Load() != 1 {
		t.Fatalf("a live helper stands: %v, %d starts", got, h.starts.Load())
	}
	r := stored4173(t, loc)
	if r.Checkpoint != cpTwo {
		t.Fatalf("the pending request names the second checkpoint: %+v", r)
	}
	if r.HelperPid != 4242 || r.HelperStart != "T1" || !r.StartedAt.Equal(before.StartedAt) || r.Handle != before.Handle {
		t.Fatalf("only the checkpoint moves: %+v vs %+v", r, before)
	}
	if st, _ := readResetStatus(loc); st.Outcome != resetPending || st.Checkpoint != cpTwo {
		t.Fatalf("--status names what take-checkpoint will return: %+v", st)
	}
}

// (e) Nothing proves the helper dead (no pid yet, no start token recorded, or the token cannot be read): the age
// rule of before, in both directions.
func TestWhenLivenessCannotBeShownTheAgeRuleStands4173(t *testing.T) {
	for name, c := range map[string]struct {
		prior   func(*fakeHelpers4173) clearRequest
		age     time.Duration
		want    clearLaunch
		starts  int32
		helpers func(*fakeHelpers4173)
	}{
		"no pid recorded, young": {
			prior: func(*fakeHelpers4173) clearRequest { return req4173(cpOne, time.Minute) }, age: 0, want: clearStandingHelper, starts: 0,
		},
		"no pid recorded, past the bound": {
			prior: func(*fakeHelpers4173) clearRequest { return req4173(cpOne, clearHelperDeadline+time.Minute) }, age: 0, want: clearLaunched, starts: 1,
		},
		"pid running, token unreadable now, young": {
			prior: func(*fakeHelpers4173) clearRequest {
				r := req4173(cpOne, time.Minute)
				r.HelperPid, r.HelperStart = 4242, "T1"
				return r
			},
			helpers: func(h *fakeHelpers4173) { h.alive[4242] = true; h.tokErr[4242] = true }, want: clearStandingHelper, starts: 0,
		},
		"pid running, no token recorded, young": {
			prior: func(*fakeHelpers4173) clearRequest {
				r := req4173(cpOne, time.Minute)
				r.HelperPid = 4242
				return r
			},
			helpers: func(h *fakeHelpers4173) { h.alive[4242] = true; h.token[4242] = "T1" }, want: clearStandingHelper, starts: 0,
		},
		"pid running with the right token, past the bound": {
			prior: func(*fakeHelpers4173) clearRequest {
				r := req4173(cpOne, clearHelperDeadline+time.Minute)
				r.HelperPid, r.HelperStart = 4242, "T1"
				return r
			},
			helpers: func(h *fakeHelpers4173) { h.alive[4242] = true; h.token[4242] = "T1" }, want: clearLaunched, starts: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := &fakeHelpers4173{pid: 7000, alive: map[int]bool{}, token: map[int]string{7000: "N"}, tokErr: map[int]bool{}}
			if c.helpers != nil {
				c.helpers(h)
			}
			h.install(t)
			loc := bindingLoc{dir: t.TempDir()}
			if err := writeClearRequest(loc, c.prior(h)); err != nil {
				t.Fatal(err)
			}
			if got := launch4173(t, loc, req4173(cpTwo, c.age)); got != c.want || h.starts.Load() != c.starts {
				t.Fatalf("got %v with %d starts, want %v with %d", got, h.starts.Load(), c.want, c.starts)
			}
		})
	}
}

// Never two helpers: reading the request, judging it and writing it are one step under the binding's lock.
func TestTwoResetsAtTheSameInstantStartOneHelper4173(t *testing.T) {
	h := &fakeHelpers4173{pid: 4242, token: map[int]string{4242: "T1"}, alive: map[int]bool{4242: true}, delay: 30 * time.Millisecond}
	h.install(t)
	loc := bindingLoc{dir: t.TempDir()}
	var wg sync.WaitGroup
	start := make(chan struct{})
	var launched atomic.Int32
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if launchClear(context.Background(), loc, req4173(cpOne+strconv.Itoa(i), 0), time.Now) == clearLaunched {
				launched.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if h.starts.Load() != 1 || launched.Load() != 1 {
		t.Fatalf("exactly one helper starts: %d starts, %d launched", h.starts.Load(), launched.Load())
	}
}

// A helper that cannot start leaves no request and a record.
func TestLaunchThatCannotStartLeavesARecordAndNoRequest4173(t *testing.T) {
	t.Cleanup(SetClearHelperStarterWithPidForTest(func(string, string) (int, error) { return 0, errors.New("no exec") }))
	loc := bindingLoc{dir: t.TempDir()}
	if got := launch4173(t, loc, req4173(cpOne, 0)); got != clearHelperNotStarted {
		t.Fatalf("got %v", got)
	}
	if _, ok, _ := readClearRequest(loc); ok {
		t.Fatal("no request is left")
	}
	if st, _ := readResetStatus(loc); st.Outcome != resetHelperNotStarted || st.Checkpoint != cpOne {
		t.Fatalf("the record says the helper was not started: %+v", st)
	}
}

// (d) The helper's final record names the checkpoint its request holds at the end, not the one it started with.
func TestHelpersFinalRecordNamesTheRequestsLatestCheckpoint4173(t *testing.T) {
	loc := bindingLoc{dir: t.TempDir()}
	own := req4173(cpTwo, 0)
	if err := writeClearRequest(loc, own); err != nil { // the parent moved it while the helper ran
		t.Fatal(err)
	}
	st := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: own.StartedAt, Outcome: resetCleared}
	if err := recordClearResult(loc)(st); err != nil {
		t.Fatal(err)
	}
	got, err := readResetStatus(loc)
	if err != nil || got.Outcome != resetCleared || got.Checkpoint != cpTwo {
		t.Fatalf("the record names the latest checkpoint: %+v %v", got, err)
	}
	if _, ok, _ := readClearRequest(loc); ok {
		t.Fatal("the request is gone")
	}
}

// The start token: field 22 of /proc/<pid>/stat on Linux, `ps -o lstart=` on macOS.
func TestStartTokenIsFieldTwentyTwoOfProcStat4173(t *testing.T) {
	dir := t.TempDir()
	// comm holds spaces and a parenthesis: the fields count from the LAST ")".
	fields := make([]string, 0, 50)
	for i := 3; i <= 52; i++ {
		fields = append(fields, "0")
	}
	fields[22-3] = "987654"
	mkStat(t, dir, 321, "321 (a b) c) S "+strings.Join(fields[1:], " "))
	got, err := startTokenFrom(321, dir, func(int) ([]byte, error) { t.Error("ps is the fallback only"); return nil, nil })
	if err != nil || got != "proc:987654" {
		t.Fatalf("field 22: %q %v", got, err)
	}
	if _, err := startTokenFrom(321, dir, nil); err != nil {
		t.Fatal(err)
	}
	mkStat(t, dir, 322, "322 (x) S 1 2")
	if _, err := startTokenFrom(322, dir, func(int) ([]byte, error) { return nil, nil }); err == nil {
		t.Error("a short stat line is unreadable, not a token")
	}
}

func TestStartTokenFallsBackToPsWhereThereIsNoProc4173(t *testing.T) {
	ps := func(pid int) ([]byte, error) {
		if pid != 77 {
			t.Errorf("ps asked about %d", pid)
		}
		return []byte("Sun Dec 20 05:44:43 2026\n"), nil
	}
	if got, err := startTokenFrom(77, t.TempDir(), ps); err != nil || got != "ps:Sun Dec 20 05:44:43 2026" {
		t.Fatalf("the ps form: %q %v", got, err)
	}
	if _, err := startTokenFrom(77, t.TempDir(), func(int) ([]byte, error) { return []byte("  \n"), nil }); err == nil {
		t.Error("ps printing nothing is unreadable")
	}
	if _, err := startTokenFrom(77, t.TempDir(), func(int) ([]byte, error) { return nil, errors.New("no ps") }); err == nil {
		t.Error("no ps is unreadable")
	}
}

func TestPidAliveSeesOwnProcessAndNotAnExitedOne4173(t *testing.T) {
	if !pidAlive(osGetpid()) {
		t.Error("this process runs")
	}
	if pidAlive(0) || pidAlive(-5) {
		t.Error("pid 0 and negative pids are never a helper")
	}
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Skip("no true(1)")
	}
	if pidAlive(cmd.Process.Pid) {
		t.Error("an exited and reaped process is not running")
	}
}

// Problem 3: a binding the helper cannot read leaves a record --status reports, not the previous reset's.
func TestUnreadableBindingLeavesAHelperNotStartedRecord4173(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(GitDirEnv, dir)
	if err := os.WriteFile(filepath.Join(dir, bindingFileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An earlier reset's record: it must not keep answering.
	loc := bindingLoc{dir: dir}
	if err := writeResetStatus(loc, resetStatus{Version: 1, SessionID: "old", Checkpoint: "hrn:node:old", Outcome: resetCleared}); err != nil {
		t.Fatal(err)
	}
	var errOut strings.Builder
	f := &cmdutil.Factory{IOStreams: &output.IOStreams{Out: io.Discard, ErrOut: &errOut}}
	node := cpOne
	calls := 0
	t.Cleanup(SetClearHelperStarterWithPidForTest(func(string, string) (int, error) { calls++; return 0, nil }))
	startClear(context.Background(), f, shedOptions{now: time.Now, clearHandle: "term_c"}, resetContextDTO{Node: &node}, nil)
	st, err := readResetStatus(loc)
	if err != nil || st.Outcome != resetHelperNotStarted || st.Checkpoint != cpOne {
		t.Fatalf("--status says the helper was not started, for this reset: %+v %v", st, err)
	}
	if calls != 0 || !strings.Contains(errOut.String(), "type /clear yourself") {
		t.Fatalf("no helper, and the agent is told to clear itself: calls %d, stderr %q", calls, errOut.String())
	}
}

// The start token is the same whatever the caller's time zone or locale: `ps -o lstart=` is local time in the
// locale's format, so a second reset run under another TZ must not read the live helper as dead.
func TestPsStartCommandRunsInAFixedLocaleAndZone4173(t *testing.T) {
	t.Setenv("TZ", "Asia/Tokyo")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	cmd := psStartCommand(1234)
	env := map[string]string{}
	for _, kv := range cmd.Env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v // the last value wins, as exec does
	}
	if env["TZ"] != "UTC" || env["LC_ALL"] != "C" {
		t.Fatalf("ps runs with TZ=UTC and LC_ALL=C whatever the caller has; got TZ=%q LC_ALL=%q", env["TZ"], env["LC_ALL"])
	}
	if got := strings.Join(cmd.Args, " "); got != "ps -o lstart= -p 1234" {
		t.Fatalf("the command is fixed: %q", got)
	}
}

// A refusal must not claim the pending clear takes this checkpoint when the request could not be moved.
func TestStandingHelperWhoseRequestCannotBeMovedSaysSo4173(t *testing.T) {
	h := &fakeHelpers4173{pid: 4242, token: map[int]string{4242: "T1"}, alive: map[int]bool{4242: true}}
	h.install(t)
	loc := bindingLoc{dir: t.TempDir()}
	launch4173(t, loc, req4173(cpOne, 0))
	if err := os.Chmod(loc.dir, 0o500); err != nil { // the rewrite of the request fails; the lock file already exists
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(loc.dir, 0o700) })
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}
	if got := launch4173(t, loc, req4173(cpTwo, 0)); got != clearStandingHelperUnmoved {
		t.Fatalf("a failed move is not reported as a moved one: %v", got)
	}
}

// Item 3 of #4219: a helper that outlived its deadline must not adopt the checkpoint of, or remove the request of, a
// newer helper. The request is this helper's when it has the helper's session and start time.
func TestHelperRecordLeavesAnotherHelpersRequestAlone4219(t *testing.T) {
	for name, mut := range map[string]func(*clearRequest){
		"another start time": func(r *clearRequest) { r.StartedAt = r.StartedAt.Add(time.Hour) },
		"another session":    func(r *clearRequest) { r.SessionID = "sess-2" },
	} {
		t.Run(name, func(t *testing.T) {
			loc := bindingLoc{dir: t.TempDir()}
			mine := req4173(cpOne, time.Minute)
			newer := mine
			newer.Checkpoint = cpTwo
			mut(&newer)
			if err := writeClearRequest(loc, newer); err != nil {
				t.Fatal(err)
			}
			st := resetStatus{Version: 1, SessionID: mine.SessionID, Checkpoint: cpOne, StartedAt: mine.StartedAt, Outcome: resetTimeout}
			if err := recordClearResult(loc)(st); err != nil {
				t.Fatal(err)
			}
			if r, ok, _ := readClearRequest(loc); !ok || r.Checkpoint != cpTwo {
				t.Fatalf("the newer helper's request stands untouched: %+v %v", r, ok)
			}
			if got, _ := readResetStatus(loc); got.Outcome != resetPending || got.Checkpoint != cpTwo {
				t.Fatalf("--status still answers for the newer request: %+v", got)
			}
		})
	}
}

// Item 4 of #4219: a helper that has exited but is not yet reaped (a zombie; a container with no init that reaps) is
// not running. Linux reads the state from /proc/<pid>/stat.
func TestZombieHelperIsNotAlive4219(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc")
	}
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Skip("no sh")
	}
	defer func() { _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) { // the child exits at once and stays a zombie until Wait
		if raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && procStateOf(string(raw)) == 'Z' {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pidAlive(pid) {
		t.Fatal("an exited, unreaped process is not a running helper")
	}
}

func TestProcStateReadsFieldThreeAfterTheLastParenthesis4219(t *testing.T) {
	for line, want := range map[string]byte{
		"12 (sh) Z 1 2 3":        'Z',
		"12 (a b) c) S 1 2 3":    'S',
		"12 (x) R 1":             'R',
		"12 (x) x 1":             'x',
		"garbage without parens": 0,
		"12 (x)":                 0,
	} {
		if got := procStateOf(line); got != want {
			t.Errorf("%q: got %q want %q", line, got, want)
		}
	}
}

// The refusal's printed text, for each result (4252 F1 of both seats): a result folded into another's message, or
// a case deleted, must turn this red.
func TestLaunchReportSaysWhatBecameOfTheLaunch4252(t *testing.T) {
	report := func(r clearLaunch) (stderr, failed string) {
		var b strings.Builder
		reportClearLaunch(&b, r, func(why string) { failed = why })
		return b.String(), failed
	}
	if out, failed := report(clearLaunched); out != "" || failed != "" {
		t.Errorf("a launched helper says nothing: %q %q", out, failed)
	}
	out, _ := report(clearStandingHelper)
	if !strings.Contains(out, "now takes this checkpoint") || !strings.Contains(out, "--status") || !strings.Contains(out, "/clear") {
		t.Errorf("a standing helper that took the checkpoint: %q", out)
	}
	out, _ = report(clearStandingHelperUnmoved)
	if !strings.Contains(out, "could not be updated") || strings.Contains(out, "now takes this checkpoint") || !strings.Contains(out, "/clear") {
		t.Errorf("a standing helper whose request could not be moved must not claim it took the checkpoint: %q", out)
	}
	if out, failed := report(clearRequestNotWritten); out != "" || !strings.Contains(failed, "request could not be written") {
		t.Errorf("an unwritten request is a failure to start: %q %q", out, failed)
	}
	if out, failed := report(clearHelperNotStarted); out != "" || !strings.Contains(failed, "could not be started") {
		t.Errorf("a helper that did not start is a failure to start: %q %q", out, failed)
	}
}

// 4252 BLIND F2: a helper that outlived its deadline must not write its old status over a newer helper's record, and
// an unreadable request is not removed (whose it is cannot be told).
func TestOutlivedHelperDoesNotOverwriteANewerRecord4252(t *testing.T) {
	loc := bindingLoc{dir: t.TempDir()}
	newer := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpTwo, StartedAt: time.Now().UTC(), FinishedAt: time.Now().UTC(), Outcome: resetCleared}
	if err := writeResetStatus(loc, newer); err != nil { // the newer helper finished and removed its request
		t.Fatal(err)
	}
	old := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: time.Now().Add(-time.Hour).UTC(), Outcome: resetTimeout}
	if err := recordClearResult(loc)(old); err != nil {
		t.Fatal(err)
	}
	got, err := readResetStatus(loc)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != resetCleared || got.Checkpoint != cpTwo {
		t.Fatalf("the newer record stands: %+v", got)
	}
}

func TestUnreadableRequestIsNotRemovedByAHelperRecord4252(t *testing.T) {
	loc := bindingLoc{dir: t.TempDir()}
	path := filepath.Join(loc.dir, resetRequestFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: time.Now().UTC(), Outcome: resetCleared}
	if err := recordClearResult(loc)(st); err == nil {
		t.Fatal("a request that cannot be read is an error the caller can see, not a silent success")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a request that cannot be read is left where it is: %v", err)
	}
	if _, err := os.Stat(filepath.Join(loc.dir, resetStatusFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("nothing is written over a request that cannot be read: %v", err)
	}
}

// The branch with no request standing: the helper's record is written unless the stored one is from a LATER start.
func TestRecordWithNoRequestWritesUnlessTheStoredRecordIsNewer4252(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name   string
		stored *resetStatus
		want   string
	}{
		{"no record yet", nil, resetCleared},
		{"an older stored record", &resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: now.Add(-time.Hour), Outcome: resetTimeout}, resetCleared},
		{"the same start", &resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: now, Outcome: resetTimeout}, resetCleared},
		{"a later stored record", &resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpTwo, StartedAt: now.Add(time.Hour), Outcome: resetTimeout}, resetTimeout},
	} {
		loc := bindingLoc{dir: t.TempDir()}
		if tc.stored != nil {
			if err := writeResetStatus(loc, *tc.stored); err != nil {
				t.Fatal(err)
			}
		}
		st := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: now, Outcome: resetCleared}
		if err := recordClearResult(loc)(st); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got, err := readResetStatus(loc)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.Outcome != tc.want {
			t.Errorf("%s: outcome %q, want %q", tc.name, got.Outcome, tc.want)
		}
	}
}

// A missing request is not an error: it is the helper's normal path.
func TestMissingRequestIsNotAnErrorForTheHelperRecord4252(t *testing.T) {
	loc := bindingLoc{dir: t.TempDir()}
	st := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: time.Now().UTC(), Outcome: resetCleared}
	if err := recordClearResult(loc)(st); err != nil {
		t.Fatalf("no request is the normal path: %v", err)
	}
}

func TestProcStateIsDeadForEveryExitedState4252(t *testing.T) {
	for _, st := range []byte{'Z', 'X', 'x'} {
		if !procStateIsDead(st) {
			t.Errorf("%q is an exited process", st)
		}
	}
	for _, st := range []byte{'R', 'S', 'D', 'T', 't', 'I', 0} {
		if procStateIsDead(st) {
			t.Errorf("%q is a running or stopped process", st)
		}
	}
}
