//go:build unix

package launcher

import (
	"fmt"
	"strings"
	"syscall"
	"testing"
)

func TestV092PlatformDiskFullErrnoUnix(t *testing.T) {
	wrapped := fmt.Errorf("write /tmp/secret: %w", syscall.ENOSPC)
	if !isDiskFullError(syscall.ENOSPC) {
		t.Fatal("expected syscall.ENOSPC to be recognized as disk full")
	}
	if !isDiskFullError(wrapped) {
		t.Fatal("expected wrapped syscall.ENOSPC to be recognized as disk full")
	}
	if got := classifyLocalLLMError(wrapped); got != "local_disk_full" {
		t.Fatalf("classifyLocalLLMError(ENOSPC) = %q, want local_disk_full", got)
	}
	norm := normalizeDiskFullError("write temp", wrapped)
	if !strings.HasPrefix(norm.Error(), "disk_full: ") || strings.Contains(norm.Error(), "/tmp/secret") {
		t.Fatalf("unexpected normalized ENOSPC error: %q", norm.Error())
	}
	if isDiskFullError(syscall.ECONNRESET) {
		t.Fatal("ECONNRESET must not be classified as disk full")
	}
}
