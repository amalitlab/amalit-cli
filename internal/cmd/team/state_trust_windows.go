//go:build windows

package team

import (
	"fmt"
	"os"
)

// checkPlainCacheTrust on Windows refuses a symbolic link or junction for the cache directory and the binding file; file modes
// and uids are not owner-only bits there (see secureCacheDir), so there is no ownership or mode to judge (cli#4763).
func checkPlainCacheTrust(dir string, _ bool) error {
	for _, p := range []string{dir, dir + string(os.PathSeparator) + bindingFileName} {
		st, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the session binding cache %s cannot be checked: %w", p, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link", p)
		}
	}
	return nil
}

// readTrustedPlainBinding on Windows reads the file after checkPlainCacheTrust's link check: there is no owner or mode to judge
// from a descriptor there (cli#4763).
func readTrustedPlainBinding(dir string, strict bool) ([]byte, error) {
	if err := checkPlainCacheTrust(dir, strict); err != nil {
		return nil, err
	}
	return os.ReadFile(dir + string(os.PathSeparator) + bindingFileName) // #nosec G304 — the plain directory's own cache
}

// readBindingRegular on Windows reads the file as os.ReadFile does: there is no FIFO to wait on there (cli#4769).
func readBindingRegular(path string) ([]byte, error) {
	return os.ReadFile(path) // #nosec G304 -- a worktree's git dir binding
}
