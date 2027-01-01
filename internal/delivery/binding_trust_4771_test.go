//go:build !windows

package delivery

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/bindingcache"
)

// The readers that ACT (the deliverer's Bound, the poller's WorktreeBinding, the relaunch's WorktreeBindingIdentity, the terminal
// record) read through the one trusted reader (cli#4771): a planted, loose-mode, foreign-owned, linked or FIFO file is found and
// not believed: unusable with the reason, never "no binding" and never a fallback.

const goodBinding4771 = `{"workerId":"w1","sessionId":"s1","appId":"a1","server":"https://x"}`

func asUID4771(t *testing.T, uid int) {
	t.Helper()
	prev := cacheReader
	cacheReader = bindingcache.Reader{UID: func() int { return uid }}
	t.Cleanup(func() { cacheReader = prev })
}

// plain plants <dir>/.hadron-team/<name> with the modes given.
func plainWith4771(t *testing.T, name, body string, dirMode, fileMode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	cache := filepath.Join(dir, plainCacheName)
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(cache, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	if err := os.Chmod(p, fileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cache, dirMode); err != nil {
		t.Fatal(err)
	}
	return dir
}

// gitWith plants a worktree whose .git directory holds the binding with the mode given.
func gitWith4771(t *testing.T, body string, fileMode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	git := filepath.Join(dir, ".git")
	if err := os.Mkdir(git, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(git, bindingFileName)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	if err := os.Chmod(p, fileMode); err != nil {
		t.Fatal(err)
	}
	return dir
}

// withinTimeout fails fast: a read that waits on a FIFO must never hang CI.
func withinTimeout4771(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited")
	}
}

type planted4771 struct {
	name string
	make func(t *testing.T) (worktree string)
	why  string
}

// plantedPlain is each way a plain directory's binding cache can be planted, against the reader's own uid.
func plantedPlain4771() []planted4771 {
	return []planted4771{
		{"group-writable file", func(t *testing.T) string { return plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o660) }, "can be written by group or others"},
		{"others-writable file", func(t *testing.T) string { return plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o602) }, "can be written by group or others"},
		{"group-writable directory", func(t *testing.T) string { return plainWith4771(t, bindingFileName, goodBinding4771, 0o770, 0o600) }, "can be written by group or others"},
		{"symbolic link out", func(t *testing.T) string {
			dir := plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o600)
			p := filepath.Join(dir, plainCacheName, bindingFileName)
			_ = os.Remove(p)
			other := filepath.Join(t.TempDir(), "elsewhere")
			_ = os.WriteFile(other, []byte(goodBinding4771), 0o600) // #nosec G306 -- a fixture
			if err := os.Symlink(other, p); err != nil {
				t.Fatal(err)
			}
			return dir
		}, "symbolic link"},
		{"FIFO", func(t *testing.T) string {
			dir := plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o600)
			p := filepath.Join(dir, plainCacheName, bindingFileName)
			_ = os.Remove(p)
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Fatal(err)
			}
			return dir
		}, "not a regular file"},
	}
}

