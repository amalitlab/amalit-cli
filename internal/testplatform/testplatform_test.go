package testplatform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// cacheVars are the variables os.UserCacheDir resolves from on the supported test OSes.
var cacheVars = []string{"XDG_CACHE_HOME", "HOME", "LOCALAPPDATA"}

// within reports whether path lies inside dir.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// hadron-cli#3869: whatever the caller's environment names, the cache a test gets is not under it.
func TestIsolateUserCacheLeavesTheCallersCache(t *testing.T) {
	outside := t.TempDir()
	for _, v := range cacheVars {
		t.Setenv(v, outside)
	}
	dir := IsolateUserCache(t)
	if within(outside, dir) {
		t.Fatalf("IsolateUserCache returned %q, inside the caller's %q", dir, outside)
	}
	got, err := os.UserCacheDir()
	if err != nil || got != dir {
		t.Fatalf("os.UserCacheDir = %q, %v; want %q", got, err, dir)
	}
}

// The variable each non-Linux OS resolves its cache from is moved, checked on every OS so a Linux run
// catches its removal. On an OS that does not read it, the fixture check is os.UserCacheDir's XDG path.
func TestIsolateUserCacheMovesEachOSVariable(t *testing.T) {
	for goos, v := range map[string]string{"darwin": "HOME", "windows": "LOCALAPPDATA"} {
		t.Run(goos, func(t *testing.T) {
			if runtime.GOOS != "linux" {
				t.Skip("asks for another OS's variables; the native test covers this one")
			}
			outside := t.TempDir()
			t.Setenv(v, outside)
			isolateUserCache(t, goos)
			if got := os.Getenv(v); got == "" || within(outside, got) {
				t.Fatalf("%s = %q, want a fixture directory", v, got)
			}
		})
	}
}
