package piihook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
)

// The table is hadron-server's own (src/modules/platform/lib/piiAccess/
// listPatterns.fixture.json at 4f2443003a), copied unchanged.
func TestMatchPathAgreesWithTheServersTable(t *testing.T) {
	b, err := os.ReadFile("testdata/listPatterns.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Matches []struct {
			Pattern, Path string
			Match         bool
		}
	}
	if err := json.Unmarshal(b, &table); err != nil || len(table.Matches) < 20 {
		t.Fatalf("%v, %d rows", err, len(table.Matches))
	}
	for _, r := range table.Matches {
		if got := MatchPath(r.Pattern, r.Path); got != r.Match {
			t.Errorf("%q against %q = %v, the server says %v", r.Pattern, r.Path, got, r.Match)
		}
	}
	for _, r := range []struct {
		pattern, path string
		match         bool
	}{
		{"*/a.csv", "/a.csv", false}, {"?/a.csv", "/a.csv", false}, {"*b*c", "abxc", true}, {"*b*c", "abx", false},
		{"a?c", "aéc", true}, {"**", "a/b", true}, {"a/**/b", "a/b", true}, {"a/**/b", "a/x/y/b", true}, {"[ab].csv", "a.csv", false},
	} {
		if got := MatchPath(r.pattern, r.path); got != r.match {
			t.Errorf("%q against %q = %v", r.pattern, r.path, got)
		}
	}
}

func TestPathOfSeesTheWorktreeThroughASymlinkedSpelling(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, link := filepath.Join(base, "wt"), filepath.Join(base, "link")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, link); err != nil {
		t.Skip(err)
	}
	for in, want := range map[string]string{
		filepath.Join(link, "new", "a.csv"): "new/a.csv",
		filepath.Join(base, "wt2", "a.csv"): filepath.ToSlash(filepath.Join(base, "wt2", "a.csv")),
		"../wt/a.csv":                       "a.csv",
		"..a/b":                             "..a/b",
	} {
		if got := PathOf(root, root, in); got != want {
			t.Errorf("PathOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPatchPathsReadsHeadersOnly(t *testing.T) {
	patch := "*** Begin Patch\n*** Update File: a b.csv\n*** Move to: c.csv\n@@\n+*** Add File: content.csv\n *** Delete File: context.csv\n*** Delete File: d.csv\r\n*** End Patch"
	if got, want := patchPaths(patch), []string{"a b.csv", "c.csv", "d.csv"}; !slices.Equal(got, want) {
		t.Fatalf("paths %q, want %q", got, want)
	}
}

// Codex reads a patch only when its first line begins one and its last line
// ends it, after trimming (measured, codex-cli 0.174.0); it refuses any other
// whole, so none of that text is a path.
func TestPatchPathsIgnoresTextOutsideThePatch(t *testing.T) {
	const a = "*** Begin Patch\n*** Delete File: a\n"
	for _, c := range []struct {
		patch string
		want  []string
	}{
		{"\n\n" + a + "*** End Patch\n\n \n", []string{"a"}},
		{"<<'EOF'\n" + a + "*** End Patch\nEOF\n", []string{"a"}},
		{"*** Add File: private\n" + a + "*** End Patch", nil},
		{a + "*** End Patch\n*** Add File: private", nil},
		{a + "*** End Patch\n*** Add File: private\n*** End Patch", nil},
		{a + " *** End Patch\n*** Add File: private\n*** End Patch", nil},
		{a, nil},
		{"", nil},
	} {
		if got := patchPaths(c.patch); !slices.Equal(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.patch, got, c.want)
		}
	}
}

// A shell command's text outside apply_patch's own here-document is never read,
// however the patch in it ends.
func TestParseCallReadsOnlyThePatchHereDocument(t *testing.T) {
	const update = "*** Begin Patch\n*** Update File: a\n@@\n-x\n+y\n"
	const private = "cat <<'T'\n*** Add File: private\n*** End Patch\nT\n"
	for _, c := range []struct {
		command string
		want    []string
	}{
		{"apply_patch <<'E'\n" + update + " *** End Patch\n\nE\n" + private, []string{"a"}},
		{"apply_patch <<'E'\n" + update + "\t*** End Patch\nE\n" + private, []string{"a"}},
		{"apply_patch <<'E'\n" + update + "E\n" + private, nil},
		{"apply_patch <<\"E\" && echo ok\n" + update + "*** End Patch\nE\n" + private, []string{"a"}},
		{"apply_patch <<E\n" + update + "*** End Patch\nE\n" + private, []string{"a"}},
		{"apply_patch <<-E\n\t*** Begin Patch\n\t*** Update File: a\n\t@@\n\t-x\n\t*** Delete File: b\n\t*** End Patch\n\tE\n" + private, []string{"a", "b"}},
		{"apply_patch <<'E'\n" + update + "*** End Patch", []string{"a"}},
		{"apply_patch <<'E' <<'T'\n" + update + "*** End Patch\nE\nprivate\nT\n", nil},
		// One apply_patch right after another is read too, where each one runs.
		{"cd d && apply_patch <<'E'\n" + update + "*** End Patch\nE\ncd e && apply_patch <<'E'\n" + update + "*** End Patch\nE\n" + private,
			[]string{filepath.Join("d", "a"), filepath.Join("d", "e", "a")}},
		{"cd d && apply_patch <<'E'\n" + update + "*** End Patch\nE\ncd /e && apply_patch <<'E'\n" + update + "*** End Patch\nE\n",
			[]string{filepath.Join("d", "a"), "/e/a"}},
		// What else is on the line may change the directory, so nothing after
		// that patch is read: its path would be guessed.
		{"apply_patch <<'E' && cd e\n" + update + "*** End Patch\nE\napply_patch <<'E'\n" + update + "*** End Patch\nE\n", []string{"a"}},
		{"cd d && apply_patch <<'E'; cd ..\n" + update + "*** End Patch\nE\napply_patch <<'E'\n" + update + "*** End Patch\nE\n", []string{filepath.Join("d", "a")}},
		{"x\napply_patch <<'E'\n" + update + "*** End Patch\nE\n", nil},
		// A patch inside another command's here-document is that command's text.
		{"cat <<'T'\napply_patch <<'E'\n" + update + "*** End Patch\nE\nT\n", nil},
	} {
		b, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": c.command}})
		got, err := ParseCall("codex", b)
		if err != nil || !slices.Equal(got.Paths, c.want) {
			t.Errorf("%q = %q %v, want %q", c.command, got.Paths, err, c.want)
		}
	}
}

// Codex trims a header, so an indented one is applied too (measured, codex-cli
// 0.174.0). In an update a line that starts with a space is content.
func TestPatchPathsReadsIndentedHeaders(t *testing.T) {
	for _, c := range []struct {
		patch string
		want  []string
	}{
		{"*** Begin Patch\n  *** Add File: a\n+x\n\t*** Add File: b\n+x\n*** End Patch", []string{"a", "b"}},
		{"*** Begin Patch\n*** Update File: a\n\t*** Delete File: b\n*** End Patch", []string{"a", "b"}},
		{"*** Begin Patch\n*** Update File: a\n *** Delete File: content\n *** End Patch\n-x\n*** Delete File: b\n*** End Patch", []string{"a", "b"}},
		{"  *** Begin Patch\n*** Add File: a\n+x\n  *** End Patch", []string{"a"}},
		{"*** Begin Patch\n*** Update File: a\n@@\n-x\n *** End Patch", []string{"a"}},
		// After an update Codex reads a space-led header as content: it refuses
		// the patch, or matches the line in the file.
		{"*** Begin Patch\n*** Update File: a\n@@\n-x\n  *** Update File: content\n*** End Patch", []string{"a"}},
	} {
		if got := patchPaths(c.patch); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.patch, got, c.want)
		}
	}
}