func TestPlainBindingIsReadOnlyThroughTheTrustedReader4771(t *testing.T) {
	t.Run("trusted file reads as before", func(t *testing.T) {
		dir := plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o600)
		if w, s := boundIDs(dir); w != "w1" || s != "s1" {
			t.Fatalf("a trusted cache names its worker: %q %q", w, s)
		}
		if b := WorktreeBinding(dir); b.Unusable || b.WorkerID != "w1" || b.NotTrusted != "" {
			t.Errorf("WorktreeBinding: %+v", b)
		}
		if id := WorktreeBindingIdentity(dir); !id.Usable || id.NotTrusted != "" {
			t.Errorf("WorktreeBindingIdentity: %+v", id)
		}
	})
	t.Run("no cache is no binding", func(t *testing.T) {
		dir := t.TempDir()
		if w, s := boundIDs(dir); w != "" || s != "" {
			t.Fatalf("a plain directory with no cache has no binding: %q %q", w, s)
		}
		if id := WorktreeBindingIdentity(dir); id.NotTrusted != "" || id.Usable {
			t.Errorf("no cache: %+v", id)
		}
	})
	for _, c := range plantedPlain4771() {
		t.Run(c.name+" is refused, never no binding", func(t *testing.T) {
			dir := c.make(t)
			withinTimeout4771(t, func() {
				if w, _ := boundIDs(dir); w != unusableBinding {
					t.Errorf("boundIDs must be unusable, got %q", w)
				}
				if BoundWorker(dir) == "" {
					t.Error("BoundWorker must not read a planted cache as no binding")
				}
				b := WorktreeBinding(dir)
				if !b.Unusable || !strings.Contains(b.NotTrusted, c.why) {
					t.Errorf("WorktreeBinding must name %q: %+v", c.why, b)
				}
				id := WorktreeBindingIdentity(dir)
				if id.Usable || !strings.Contains(id.NotTrusted, c.why) || id.WorkerID != "" {
					t.Errorf("WorktreeBindingIdentity must refuse with %q and supply no identity: %+v", c.why, id)
				}
			})
		})
	}
	t.Run("another owner is refused with both uids", func(t *testing.T) {
		dir := plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o600)
		asUID4771(t, os.Geteuid()+1)
		b := WorktreeBinding(dir)
		if !b.Unusable || !strings.Contains(b.NotTrusted, "owned by another user (uid") || !strings.Contains(b.NotTrusted, "read as uid") {
			t.Errorf("the refusal names the owner and the reader: %+v", b)
		}
		if id := WorktreeBindingIdentity(dir); id.Usable || id.NotTrusted == "" {
			t.Errorf("a host running as another user holds with the typed reason, not a silent refusal: %+v", id)
		}
	})
}

// A worktree's git-dir binding is read through the same reader: a link, a FIFO, a loose mode, another owner is refused; a `.git`
// pointer that is a FIFO is refused, not waited on.
func TestGitDirBindingIsReadOnlyThroughTheTrustedReader4771(t *testing.T) {
	t.Run("trusted file reads as before", func(t *testing.T) {
		dir := gitWith4771(t, goodBinding4771, 0o600)
		if w, s := boundIDs(dir); w != "w1" || s != "s1" {
			t.Fatalf("a trusted binding names its worker: %q %q", w, s)
		}
		if id := WorktreeBindingIdentity(dir); !id.Usable {
			t.Errorf("a complete binding is usable: %+v", id)
		}
	})
	cases := map[string]struct {
		make func(t *testing.T) string
		why  string
	}{
		"group-writable file":  {func(t *testing.T) string { return gitWith4771(t, goodBinding4771, 0o660) }, "can be written by group or others"},
		"others-writable file": {func(t *testing.T) string { return gitWith4771(t, goodBinding4771, 0o602) }, "can be written by group or others"},
		"symbolic link": {func(t *testing.T) string {
			dir := gitWith4771(t, goodBinding4771, 0o600)
			p := filepath.Join(dir, ".git", bindingFileName)
			real := filepath.Join(t.TempDir(), "real")
			_ = os.WriteFile(real, []byte(goodBinding4771), 0o600) // #nosec G306 -- a fixture
			_ = os.Remove(p)
			_ = os.Symlink(real, p)
			return dir
		}, "symbolic link"},
		"FIFO": {func(t *testing.T) string {
			dir := gitWith4771(t, goodBinding4771, 0o600)
			p := filepath.Join(dir, ".git", bindingFileName)
			_ = os.Remove(p)
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Fatal(err)
			}
			return dir
		}, "not a regular file"},
		"oversize": {func(t *testing.T) string { return gitWith4771(t, strings.Repeat("x", maxTerminalRecord+10), 0o600) }, "larger than"},
	}
	for name, c := range cases {
		t.Run(name+" is refused, never no binding", func(t *testing.T) {
			dir := c.make(t)
			withinTimeout4771(t, func() {
				b := WorktreeBinding(dir)
				if !b.Unusable || !strings.Contains(b.NotTrusted, c.why) {
					t.Errorf("WorktreeBinding must name %q: %+v", c.why, b)
				}
				if id := WorktreeBindingIdentity(dir); id.Usable || !strings.Contains(id.NotTrusted, c.why) {
					t.Errorf("WorktreeBindingIdentity must refuse with %q: %+v", c.why, id)
				}
			})
		})
	}
	t.Run("another owner", func(t *testing.T) {
		dir := gitWith4771(t, goodBinding4771, 0o600)
		asUID4771(t, os.Geteuid()+1)
		if b := WorktreeBinding(dir); !b.Unusable || !strings.Contains(b.NotTrusted, "owned by another user") {
			t.Errorf("another owner: %+v", b)
		}
	})
	t.Run("a .git pointer that is a FIFO is refused, not waited on", func(t *testing.T) {
		dir := t.TempDir()
		if err := syscall.Mkfifo(filepath.Join(dir, ".git"), 0o600); err != nil {
			t.Fatal(err)
		}
		withinTimeout4771(t, func() {
			if w, _ := boundIDs(dir); w != unusableBinding {
				t.Errorf("a FIFO .git pointer is unusable, got %q", w)
			}
		})
	})
}

