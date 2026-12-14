//go:build windows

package team

import (
	"fmt"
	"os"
)

// secureCacheDir on Windows refuses a symbolic link or junction and returns an
// os.Root on the directory, proved the same directory by file identity; file
// modes are not owner-only bits there, so there is nothing to tighten.
//
// The cache is reached by name through cwdRoot, a handle on the working
// directory itself, never by its path (hadron-cli#3876). display names the
// cache in errors.
func secureCacheDir(_ *os.File, cwdRoot *os.Root, name, display string) (*os.Root, error) {
	st, err := cwdRoot.Lstat(name)
	if err != nil {
		return nil, err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil, fmt.Errorf("the session binding cache %s must be a real directory (not a symbolic link)", display)
	}
	root, err := cwdRoot.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if rs, serr := root.Stat("."); serr != nil || !os.SameFile(st, rs) {
		_ = root.Close()
		return nil, fmt.Errorf("the session binding cache %s changed while it was being secured: nothing was changed", display)
	}
	return root, nil
}