// A Codex model without the patch tool runs apply_patch through the shell. Only
// that form is read; any other command names no path.
func TestParseCallReadsAShellPatchAndNoOtherCommand(t *testing.T) {
	patch := "<<'EOF'\n*** Begin Patch\n*** Update File: d/a.csv\n@@\n-x\n+y\n*** End Patch\nEOF\n"
	for _, c := range []struct {
		tool, command string
		want          []string
	}{
		{"codex", "apply_patch " + patch, []string{"d/a.csv"}},
		{"codex", "cd sub && apply_patch " + patch, []string{filepath.Join("sub", "d/a.csv")}},
		{"codex", "cd 'my dir' && applypatch " + patch, []string{filepath.Join("my dir", "d/a.csv")}},
		{"codex", "cat d/a.csv", nil},
		{"codex", "cat " + patch, nil},
		{"codex", "echo apply_patch " + patch, nil},
		{"claude", "apply_patch " + patch, nil},
	} {
		b, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": c.command}})
		got, err := ParseCall(c.tool, b)
		if err != nil || got.Tool != "Bash" || !slices.Equal(got.Paths, c.want) {
			t.Errorf("%s %q = %+v %v, want %q", c.tool, c.command, got, err, c.want)
		}
	}
}

// fake is one worktree's hook with a server that answers err.
type fake struct {
	Hook
	mu   sync.Mutex
	at   time.Time
	err  error
	rows []Row
	gaps []Gap
}

func newFake(t *testing.T) *fake {
	f := &fake{at: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	f.Hook = Hook{
		Dir: t.TempDir(), Root: "/wt", Server: "https://one.example", AppID: "app1", WorkerID: "w1", SessionID: "s1", Harness: "claude",
		Now:  func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.at },
		List: func(context.Context) (List, error) { return List{Revision: 3, Entries: []Entry{{"PATH", "d/**"}}}, nil },
		Access: func(_ context.Context, r Row) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.err == nil {
				f.rows = append(f.rows, r)
			}
			return f.err
		},
		Gap: func(_ context.Context, g Gap) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.err == nil {
				f.gaps = append(f.gaps, g)
			}
			return f.err
		},
	}
	return f
}

func (f *fake) read(path string) {
	f.Record(context.Background(), Call{Tool: "Read", Cwd: "/wt", Paths: []string{path}})
}

func (f *fake) pass(d time.Duration, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.at, f.err = f.at.Add(d), err
}

func (f *fake) stored(t *testing.T) (q queue) {
	t.Helper()
	if err := (store{dir: f.Dir, now: f.Now}).read(queueFile, &q); err != nil {
		t.Fatal(err)
	}
	return q
}

func (f *fake) logged(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.Dir, logFile))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestParallelCallsLoseNothingAndSendNothingTwice(t *testing.T) {
	f := newFake(t)
	f.err = errors.New("down")
	parallel := func(n int, path string) {
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() { f.read(fmt.Sprintf("d/%s%d", path, i)) })
		}
		wg.Wait()
	}
	parallel(20, "a")
	f.read("x") // takes in what a call set aside while the queue was locked
	if q := f.stored(t); len(q.Rows) != 20 || q.Gap.Count != 20 {
		t.Fatalf("queued %d rows, gap %d", len(q.Rows), q.Gap.Count)
	}
	f.pass(time.Hour, nil)
	access := f.Access
	f.Access = func(ctx context.Context, r Row) error {
		time.Sleep(5 * time.Millisecond) // long enough for two drains to overlap
		return access(ctx, r)
	}
	parallel(8, "b")
	// One run sends a bounded part, and fewer on a slow machine.
	for range 20 {
		f.read("x")
		if q := f.stored(t); q.empty() {
			break
		}
	}
	seen := map[string]int{}
	for _, r := range f.rows {
		seen[r.Path]++
	}
	for p, n := range seen {
		if n != 1 {
			t.Errorf("%s was sent %d times", p, n)
		}
	}
	total := 0
	for _, g := range f.gaps {
		total += g.Count
	}
	if len(seen) != 28 || total != 20 {
		t.Fatalf("sent %d distinct rows and gaps for %d", len(seen), total)
	}
}