// The terminal record (which selects the terminal that receives typed input) goes through the same reader; its three checks
// stay behind it (plaindir_liveness tests).
func TestTerminalRecordIsReadOnlyThroughTheTrustedReader4771(t *testing.T) {
	const rec = `{"handle":"term_1","wrapperPid":4242}`
	if r, ok := readTerminalRecord(plainWith4771(t, terminalRecordName, rec, 0o700, 0o600)); !ok || r.Handle != "term_1" {
		t.Fatalf("a trusted record reads as before: %+v %v", r, ok)
	}
	for name, c := range map[string]struct{ dir, file os.FileMode }{
		"group-writable file": {0o700, 0o660}, "others-writable file": {0o700, 0o602}, "group-writable directory": {0o770, 0o600},
	} {
		t.Run(name, func(t *testing.T) {
			if r, ok := readTerminalRecord(plainWith4771(t, terminalRecordName, rec, c.dir, c.file)); ok {
				t.Errorf("a loose-mode record must be a hold, never a fallback: %+v", r)
			}
		})
	}
	t.Run("symbolic link and FIFO", func(t *testing.T) {
		dir := plainWith4771(t, terminalRecordName, rec, 0o700, 0o600)
		p := filepath.Join(dir, plainCacheName, terminalRecordName)
		_ = os.Remove(p)
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
		withinTimeout4771(t, func() {
			if _, ok := readTerminalRecord(dir); ok {
				t.Error("a FIFO record must be refused")
			}
		})
		_ = os.Remove(p)
		_ = os.Symlink("/etc/hostname", p)
		if _, ok := readTerminalRecord(dir); ok {
			t.Error("a linked record must be refused")
		}
	})
	t.Run("another owner", func(t *testing.T) {
		dir := plainWith4771(t, terminalRecordName, rec, 0o700, 0o600)
		asUID4771(t, os.Geteuid()+1)
		if _, ok := readTerminalRecord(dir); ok {
			t.Error("a foreign-owned record must be refused")
		}
	})
}

// Another worker's terminal record that was found and not believed may name the recipient's handle: the claim cannot be judged,
// so the delivery holds, as at the merge base; it is never read as no claim (a regression the seats reproduced).
func TestAnotherWorkersRefusedTerminalRecordStillHolds4771(t *testing.T) {
	for name, mode := range map[string]os.FileMode{"group-writable": 0o660, "world-writable": 0o666} {
		t.Run(name, func(t *testing.T) {
			p := newPlainHarness(t)
			other := filepath.Join(t.TempDir(), "ruin-plain")
			if err := os.MkdirAll(other, 0o755); err != nil {
				t.Fatal(err)
			}
			writeRecord(t, other, "term_p")
			if err := os.Chmod(filepath.Join(other, plainCacheName, terminalRecordName), mode); err != nil {
				t.Fatal(err)
			}
			p.d.Registered = func() Registered { return Registered{"Joshua": {p.plain}, "Ruin": {other}} }
			p.wantHold(p.deliver(p.batch()), HoldTerminalClaimed)
			p.wantNoSend()
		})
	}
}

