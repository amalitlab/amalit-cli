//go:build !windows

package team

import (
	"fmt"
	"os"
	"syscall"
)

// cacheEuid is os.Geteuid; a test replaces it to stand for "the cache is owned by someone else", which a non-root test cannot
// arrange with chown (cli#4763).
var cacheEuid = os.Geteuid

// SetCacheEuid replaces the uid the cache's owner is compared with, for a test, and returns the function that restores it.
func SetCacheEuid(f func() int) (restore func()) {
	prev := cacheEuid
	cacheEuid = f
	return func() { cacheEuid = prev }
}

// checkPlainCacheTrust judges a plain directory's binding cache BEFORE anything in it is believed (cli#4763, conditions of
// #4763). A git worktree's binding lives in the repository's own git dir, which git itself refuses when another user owns it;
// a plain directory has no such guard, so a directory another user owns or can write must never supply an identity (a planted
// .hadron-team/ in a shared directory such as /tmp would otherwise make a command act as the worker it names).
//
// The cache directory and the binding file in it must each be the real thing (not a symbolic link), owned by the caller, and,
// when strict, not writable by group or others. strict is the READ judgement: a bind (strict false) goes on to tighten the
// directory's mode itself (secureCacheDir), so a mode it can repair is not a refusal there, but a link or another owner always
// is. A path that does not exist is not judged: there is nothing to trust yet.
func checkPlainCacheTrust(dir string, strict bool) error {
	euid := uint32(cacheEuid()) // #nosec G115 — an effective uid is never negative
	for _, p := range []struct {
		path string
		dir  bool
	}{{dir, true}, {dir + string(os.PathSeparator) + bindingFileName, false}} {
		st, err := os.Lstat(p.path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the session binding cache %s cannot be checked: %w", p.path, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link", p.path)
		}
		if p.dir && !st.IsDir() {
			return fmt.Errorf("%s is not a directory", p.path)
		}
		if !p.dir && !st.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p.path)
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); ok && sys.Uid != euid {
			return fmt.Errorf("%s is owned by another user", p.path)
		}
		if strict && st.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s can be written by group or others", p.path)
		}
	}
	return nil
}
