//go:build windows

package bindingcache

import (
	"io"
	"os"
	"path/filepath"
)

// CheckPlain on Windows refuses a symbolic link or junction for the cache directory and the binding file; file modes and uids
// are not owner-only bits there, so there is no ownership or mode to judge.
func (r Reader) CheckPlain(cacheDir string, _ bool) error {
	for _, p := range []string{cacheDir, filepath.Join(cacheDir, FileName)} {
		st, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return untrusted(p, KindLink, "is a symbolic link")
		}
	}
	return nil
}

// ReadPlain on Windows reads the file after CheckPlain's link check: there is no owner or mode to judge from a descriptor there.
func (r Reader) ReadPlain(cacheDir, name string, strict bool, limit int64) ([]byte, error) {
	if err := r.CheckPlain(cacheDir, strict); err != nil {
		return nil, err
	}
	return readBounded(filepath.Join(cacheDir, name), limit)
}

// ReadRegular on Windows reads a regular file bounded; there is no FIFO to wait on there.
func ReadRegular(path string, limit int64, noFollow bool) ([]byte, error) {
	if st, err := os.Lstat(path); err == nil && noFollow && st.Mode()&os.ModeSymlink != 0 {
		return nil, untrusted(path, KindLink, "is a symbolic link")
	}
	return readBounded(path, limit)
}

// ReadGitFile on Windows reads a regular file bounded and refuses a link; there is no owner or mode to judge there.
func (r Reader) ReadGitFile(path string, limit int64) ([]byte, error) {
	return ReadRegular(path, limit, true)
}

func readBounded(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- a binding cache file
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, untrusted(path, KindNotRegular, "is not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, untrusted(path, KindOversize, "is larger than the limit")
	}
	return b, nil
}
