//go:build unix

package launcher

import (
	"errors"
	"syscall"
)

func isPlatformDiskFullErrno(err error) bool {
	return errors.Is(err, syscall.ENOSPC)
}