// Accesses missed while a gap row is being sent belong to the next gap row,
// with their own first and last times, or to the same one when it did not arrive.
func TestAccessesMissedWhileAGapRowIsSentKeepTheirOwnTimes(t *testing.T) {
	for _, arrives := range []bool{true, false} {
		f := newFake(t)
		start := f.at
		f.err = errors.New("down")
		f.read("d/a")
		f.pass(time.Hour, nil)
		send, during := f.Gap, true
		f.Gap = func(ctx context.Context, g Gap) error {
			if !during {
				return send(ctx, g)
			}
			during = false
			for range 2 {
				f.pass(time.Minute, errors.New("down"))
				f.read("d/b") // another hook run; this one holds the drain lock
			}
			f.pass(0, nil)
			if !arrives {
				return errors.New("down")
			}
			return send(ctx, g)
		}
		f.read("x")
		f.pass(time.Hour, nil)
		f.read("x")
		first, last := start.Add(time.Hour+time.Minute), start.Add(time.Hour+2*time.Minute)
		want := []Gap{{SessionID: "s1", Harness: "claude", Count: 3, First: start, Last: last}}
		if arrives {
			want = []Gap{
				{SessionID: "s1", Harness: "claude", Count: 1, First: start, Last: start},
				{SessionID: "s1", Harness: "claude", Count: 2, First: first, Last: last},
			}
		}
		if !reflect.DeepEqual(f.gaps, want) {
			t.Errorf("arrives %v: gaps %v, want %v", arrives, f.gaps, want)
		}
		if _, err := os.Stat(filepath.Join(f.Dir, queueFile)); !os.IsNotExist(err) {
			t.Errorf("arrives %v: the queue file is still there: %v", arrives, err)
		}
	}
}

func TestTheQueueKeepsTheNewestThousandRows(t *testing.T) {
	f := newFake(t)
	f.err = errors.New("down")
	f.read("d/first")
	// Fill it directly: a thousand hook runs would only slow the test down.
	s := store{dir: f.Dir, now: f.Now}
	if err := f.queue(context.Background(), s, func(q *queue) {
		for i := range maxQueuedRows - 1 {
			q.NextID++
			q.Rows = append(q.Rows, waiting{ID: q.NextID, At: f.at, Row: Row{Path: fmt.Sprint(i)}})
			q.Gap.add(f.at)
		}
	}); err != nil {
		t.Fatal(err)
	}
	f.read("d/last")
	q := f.stored(t)
	if len(q.Rows) != maxQueuedRows || q.Rows[0].Row.Path != "0" || q.Rows[maxQueuedRows-1].Row.Path != "d/last" || q.Gap.Count != maxQueuedRows+1 {
		t.Fatalf("%d rows, first %v, last %v, gap %d", len(q.Rows), q.Rows[0], q.Rows[len(q.Rows)-1], q.Gap.Count)
	}
	if n := strings.Count(f.logged(t), "dropped 1 unsent"); n != 1 {
		t.Fatalf("logged %d drops: %s", n, f.logged(t))
	}
}

func TestTheBackoffGrowsAndResets(t *testing.T) {
	f := newFake(t)
	f.err = errors.New("down")
	f.read("d/a")
	var waits []time.Duration
	for range 7 {
		wait := f.stored(t).RetryAt.Sub(f.Now())
		waits = append(waits, wait)
		f.pass(wait, f.err)
		f.read("x")
	}
	want := []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	if !reflect.DeepEqual(waits, want) {
		t.Fatalf("waits %v, want %v", waits, want)
	}
}

func TestOneCallSendsABoundedPartOfALongQueue(t *testing.T) {
	f := newFake(t)
	f.err = errors.New("down")
	for i := range maxDrain + 5 {
		f.read(fmt.Sprintf("d/%d", i))
	}
	f.pass(time.Hour, nil)
	f.read("x")
	if len(f.rows) != maxDrain || len(f.gaps) != 0 {
		t.Fatalf("sent %d rows and %d gaps", len(f.rows), len(f.gaps))
	}
	// A row got through, so the next failure starts the backoff over.
	if q := f.stored(t); q.Failures != 0 || !q.RetryAt.IsZero() {
		t.Fatalf("after a success: %d failures, retry at %v", q.Failures, q.RetryAt)
	}
	f.read("x")
	if len(f.rows) != maxDrain+5 || len(f.gaps) != 1 || f.gaps[0].Count != maxDrain+5 {
		t.Fatalf("sent %d rows, gaps %v", len(f.rows), f.gaps)
	}
}

// A queued row keeps the session it happened in; another App's or worker's
// rows are never sent under this one.
func TestAQueueOutlivesItsSessionButNotItsWorkerOrApp(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*Hook)
		sent   int
	}{
		{"new session", func(h *Hook) { h.SessionID = "s2" }, 1},
		{"other worker", func(h *Hook) { h.WorkerID, h.SessionID = "w2", "s2" }, 0},
		{"other App", func(h *Hook) { h.AppID, h.SessionID = "app2", "s2" }, 0},
		{"the same ids on another server", func(h *Hook) { h.Server = "https://other.example" }, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			f.err = errors.New("down")
			f.read("d/a")
			f.pass(time.Hour, nil)
			c.change(&f.Hook)
			f.read("x")
			if len(f.rows) != c.sent || len(f.gaps) != c.sent {
				t.Fatalf("rows %v gaps %v", f.rows, f.gaps)
			}
			if c.sent == 1 && (f.rows[0].SessionID != "s1" || f.gaps[0].SessionID != "s2") {
				t.Fatalf("rows %v gaps %v", f.rows, f.gaps)
			}
			if c.sent == 0 && !strings.Contains(f.logged(t), "another App, worker or server") {
				t.Fatalf("log %q", f.logged(t))
			}
		})
	}
}

// The server refuses a row of a session that has ended. It is not sent as the
// new session's, and the gap row still counts it.
func TestARowOfAnEndedSessionIsOnlyCounted(t *testing.T) {
	f := newFake(t)
	f.err = errors.New("down")
	f.read("d/a")
	f.pass(time.Hour, nil)
	f.SessionID = "s2"
	access := f.Access
	f.Access = func(ctx context.Context, r Row) error {
		if r.SessionID == "s1" {
			return &Refusal{Code: "APP_NOT_FOUND"}
		}
		return access(ctx, r)
	}
	f.read("x")
	if len(f.rows) != 0 || len(f.gaps) != 1 || f.gaps[0].Count != 1 || f.gaps[0].SessionID != "s2" {
		t.Fatalf("rows %v gaps %v", f.rows, f.gaps)
	}
}

func TestAListOfAnotherServerIsNotUsed(t *testing.T) {
	f := newFake(t)
	f.read("d/a")
	f.Server = "https://other.example"
	f.List = func(context.Context) (List, error) { return List{}, errors.New("down") }
	f.read("d/b")
	if len(f.rows) != 1 {
		t.Fatalf("rows %v", f.rows)
	}
}