// A .git pointer that cannot be read, and a binding that is not JSON, are found and not believed: an identity that says so, never
// the empty identity a free target has (`team host move` takes that as free).
func TestUnreadableBindingLocationIsNotAFreeIdentity4771(t *testing.T) {
	t.Run("a FIFO .git pointer", func(t *testing.T) {
		dir := t.TempDir()
		if err := syscall.Mkfifo(filepath.Join(dir, ".git"), 0o600); err != nil {
			t.Fatal(err)
		}
		withinTimeout4771(t, func() {
			if id := WorktreeBindingIdentity(dir); id.NotTrusted == "" || id.Usable || id.WorkerID != "" {
				t.Errorf("must refuse with a reason: %+v", id)
			}
		})
	})
	t.Run("an oversize .git pointer", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(strings.Repeat("x", maxTerminalRecord+10)), 0o600); err != nil { // #nosec G306 -- a fixture
			t.Fatal(err)
		}
		if id := WorktreeBindingIdentity(dir); id.NotTrusted == "" {
			t.Errorf("must refuse with a reason: %+v", id)
		}
	})
	for name, dir := range map[string]string{
		"a non-JSON git-dir binding": gitWith4771(t, "not json", 0o600),
		"a non-JSON plain binding":   plainWith4771(t, bindingFileName, "not json", 0o700, 0o600),
	} {
		if id := WorktreeBindingIdentity(dir); id.NotTrusted == "" || id.Usable {
			t.Errorf("%s must refuse with a reason: %+v", name, id)
		}
	}
	if id := WorktreeBindingIdentity(t.TempDir()); id.NotTrusted != "" {
		t.Errorf("a directory with no binding location is still free: %+v", id)
	}
}

// cli#4780: the terminal-claimed hold on another worker's refused record carries that worker's name and a fixed code, never a
// directory path or file content; the hold still covers the same recipients (the same setup holds, as at the merge base).
func TestClaimedHoldCarriesTheWorkerAndACodeNotAPath4780(t *testing.T) {
	cases := map[string]struct {
		code  string
		plant func(t *testing.T, file string)
		uid   bool
	}{
		"loose mode":  {"loose_mode", func(t *testing.T, f string) { _ = os.Chmod(f, 0o666) }, false},
		"link":        {"link", func(t *testing.T, f string) { _ = os.Remove(f); _ = os.Symlink("/etc/hostname", f) }, false},
		"not regular": {"not_regular", func(t *testing.T, f string) { _ = os.Remove(f); _ = syscall.Mkfifo(f, 0o600) }, false},
		"oversize": {"oversize", func(t *testing.T, f string) {
			_ = os.WriteFile(f, []byte(strings.Repeat("x", maxTerminalRecord+10)), 0o600) // #nosec G306 -- a fixture
		}, false},
		"foreign owner": {"foreign_owner", func(t *testing.T, f string) {}, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := newPlainHarness(t)
			other := filepath.Join(t.TempDir(), "ruin-plain-secretpath")
			if err := os.MkdirAll(other, 0o755); err != nil {
				t.Fatal(err)
			}
			writeRecord(t, other, "term_p")
			c.plant(t, filepath.Join(other, plainCacheName, terminalRecordName))
			var events []Event
			p.d.Emit = func(e Event) { events = append(events, e) }
			p.d.Registered = func() Registered { return Registered{"Joshua": {p.plain}, "Ruin": {other}} }
			if c.uid {
				// the recipient's own cache must still read: only the other worker's record is foreign
				asUID4771(t, os.Geteuid()+1)
			}
			p.wantHold(p.deliver(p.batch()), HoldTerminalClaimed)
			p.wantNoSend()
			var cause string
			for _, e := range events {
				if e.Reason == HoldTerminalClaimed {
					cause = e.Cause
				}
			}
			if cause != "Ruin record "+c.code {
				t.Fatalf("the cause is the worker and the code: %q", cause)
			}
			if strings.Contains(cause, other) || strings.Contains(cause, "secretpath") || strings.Contains(cause, "/") {
				t.Errorf("a path leaked into the cause: %q", cause)
			}
		})
	}
	// no hold, no cause: every other outcome carries none
	if (Recipient{claimCause: "x"}).causeFor(Outcome{Kind: Held, Reason: HoldTerminalStale}) != "" {
		t.Error("only a terminal-claimed hold has a cause")
	}
}
