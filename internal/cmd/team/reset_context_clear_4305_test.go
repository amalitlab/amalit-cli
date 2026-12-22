//go:build !windows

package team

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// amalit-cli#4305: the call sites that decide under the binding lock read through the lock's handle, the directory that
// was secured, never through loc.dir's path (#4287 pinned the handle's methods, not the call sites).
//
// swapCacheAfterSecure moves the plain directory's cache away right after the lock's handle is taken on it and puts a
// DECOY directory at the same path: whatever still reads by path now sees the decoy. The handle follows the moved
// directory, so the real files are where the handle says. It returns the loc and the real directory.
func swapCacheAfterSecure(t *testing.T, seedReal, seedDecoy func(real, decoy bindingLoc)) (loc bindingLoc, real string) {
	t.Helper()
	fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
	dir := t.TempDir()
	t.Chdir(dir)
	cache := filepath.Join(dir, plainDirCacheName)
	real = filepath.Join(dir, "moved-cache")
	loc = bindingLoc{dir: cache, plain: true}
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if seedReal != nil {
		seedReal(bindingLoc{dir: cache}, bindingLoc{dir: real})
	}
	restore := afterCacheSecure
	t.Cleanup(func() { afterCacheSecure = restore })
	afterCacheSecure = func(string) {
		if err := os.Rename(cache, real); err != nil {
			t.Error(err)
			return
		}
		if err := os.Mkdir(cache, 0o700); err != nil {
			t.Error(err)
			return
		}
		if seedDecoy != nil {
			seedDecoy(bindingLoc{dir: cache}, bindingLoc{dir: real})
		}
	}
	return loc, real
}

func mustWrite4305[T any](t *testing.T, write func(bindingLoc, T) error, loc bindingLoc, v T) {
	t.Helper()
	if err := write(loc, v); err != nil {
		t.Fatal(err)
	}
}

// recordClearResult reads the request under the lock through the handle: the helper's own request (in the secured
// directory) is found, its checkpoint recorded and the request removed there, while a decoy at the path (another
// session's request) would have made the helper leave everything alone.
func TestRecordClearResultReadsTheRequestThroughTheHandle4305(t *testing.T) {
	started := time.Now().UTC().Add(-time.Minute)
	mine := clearRequest{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: started}
	theirs := clearRequest{Version: 1, SessionID: "sess-other", Checkpoint: cpTwo, StartedAt: started}
	loc, real := swapCacheAfterSecure(t,
		func(cache, _ bindingLoc) { mustWrite4305(t, writeClearRequest, cache, mine) },
		func(decoy, _ bindingLoc) { mustWrite4305(t, writeClearRequest, decoy, theirs) })

	st := resetStatus{Version: 1, SessionID: "sess-1", StartedAt: started, Outcome: resetCleared}
	if err := recordClearResult(loc)(st); err != nil {
		t.Fatal(err)
	}
	got, err := readResetStatus(bindingLoc{dir: real})
	if err != nil || got.Outcome != resetCleared || got.Checkpoint != cpOne {
		t.Fatalf("the record is written in the secured directory with the request's checkpoint (%s): %+v err=%v", cpOne, got, err)
	}
	if _, ok, _ := readClearRequest(bindingLoc{dir: real}); ok {
		t.Fatal("the helper's request is removed from the secured directory")
	}
	if r, ok, _ := readClearRequest(bindingLoc{dir: loc.dir}); !ok || r.SessionID != "sess-other" {
		t.Fatalf("the decoy at the path is untouched: %+v ok=%v", r, ok)
	}
}

// With no request, recordClearResult reads the stored helper record through the handle too: a newer record at the
// path (a decoy) must not stop this helper's record being written in the secured directory.
func TestRecordClearResultReadsTheStoredRecordThroughTheHandle4305(t *testing.T) {
	started := time.Now().UTC().Add(-time.Minute)
	newer := resetStatus{Version: 1, SessionID: "sess-other", Checkpoint: cpTwo, StartedAt: started.Add(time.Hour), Outcome: resetCleared}
	loc, real := swapCacheAfterSecure(t, nil,
		func(decoy, _ bindingLoc) { mustWrite4305(t, writeResetStatus, decoy, newer) })

	st := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: started, Outcome: resetCleared}
	if err := recordClearResult(loc)(st); err != nil {
		t.Fatal(err)
	}
	got, err := readResetStatus(bindingLoc{dir: real})
	if err != nil || got.Checkpoint != cpOne {
		t.Fatalf("the record is written in the secured directory: %+v err=%v", got, err)
	}
}

// launchClear reads the pending request through the handle: nothing stands in the secured directory, so it starts a
// helper there, though a decoy at the path holds a fresh request of a live helper.
func TestLaunchClearReadsThePendingRequestThroughTheHandle4305(t *testing.T) {
	h := &fakeHelpers4173{pid: 4242, token: map[int]string{4242: "T1", 4343: "T2"}, alive: map[int]bool{4242: true, 4343: true}}
	h.install(t)
	standing := req4173(cpTwo, 0)
	standing.HelperPid, standing.HelperStart = 4343, "T2"
	loc, real := swapCacheAfterSecure(t, nil,
		func(decoy, _ bindingLoc) { mustWrite4305(t, writeClearRequest, decoy, standing) })

	if got := launchClear(context.Background(), loc, req4173(cpOne, 0), time.Now); got != clearLaunched {
		t.Fatalf("the pending request is read in the secured directory, where none stands: %v", got)
	}
	if h.starts.Load() != 1 {
		t.Fatalf("one helper started, got %d", h.starts.Load())
	}
	r, ok, err := readClearRequest(bindingLoc{dir: real})
	if err != nil || !ok || r.Checkpoint != cpOne {
		t.Fatalf("the request is written in the secured directory: %+v ok=%v err=%v", r, ok, err)
	}
	if d, ok, _ := readClearRequest(bindingLoc{dir: loc.dir}); !ok || d.Checkpoint != cpTwo {
		t.Fatalf("the decoy at the path is untouched: %+v ok=%v", d, ok)
	}
}