// A drain that gets a row through does not end the wait a parallel call was
// just told to keep, and a failure does not shorten it.
func TestADrainKeepsANewerBackoff(t *testing.T) {
	for _, then := range []error{nil, errors.New("down")} {
		f := newFake(t)
		f.err = errors.New("down")
		f.read("d/a")
		f.pass(time.Hour, nil)
		calls := 0
		f.Access = func(context.Context, Row) error {
			if calls++; calls == 1 {
				f.read("d/b") // a parallel call, limited while this row is sent
				return then
			}
			return &Refusal{Code: "RATE_LIMITED", Retry: true, After: 10 * time.Minute}
		}
		f.read("x")
		if wait := f.stored(t).RetryAt.Sub(f.Now()); wait != 10*time.Minute {
			t.Errorf("then %v: waits %v", then, wait)
		}
		if calls != 2 {
			t.Errorf("then %v: %d requests", then, calls)
		}
	}
}

// Only a damaged queue is discarded: one that cannot be read now may be later.
func TestAnUnreadableQueueIsKept(t *testing.T) {
	f := newFake(t)
	file := filepath.Join(f.Dir, queueFile)
	if err := os.Mkdir(file, 0o700); err != nil { // reads fail, as on an I/O error
		t.Fatal(err)
	}
	f.err = errors.New("down")
	f.read("d/a")
	if fi, err := os.Stat(file); err != nil || !fi.IsDir() {
		t.Fatalf("the queue was replaced: %v", err)
	}
	if log := f.logged(t); strings.Contains(log, "discarded") || !strings.Contains(log, "1 access row(s) were lost") {
		t.Fatalf("log %q", log)
	}
}

// Matching is inside the budget too. What was not reached is counted in the log.
func TestMatchingStopsAtTheBudget(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.List = func(context.Context) (List, error) {
		cancel()
		return List{Revision: 1, Entries: []Entry{{"PATH", "d/**"}}}, nil
	}
	f.Record(ctx, Call{Tool: "apply_patch", Cwd: "/wt", Paths: []string{"a", "d/b", "c"}})
	if log := f.logged(t); !strings.Contains(log, "3 path(s) were not checked") {
		t.Fatalf("log %q", log)
	}
}

func TestTheLastListAppliesWhileItCannotBeRead(t *testing.T) {
	f := newFake(t)
	f.read("d/a")
	reads := 0
	f.List = func(context.Context) (List, error) { reads++; return List{}, errors.New("down") }
	f.pass(time.Hour, nil)
	f.read("d/b")
	f.read("d/c")
	if len(f.rows) != 3 || f.rows[2].Revision != 3 || reads != 1 {
		t.Fatalf("rows %v after %d reads", f.rows, reads)
	}
	// Another App's list never applies.
	f.AppID = "app2"
	f.read("d/d")
	if len(f.rows) != 3 || reads != 2 {
		t.Fatalf("rows %v after %d reads", f.rows, reads)
	}
}

func TestDamagedFilesAreReplaced(t *testing.T) {
	f := newFake(t)
	const aside = "hadron-pii-missed-1.json"
	for _, name := range []string{cacheFile, queueFile, aside} {
		if err := os.WriteFile(filepath.Join(f.Dir, name), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.read("d/a")
	if len(f.rows) != 1 {
		t.Fatalf("rows %v", f.rows)
	}
	if _, err := os.Stat(filepath.Join(f.Dir, queueFile)); !os.IsNotExist(err) {
		t.Fatalf("the damaged queue is still there: %v", err)
	}
	if names := f.files(t); len(names) != 0 {
		t.Fatalf("the damaged file is still there: %v", names)
	}
}

// The requests of one run are bounded together: a server that never answers
// costs the tool call the budget and no more.
func TestOneRunIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the budget")
	}
	f := newFake(t)
	hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	f.List = func(ctx context.Context) (List, error) { return List{}, hang(ctx) }
	s := store{dir: f.Dir, now: f.Now}
	s.changeCache(context.Background(), func(c *cache) {
		c.Server, c.AppID, c.List = f.Server, "app1", &List{Revision: 1, Entries: []Entry{{"TOOL", "Read"}}}
	})
	f.Access = func(ctx context.Context, _ Row) error { return hang(ctx) }
	start := time.Now()
	f.Record(context.Background(), Call{Tool: "Read", Cwd: "/wt", Paths: []string{"a", "b", "c", "d"}})
	if took := time.Since(start); took > budget+time.Second {
		t.Fatalf("took %v", took)
	}
	if q := f.stored(t); len(q.Rows) != 4 {
		t.Fatalf("queued %d rows", len(q.Rows))
	}
}

// Waiting for another process's lock is inside the bound too, however many
// paths the call names, and what could not be saved is counted in the log.
func TestOneRunIsBoundedWhileTheFilesAreLocked(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a lock")
	}
	for name, hang := range map[string]bool{"refused at once": false, "no answer": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.Access = func(ctx context.Context, _ Row) error {
				if hang {
					<-ctx.Done()
				}
				return errors.New("down")
			}
			lk := flock.New(filepath.Join(f.Dir, lockFile))
			if err := lk.Lock(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = lk.Unlock()
				f.read("x")
				if q := f.stored(t); len(q.Rows) != 6 || q.Gap.Count != 6 {
					t.Errorf("after the lock: %d rows, gap %d", len(q.Rows), q.Gap.Count)
				}
			}()
			start := time.Now()
			f.Record(context.Background(), Call{Tool: "Read", Cwd: "/wt", Paths: []string{"d/1", "d/2", "d/3", "d/4", "d/5", "d/6"}})
			if took := time.Since(start); took > 8*time.Second {
				t.Errorf("took %v", took)
			}
			if log := f.logged(t); !strings.Contains(log, "6 access row(s) were set aside") || strings.Contains(log, "were lost") {
				t.Errorf("log = %s", log)
			}
		})
	}
}

// held records one access while another process holds the queue's lock for
// longer than the hook waits (cli#4254).
func (f *fake) held(t *testing.T, path string) {
	t.Helper()
	lk := flock.New(filepath.Join(f.Dir, lockFile))
	if err := lk.Lock(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lk.Unlock() }()
	f.read(path)
}

