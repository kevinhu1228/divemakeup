//go:build unix

package launcher

import (
	"fmt"
	"math"
	"os"
	"syscall"
)

func freeDiskBytes(dir string) (uint64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false
	}
	if st.Bsize <= 0 {
		return 0, false
	}
	bsize := uint64(st.Bsize)
	avail := uint64(st.Bavail)
	if avail > 0 && bsize > math.MaxUint64/avail {
		return math.MaxUint64, true
	}
	return avail * bsize, true
}

func openRegularNoFollow(path string) (*os.File, os.FileInfo, error) {
	lfi, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if lfi.Mode()&os.ModeSymlink != 0 {
		return nil, nil, errLocalSymlinkBlocked
	}
	if !lfi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: not regular file", errLocalDiskIO)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open regular file", errLocalDiskIO)
	}
	ffi, err := f.Stat()
	if err != nil || !ffi.Mode().IsRegular() || !os.SameFile(lfi, ffi) {
		_ = f.Close()
		return nil, nil, errLocalSymlinkBlocked
	}
	return f, ffi, nil
}

func openRegularRDWRNoFollow(path string) (*os.File, os.FileInfo, error) {
	lfi, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if lfi.Mode()&os.ModeSymlink != 0 {
		return nil, nil, errLocalSymlinkBlocked
	}
	if !lfi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: not regular file", errLocalDiskIO)
	}
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open regular file rw", errLocalDiskIO)
	}
	ffi, err := f.Stat()
	if err != nil || !ffi.Mode().IsRegular() || !os.SameFile(lfi, ffi) {
		_ = f.Close()
		return nil, nil, errLocalSymlinkBlocked
	}
	return f, ffi, nil
}
