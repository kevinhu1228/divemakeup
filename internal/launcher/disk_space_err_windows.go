//go:build windows

package launcher

import (
	"errors"
	"syscall"
)

const (
	winErrDiskFull       syscall.Errno = 112 // ERROR_DISK_FULL
	winErrHandleDiskFull syscall.Errno = 39  // ERROR_HANDLE_DISK_FULL
)

func isPlatformDiskFullErrno(err error) bool {
	return errors.Is(err, winErrDiskFull) || errors.Is(err, winErrHandleDiskFull)
}
