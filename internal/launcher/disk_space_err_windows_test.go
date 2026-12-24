//go:build windows

package launcher

import (
	"fmt"
	"syscall"
	"testing"
)

func TestV092PlatformDiskFullErrnoWindows(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.Errno(112), syscall.Errno(39)} {
		wrapped := fmt.Errorf("write file: %w", errno)
		if !isDiskFullError(errno) || !isDiskFullError(wrapped) {
			t.Fatalf("expected Windows errno %d to be recognized as disk full", errno)
		}
	}
	if isDiskFullError(syscall.WSAECONNRESET) {
		t.Fatal("WSAECONNRESET must not be classified as disk full")
	}
}
