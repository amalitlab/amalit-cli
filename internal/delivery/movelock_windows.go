//go:build windows

package delivery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// openExistingLockFile opens the lock file name inside dir for reading, never
// creating it, refusing reparse points as openLockFile does. A missing file
// is an error that matches os.ErrNotExist (hadron-cli#3809).
func openExistingLockFile(dir, name string) (*os.File, error) {
	dh, err := windows.CreateFile(mustUTF16(dir), windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, fmt.Errorf("opening the session binding location: %w", err)
	}
	defer func() { _ = windows.CloseHandle(dh) }()
	if err := refuseReparse(dh); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, name)
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, fmt.Errorf("opening the host-move lock: %w", err)
	}
	if err := refuseReparse(h); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// tryLockShared takes a shared lock without waiting: false while another
// handle holds the exclusive lock. Closing the handle releases it.
func tryLockShared(f *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}