// files are the names in the hook's directory that hold missed rows.
func (f *fake) files(t *testing.T) (names []string) {
	t.Helper()
	all, err := os.ReadDir(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all {
		if strings.HasPrefix(e.Name(), "hadron-pii-missed-") || strings.HasPrefix(e.Name(), "hadron-pii-sent-") {
			names = append(names, e.Name())
		}
	}
	return names
}

// cli#4254: a lock held past the wait does not lose the access. It is sent once
// the lock is free, and counted in the gap row, whether the post failed for now
// or for good.
func TestAContendedLockLosesNoAccess(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a lock")
	}
	for name, c := range map[string]struct {
		err  error
		rows int
	}{
		"the server is down":          {errors.New("down"), 1},
		"the server refuses for good": {&Refusal{Code: "BAD_USER_INPUT"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.read("x") // reads the list while the files are free
			f.err = c.err
			f.held(t, "d/a")
			files := f.files(t)
			if len(files) != 1 {
				t.Fatalf("set aside: %v; log %q", files, f.logged(t))
			}
			if fi, err := os.Stat(filepath.Join(f.Dir, files[0])); err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("%v %v", fi, err)
			}
			f.pass(time.Hour, nil)
			f.read("x")
			if len(f.rows) != c.rows || len(f.gaps) != 1 || f.gaps[0].Count != 1 {
				t.Fatalf("rows %v gaps %v", f.rows, f.gaps)
			}
			f.read("x")
			if len(f.rows) != c.rows || len(f.gaps) != 1 || len(f.files(t)) != 0 {
				t.Fatalf("sent again: rows %v gaps %v files %v", f.rows, f.gaps, f.files(t))
			}
		})
	}
}

// What was set aside follows the queue's rule: another worker never sends it.
func TestWhatWasSetAsideIsNotSentByAnotherWorker(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a lock")
	}
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.held(t, "d/a")
	f.pass(time.Hour, nil)
	f.WorkerID, f.SessionID = "w2", "s2"
	f.read("x")
	if len(f.rows) != 0 || len(f.gaps) != 0 || len(f.files(t)) != 0 {
		t.Fatalf("rows %v gaps %v files %v", f.rows, f.gaps, f.files(t))
	}
	if !strings.Contains(f.logged(t), "another App, worker or server") {
		t.Fatalf("log %q", f.logged(t))
	}
}

// After one failure nothing more is sent in that call, nor by the next ones
// while the queue waits.
func TestAFailureStopsTheRequests(t *testing.T) {
	f := newFake(t)
	calls := 0
	f.Access = func(context.Context, Row) error { calls++; return errors.New("down") }
	f.Record(context.Background(), Call{Tool: "apply_patch", Cwd: "/wt", Paths: []string{"d/1", "d/2", "d/3"}})
	f.read("d/4")
	if q := f.stored(t); calls != 1 || len(q.Rows) != 4 {
		t.Fatalf("%d requests, %d rows queued", calls, len(q.Rows))
	}
}

func TestALockWaitEndsWithTheRun(t *testing.T) {
	f := newFake(t)
	lk := flock.New(filepath.Join(f.Dir, lockFile))
	if err := lk.Lock(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lk.Unlock() }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := (store{dir: f.Dir, now: f.Now}).locked(ctx, func() error { return nil }); err == nil || time.Since(start) > lockWait/2 {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}

func TestTheLogStartsAgainWhenLong(t *testing.T) {
	f := newFake(t)
	name := filepath.Join(f.Dir, logFile)
	if err := os.WriteFile(name, make([]byte, maxLog+1), 0o600); err != nil {
		t.Fatal(err)
	}
	store{dir: f.Dir, now: f.Now}.log("x")
	if fi, err := os.Stat(name); err != nil || fi.Size() > 100 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
}

func TestOneCallRecordsAPathOnce(t *testing.T) {
	f := newFake(t)
	f.Record(context.Background(), Call{Tool: "apply_patch", Cwd: "/wt", Paths: []string{"d/a", "./d/a", "/wt/d/a", "d/b", "x"}})
	if len(f.rows) != 2 || f.rows[0].Path != "d/a" || f.rows[1].Path != "d/b" {
		t.Fatalf("rows %v", f.rows)
	}
}

// putAside writes a set-aside file of rows, as a run that found the queue
// locked would, named so that the names sort against the order of its rows.
func (f *fake) putAside(t *testing.T, name string, q queue) {
	t.Helper()
	q.Server, q.AppID, q.WorkerID = f.Server, f.AppID, f.WorkerID
	b, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.Dir, name), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fake) waitingRow(path string, ago time.Duration) waiting {
	return waiting{At: f.at.Add(-ago), Row: Row{SessionID: "s1", Harness: "claude", Tool: "Read", Path: path, Revision: 3}}
}

// failRemoval makes the removal of the named files fail until the test ends.
func failRemoval(t *testing.T, prefix string) {
	t.Helper()
	real := removeFile
	removeFile = func(name string) error {
		if strings.HasPrefix(filepath.Base(name), prefix) {
			return errors.New("permission denied")
		}
		return real(name)
	}
	t.Cleanup(func() { removeFile = real })
}

// cli#4267: a taken-in file that cannot be removed is not taken in again: the
// access is posted once and its gap counted once.
func TestAFileThatCannotBeRemovedIsNotTakenInAgain(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.putAside(t, "hadron-pii-missed-a.json", queue{Rows: []waiting{f.waitingRow("d/a", time.Minute)}, Gap: gap{Count: 1, First: f.at, Last: f.at}})
	failRemoval(t, "hadron-pii-missed-")
	for range 5 {
		f.read("x")
	}
	n := 0
	for _, r := range f.rows {
		if r.Path == "d/a" {
			n++
		}
	}
	if n != 1 || len(f.gaps) != 1 || f.gaps[0].Count != 1 {
		t.Fatalf("d/a sent %d times, gaps %v", n, f.gaps)
	}
	if !strings.Contains(f.logged(t), "could not be removed") {
		t.Fatalf("no log line for the failed removal: %q", f.logged(t))
	}
	removeFile = os.Remove // it can be removed now
	f.read("x")
	if len(f.files(t)) != 0 || len(f.rows) != 1 {
		t.Fatalf("files %v rows %v", f.files(t), f.rows)
	}
	if _, err := os.Stat(filepath.Join(f.Dir, queueFile)); !os.IsNotExist(err) {
		t.Fatalf("the queue file stays once its names are gone: %v", err)
	}
}

