//go:build !windows

package delivery

import "syscall"

func mkfifo4789(path string) error { return syscall.Mkfifo(path, 0o600) }
