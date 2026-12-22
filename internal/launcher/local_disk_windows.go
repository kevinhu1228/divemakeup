//go:build windows

package launcher

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32DiskSpace       = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceExW = kernel32DiskSpace.NewProc("GetDiskFreeSpaceExW")
)

func freeDiskBytes(dir string) (uint64, bool) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var freeBytesAvailable uint64
	r1, _, _ := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeBytesAvailable)),
		0,
		0,
	)
	if r1 == 0 {
		return 0, false
	}
	return freeBytesAvailable, true
}

const (
	fileFlagOpenReparsePoint = 0x00200000
	fileFlagBackupSemantics  = 0x02000000
)

func openRegularWinNoFollow(path string, access uint32, errLabel string) (*os.File, os.FileInfo, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %s", errLocalDiskIO, errLabel)
	}
	h, err := syscall.CreateFile(
		p,
		access,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL|fileFlagOpenReparsePoint|fileFlagBackupSemantics,
		0,
	)
	if err != nil {
		if err == syscall.ERROR_FILE_NOT_FOUND || err == syscall.ERROR_PATH_NOT_FOUND {
			return nil, nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		return nil, nil, fmt.Errorf("%w: %s", errLocalDiskIO, errLabel)
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		_ = syscall.CloseHandle(h)
		return nil, nil, fmt.Errorf("%w: stat regular file", errLocalDiskIO)
	}
	if info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = syscall.CloseHandle(h)
		return nil, nil, errLocalSymlinkBlocked
	}
	if info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0 {
		_ = syscall.CloseHandle(h)
		return nil, nil, fmt.Errorf("%w: not regular file", errLocalDiskIO)
	}
	f := os.NewFile(uintptr(h), path)
	ffi, err := f.Stat()
	if err != nil || !ffi.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%w: not regular file", errLocalDiskIO)
	}
	return f, ffi, nil
}

func openRegularNoFollow(path string) (*os.File, os.FileInfo, error) {
	return openRegularWinNoFollow(path, syscall.GENERIC_READ, "open regular file")
}

func openRegularRDWRNoFollow(path string) (*os.File, os.FileInfo, error) {
	return openRegularWinNoFollow(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE, "open regular file rw")
}
