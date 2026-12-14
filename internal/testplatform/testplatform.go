// Package testplatform holds the helpers tests use to state the supported macOS test boundary
// (hadron-cli#3848): which tests are Linux-only and skip elsewhere, and the fixtures that must resolve
// a platform's path or directory conventions before a test compares paths. It is imported by tests only.
package testplatform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// RequireLinux skips t on every OS but Linux. why names the Linux-only behavior the test exercises
// (for example "worker launches pin the agent by pidfd"), so a macOS run lists what it did not cover.
// Use it only where the product refuses, or deliberately degrades, off Linux; a portability bug in a
// test is fixed, not skipped.
func RequireLinux(t testing.TB, why string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skipf("Linux-only (%s); macOS test boundary, hadron-cli#3848", why)
	}
}

// SkipForIssue skips t on goos with a link to the issue that tracks a real product defect there, so the
// skip is removed when that issue is fixed.
func SkipForIssue(t testing.TB, goos, issue, what string) {
	t.Helper()
	if runtime.GOOS == goos {
		t.Skipf("skipped on %s until %s: %s", goos, issue, what)
	}
}

// RealPath is path with every symlink resolved. On macOS /tmp and the default TMPDIR live behind
// /private symlinks, and code that walks or resolves a path names the /private form; a test that
// compares against such a path builds it from RealPath.
func RealPath(t testing.TB, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolving %s: %v", path, err)
	}
	return real
}

// MkdirTemp is os.MkdirTemp(dir, pattern) with its symlinks resolved (RealPath) and removed when t ends.
func MkdirTemp(t testing.TB, dir, pattern string) string {
	t.Helper()
	d, err := os.MkdirTemp(dir, pattern)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return RealPath(t, d)
}

// IsolateUserCache points os.UserCacheDir inside a fresh directory and returns the cache directory.
// Linux reads XDG_CACHE_HOME; macOS ignores it and uses $HOME/Library/Caches, and Windows uses
// LOCALAPPDATA, so there that variable moves into the fixture too. Without this a macOS or Windows
// test writes under the real user's cache.
func IsolateUserCache(t *testing.T) string {
	t.Helper()
	return isolateUserCache(t, runtime.GOOS)
}

// isolateUserCache is IsolateUserCache with the variables chosen for goos, so a Linux run can pin what
// the other OSes set.
func isolateUserCache(t *testing.T, goos string) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "xdg"))
	switch goos {
	case "darwin":
		t.Setenv("HOME", filepath.Join(root, "home"))
	case "windows":
		t.Setenv("LOCALAPPDATA", filepath.Join(root, "localappdata"))
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		t.Fatalf("os.UserCacheDir: %v", err)
	}
	// Refuse before creating anything: a cache outside the fixture is the caller's.
	if rel, err := filepath.Rel(root, dir); err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("os.UserCacheDir is %q, outside the test's %q", dir, root)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}