// cli#4267: a row the drain sent is not sent again because the queue was locked
// when it was removed.
func TestARowSentWhileTheQueueIsLockedIsNotSentAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a lock")
	}
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.read("d/a")
	f.pass(time.Hour, nil)
	access := f.Access
	var lk *flock.Flock
	f.Access = func(ctx context.Context, r Row) error {
		err := access(ctx, r)
		if lk == nil && err == nil {
			lk = flock.New(filepath.Join(f.Dir, lockFile)) // held while the drain wants to remove the row
			if err := lk.Lock(); err != nil {
				t.Error(err)
			}
		}
		return err
	}
	f.read("x")
	if lk != nil {
		_ = lk.Unlock()
	}
	f.read("x")
	f.read("x")
	seen := map[string]int{}
	for _, r := range f.rows {
		seen[r.Path]++
	}
	if seen["d/a"] != 1 || len(f.gaps) != 1 {
		t.Fatalf("sent %v, gaps %v", seen, f.gaps)
	}
	if q := f.stored(t); !q.empty() || len(f.files(t)) != 0 {
		t.Fatalf("left: %+v %v", q, f.files(t))
	}
}

// cli#4267: a run killed before its rename leaves a temporary file. What a
// set-aside one holds is taken in; the others are removed and logged; none stays.
func TestAKilledRunsTemporaryFilesAreTakenInOrRemoved(t *testing.T) {
	f := newFake(t)
	f.read("x")
	old := time.Now().Add(-time.Hour)
	f.putAside(t, "hadron-pii-missed-k1.tmp", queue{Rows: []waiting{f.waitingRow("d/k", time.Minute)}, Gap: gap{Count: 1, First: f.at, Last: f.at}})
	f.putAside(t, "hadron-pii-queue.json.k2.tmp", queue{Rows: []waiting{f.waitingRow("d/q", time.Minute)}})
	f.putAside(t, "hadron-pii-access.json.k3.tmp", queue{})
	if err := os.WriteFile(filepath.Join(f.Dir, "hadron-pii-missed-k4.tmp"), []byte(`{"rows":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(f.Dir, "hadron-pii-missed-k5.tmp") // a live run may still be writing it
	f.putAside(t, "hadron-pii-missed-k5.tmp", queue{Rows: []waiting{f.waitingRow("d/live", time.Minute)}})
	for _, n := range []string{"hadron-pii-missed-k1.tmp", "hadron-pii-queue.json.k2.tmp", "hadron-pii-access.json.k3.tmp", "hadron-pii-missed-k4.tmp"} {
		if err := os.Chtimes(filepath.Join(f.Dir, n), old, old); err != nil {
			t.Fatal(err)
		}
	}
	f.read("x")
	f.read("x")
	if len(f.rows) != 1 || f.rows[0].Path != "d/k" || len(f.gaps) != 1 {
		t.Fatalf("rows %v gaps %v", f.rows, f.gaps)
	}
	left, _ := filepath.Glob(filepath.Join(f.Dir, "hadron-pii-*.tmp"))
	if len(left) != 1 || left[0] != fresh {
		t.Fatalf("left %v", left)
	}
	if log := f.logged(t); !strings.Contains(log, "was damaged") || !strings.Contains(log, "killed while writing") {
		t.Fatalf("log %q", log)
	}
}

// cli#4267: files are taken in oldest row first whatever their names, so the
// drain sends the oldest first and a bound drops the oldest.
func TestSetAsideRowsAreTakenInOldestFirst(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.putAside(t, "hadron-pii-missed-a.json", queue{Rows: []waiting{f.waitingRow("d/new", time.Minute)}, Gap: gap{Count: 1, First: f.at, Last: f.at}})
	f.putAside(t, "hadron-pii-missed-b.json", queue{Rows: []waiting{f.waitingRow("d/old", time.Hour), f.waitingRow("d/mid", 30*time.Minute)}, Gap: gap{Count: 2, First: f.at, Last: f.at}})
	f.putAside(t, "hadron-pii-missed-c.json", queue{Rows: []waiting{f.waitingRow("d/oldest", 2*time.Hour)}, Gap: gap{Count: 1, First: f.at, Last: f.at}})
	f.read("x")
	q := f.stored(t)
	var got []string
	ids := map[int]bool{}
	for _, w := range q.Rows {
		got = append(got, w.Row.Path)
		ids[w.ID] = true
	}
	if want := "d/oldest d/old d/mid d/new"; strings.Join(got, " ") != want || len(ids) != 4 || q.Gap.Count != 4 {
		t.Fatalf("rows %v, ids %v, gap %d", got, ids, q.Gap.Count)
	}
	f.pass(time.Minute, nil)
	f.read("x")
	var sent []string
	for _, r := range f.rows {
		sent = append(sent, r.Path)
	}
	if strings.Join(sent, " ") != "d/oldest d/old d/mid d/new" || len(f.gaps) != 1 || f.gaps[0].Count != 4 {
		t.Fatalf("sent %v gaps %v", sent, f.gaps)
	}
}

// cli#4267: the 1000-row bound drops the oldest, also of what was set aside.
func TestTheBoundDropsTheOldestOfWhatWasSetAside(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	var newer, older queue
	for i := range 600 {
		newer.Rows = append(newer.Rows, f.waitingRow(fmt.Sprintf("d/n%d", i), time.Duration(600-i)*time.Second))
		older.Rows = append(older.Rows, f.waitingRow(fmt.Sprintf("d/o%d", i), time.Hour+time.Duration(600-i)*time.Second))
	}
	f.putAside(t, "hadron-pii-missed-a.json", newer)
	f.putAside(t, "hadron-pii-missed-b.json", older)
	f.read("x")
	q := f.stored(t)
	if len(q.Rows) != maxQueuedRows {
		t.Fatalf("%d rows", len(q.Rows))
	}
	for _, w := range q.Rows {
		if w.Row.Path == "d/o0" || w.Row.Path == "d/o1" {
			t.Fatalf("kept %s, the oldest", w.Row.Path)
		}
	}
	for _, w := range q.Rows {
		if w.Row.Path == "d/n599" {
			return
		}
	}
	t.Fatal("dropped the newest")
}

// cli#4267: a set-aside row past the retry window is dropped, not sent.
func TestASetAsideRowPastTheWindowIsNotSent(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.putAside(t, "hadron-pii-missed-a.json", queue{Rows: []waiting{f.waitingRow("d/stale", MissedRowRetryWindow+time.Minute), f.waitingRow("d/ok", time.Minute)}, Gap: gap{Count: 2, First: f.at, Last: f.at}})
	f.read("x")
	if len(f.rows) != 1 || f.rows[0].Path != "d/ok" || len(f.gaps) != 1 || f.gaps[0].Count != 2 {
		t.Fatalf("rows %v gaps %v", f.rows, f.gaps)
	}
}

// cli#4267: a drain with no queue file still sends what was set aside, and a
// file taken in while the queue cannot be saved stays for the next run.
func TestSetAsideFilesAreSentWithNoQueueFileAndKeptWhenTheQueueCannotBeSaved(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.putAside(t, "hadron-pii-missed-a.json", queue{Rows: []waiting{f.waitingRow("d/a", time.Minute)}, Gap: gap{Count: 1, First: f.at, Last: f.at}})
	if err := os.Mkdir(filepath.Join(f.Dir, queueFile), 0o700); err != nil { // cannot be read or replaced as a file
		t.Fatal(err)
	}
	f.read("x")
	if len(f.files(t)) != 1 || len(f.rows) != 0 {
		t.Fatalf("files %v rows %v", f.files(t), f.rows)
	}
	if err := os.Remove(filepath.Join(f.Dir, queueFile)); err != nil {
		t.Fatal(err)
	}
	f.read("x")
	if len(f.files(t)) != 0 || len(f.rows) != 1 || len(f.gaps) != 1 {
		t.Fatalf("files %v rows %v gaps %v", f.files(t), f.rows, f.gaps)
	}
}

// cli#4267: a run takes in only so many files, and files whose removal failed
// do not count against it.
func TestARunTakesInAtMostMaxAsideFiles(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	for i := range 4*maxAside + 5 {
		f.putAside(t, fmt.Sprintf("hadron-pii-missed-%03d.json", i), queue{Rows: []waiting{f.waitingRow(fmt.Sprintf("d/%d", i), time.Minute)}})
	}
	f.read("x")
	if n := len(f.files(t)); n == 0 {
		t.Fatal("one run took in every file")
	}
	for range 5 {
		f.read("x")
	}
	if n := len(f.files(t)); n != 0 {
		t.Fatalf("%d files left", n)
	}
	if q := f.stored(t); len(q.Rows) != 4*maxAside+5 {
		t.Fatalf("%d rows", len(q.Rows))
	}
}

// cli#4267: a lock file that cannot be opened is not another process holding
// the lock: nothing is set aside, since no run could take it in, and it is logged.
func TestAnUnopenableLockIsNotReportedAsHeld(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	_ = os.Remove(filepath.Join(f.Dir, lockFile))
	if err := os.Mkdir(filepath.Join(f.Dir, lockFile), 0o700); err != nil {
		t.Fatal(err)
	}
	f.read("d/a")
	if len(f.files(t)) != 0 || !strings.Contains(f.logged(t), "were lost: the queue could not be saved") {
		t.Fatalf("files %v log %q", f.files(t), f.logged(t))
	}
}

// holdOnce returns a function that, the first time it is given a nil error,
// takes the queue's lock, and a release for it: the drain that just sent
// something then cannot remove it.
func holdOnce(t *testing.T, dir string) (hold func(error), release func()) {
	t.Helper()
	var lk *flock.Flock
	hold = func(err error) {
		if lk == nil && err == nil {
			lk = flock.New(filepath.Join(dir, lockFile))
			if e := lk.Lock(); e != nil {
				t.Error(e)
			}
		}
	}
	return hold, func() {
		if lk != nil {
			_ = lk.Unlock()
		}
	}
}

// A gap row sent while the queue is locked is not sent again (the marker says
// which kind of thing was sent).
func TestAGapRowSentWhileTheQueueIsLockedIsNotSentAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a lock")
	}
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.read("d/a")
	f.pass(time.Hour, nil)
	hold, release := holdOnce(t, f.Dir)
	gap := f.Gap
	f.Gap = func(ctx context.Context, g Gap) error { err := gap(ctx, g); hold(err); return err }
	f.read("x")
	release()
	f.read("x")
	f.read("x")
	if len(f.rows) != 1 || len(f.gaps) != 1 {
		t.Fatalf("rows %v gaps %v", f.rows, f.gaps)
	}
}

// An older row taken in while the drain sends goes before the row being sent;
// the sent row is still the one removed.
func TestARowTakenInWhileTheDrainSendsDoesNotKeepTheSentRowQueued(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.read("d/a")
	f.pass(time.Hour, nil)
	access := f.Access
	done := false
	f.Access = func(ctx context.Context, r Row) error {
		if !done {
			done = true // a parallel run set an older row aside meanwhile, and another took it in
			f.putAside(t, "hadron-pii-missed-old.json", queue{Rows: []waiting{f.waitingRow("d/old", 3*time.Hour)}})
			if err := f.queue(ctx, store{dir: f.Dir, now: f.Now}, func(*queue) {}); err != nil {
				t.Errorf("the take-in during the send failed: %v", err)
			}
		}
		return access(ctx, r)
	}
	for range 4 {
		f.read("x")
	}
	seen := map[string]int{}
	for _, r := range f.rows {
		seen[r.Path]++
	}
	if seen["d/a"] != 1 || seen["d/old"] != 1 {
		t.Fatalf("sent %v", seen)
	}
}

// Files whose removal failed do not use up the cap that later files need.
func TestFilesThatCannotBeRemovedDoNotStarveLaterOnes(t *testing.T) {
	f := newFake(t)
	f.read("x")
	failRemoval(t, "hadron-pii-missed-0")
	for i := range maxAside + 5 {
		f.putAside(t, fmt.Sprintf("hadron-pii-missed-0%03d.json", i), queue{Rows: []waiting{f.waitingRow(fmt.Sprintf("d/%d", i), time.Minute)}})
	}
	for range 4 {
		f.read("x")
	}
	f.putAside(t, "hadron-pii-missed-z.json", queue{Rows: []waiting{f.waitingRow("d/last", time.Minute)}})
	f.read("x")
	f.read("x")
	for _, r := range f.rows {
		if r.Path == "d/last" {
			return
		}
	}
	t.Fatalf("d/last was not taken in; %d rows sent", len(f.rows))
}

// A queue that starts again numbers its rows past what a marker could name.
func TestAQueueThatStartsAgainDoesNotReuseLowIds(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.read("d/a")
	if q := f.stored(t); len(q.Rows) != 1 || q.Rows[0].ID < 1000 {
		t.Fatalf("%+v", q.Rows)
	}
}

// An old temporary file that cannot be removed is logged, with its name.
func TestAnUnremovableKilledRunsFileIsLogged(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.putAside(t, "hadron-pii-queue.json.k.tmp", queue{})
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(f.Dir, "hadron-pii-queue.json.k.tmp"), old, old); err != nil {
		t.Fatal(err)
	}
	failRemoval(t, "hadron-pii-queue")
	f.read("x")
	if !strings.Contains(f.logged(t), "hadron-pii-queue.json.k.tmp was left by a killed run and could not be removed") {
		t.Fatalf("log %q", f.logged(t))
	}
}

// A name in the queue's Taken list that is not one of the hook's own set-aside
// files is never removed.
func TestAPlantedTakenNameIsNeverRemoved(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.read("d/a")
	victim := filepath.Join(f.Dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	q := f.stored(t)
	q.Taken = []string{"victim.txt", "../" + filepath.Base(f.Dir) + "/victim.txt", queueFile}
	if err := (store{dir: f.Dir, now: f.Now}).write(queueFile, q); err != nil {
		t.Fatal(err)
	}
	f.read("x")
	for _, p := range []string{victim, filepath.Join(f.Dir, queueFile)} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("removed %s: %v", p, err)
		}
	}
}

// A sent marker is applied however many set-aside files there are.
func TestASentMarkerIsAppliedBeforeTheCapOnFiles(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.read("d/a")
	id := f.stored(t).Rows[0].ID
	for i := range maxAside + 20 {
		f.putAside(t, fmt.Sprintf("hadron-pii-missed-%03d.json", i), queue{Rows: []waiting{f.waitingRow(fmt.Sprintf("d/m%d", i), time.Minute)}})
	}
	f.putAside(t, "hadron-pii-sent-1.json", queue{Done: []int{id}})
	if got := (store{dir: f.Dir}).aside(); got[0] != "hadron-pii-sent-1.json" {
		t.Fatalf("a marker is not listed first: %v", got[:2])
	}
	f.pass(time.Hour, nil)
	f.read("x")
	for _, r := range f.rows {
		if r.Path == "d/a" {
			t.Fatal("d/a was sent again")
		}
	}
}

// The files a queue took in stay named when another owner's queue is dropped.
func TestTakenNamesSurviveADropOfAnotherOwnersQueue(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.putAside(t, "hadron-pii-missed-a.json", queue{Rows: []waiting{f.waitingRow("d/a", time.Minute)}, Gap: gap{Count: 1, First: f.at, Last: f.at}})
	failRemoval(t, "hadron-pii-missed-")
	f.err = errors.New("down")
	f.read("x")
	f.WorkerID, f.SessionID = "w2", "s2"
	f.pass(time.Hour, nil)
	for range 3 {
		f.read("x")
	}
	if n := strings.Count(f.logged(t), "of another App"); len(f.rows) != 0 || n > 1 {
		t.Fatalf("rows %v, %d drops logged: the file was taken in again", f.rows, n)
	}
}

// The log holds no path, also for a removal that fails.
func TestAFailedRemovalIsLoggedWithoutAPath(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.putAside(t, "hadron-pii-missed-a.json", queue{Rows: []waiting{f.waitingRow("d/a", time.Minute)}})
	real := removeFile
	removeFile = func(name string) error {
		return &fs.PathError{Op: "remove", Path: name, Err: errors.New("permission denied")}
	}
	t.Cleanup(func() { removeFile = real })
	f.read("x")
	if log := f.logged(t); !strings.Contains(log, "permission denied") || strings.Contains(log, f.Dir) {
		t.Fatalf("log %q", log)
	}
}

// A sent marker a killed run left as a temporary file is applied before the cap
// on files, like any marker.
func TestAnOldSentMarkerTemporaryFileIsAppliedFirst(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	f.read("d/a")
	id := f.stored(t).Rows[0].ID
	for i := range maxAside + 20 {
		f.putAside(t, fmt.Sprintf("hadron-pii-missed-%03d.json", i), queue{Rows: []waiting{f.waitingRow(fmt.Sprintf("d/m%d", i), 0)}})
	}
	f.putAside(t, "hadron-pii-sent-k.tmp", queue{Done: []int{id}})
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(f.Dir, "hadron-pii-sent-k.tmp"), old, old); err != nil {
		t.Fatal(err)
	}
	f.pass(time.Hour, nil)
	f.read("x")
	for _, r := range f.rows {
		if r.Path == "d/a" {
			t.Fatal("d/a was sent again")
		}
	}
}

// Files that cannot be read do not use up the cap on files.
func TestUnreadableFilesDoNotUseUpTheCap(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	for i := range maxAside + 5 {
		if err := os.Mkdir(filepath.Join(f.Dir, fmt.Sprintf("hadron-pii-missed-0%03d.json", i)), 0o700); err != nil { // cannot be read as a file
			t.Fatal(err)
		}
	}
	f.putAside(t, "hadron-pii-missed-z.json", queue{Rows: []waiting{f.waitingRow("d/last", time.Minute)}})
	f.read("x")
	if q := f.stored(t); !slices.ContainsFunc(q.Rows, func(w waiting) bool { return w.Row.Path == "d/last" }) {
		t.Fatalf("d/last was not taken in, so the unreadable files used up the cap; rows %d, unreadable entries are directories %d", len(q.Rows), maxAside+5)
	}
}

// A directory full of files that cannot be read does not make a run open them
// all (only maxLooked of them), and a later run reaches the files behind them
// only once those are gone.
func TestAnUnreadableCrowdIsOpenedOnlyUpToTheBound(t *testing.T) {
	f := newFake(t)
	f.read("x")
	f.err = errors.New("down")
	for i := range maxLooked + 5 {
		if err := os.Mkdir(filepath.Join(f.Dir, fmt.Sprintf("hadron-pii-missed-0%04d.json", i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.putAside(t, "hadron-pii-missed-z.json", queue{Rows: []waiting{f.waitingRow("d/last", time.Minute)}})
	f.read("x")
	for _, w := range f.stored(t).Rows {
		if w.Row.Path == "d/last" {
			t.Fatal("d/last was reached: the run opened more files than its bound")
		}
	}
	if len(f.files(t)) != maxLooked+6 {
		t.Fatalf("%d files", len(f.files(t)))
	}
}
