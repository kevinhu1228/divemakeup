package launcher

import (
	"errors"
	"strings"
)

const diskFullErrPrefix = "disk_full: "

// isDiskFullError reports whether err (or any wrapped error in its chain) indicates
// insufficient disk space across Unix (ENOSPC), Windows (ERROR_DISK_FULL /
// ERROR_HANDLE_DISK_FULL), and common filesystem error messages.
func isDiskFullError(err error) bool {
	if err == nil {
		return false
	}
	if isPlatformDiskFullErrno(err) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "no space left on device") ||
		strings.Contains(low, "not enough space") ||
		strings.Contains(low, "disk full") ||
		strings.Contains(low, "insufficient disk space") ||
		strings.Contains(low, "insufficient free disk space") ||
		strings.HasPrefix(low, "disk_full:") ||
		strings.Contains(low, "disk_full:") ||
		strings.Contains(low, "local_disk_full")
}

// normalizeDiskFullError converts any disk-full error into a sanitized error carrying the
// stable "disk_full: " prefix without echoing raw filesystem paths, URLs, or secrets.
func normalizeDiskFullError(op string, err error) error {
	if !isDiskFullError(err) {
		return err
	}
	label := strings.TrimSpace(op)
	if label == "" {
		return errors.New(diskFullErrPrefix + "insufficient free disk space")
	}
	return errors.New(diskFullErrPrefix + label)
}
