//go:build !mas && !msstore

package launcher

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestV092LocalSTTDiskFullPreflightAndWrap(t *testing.T) {
	sttDiskErr := wrapLocalSTTDiskIO("extract file data", errors.New("no space left on device"))
	if !errors.Is(sttDiskErr, errLocalSTTDiskFull) || !strings.HasPrefix(sttDiskErr.Error(), "disk_full: ") {
		t.Fatalf("unexpected wrapLocalSTTDiskIO result: %v", sttDiskErr)
	}
	if got := classifyLocalSTTError(sttDiskErr); !strings.HasPrefix(got, "disk_full: ") {
		t.Fatalf("classifyLocalSTTError(sttDiskErr) = %q, want disk_full: prefix", got)
	}
	mgr := NewLocalSTTManager(t.TempDir(), nil, nil)
	mgr.diskFreeFn = func(string) (uint64, bool) { return 1024, true }
	mgr.httpCli = &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: 4096,
				Body:          io.NopCloser(bytes.NewReader(make([]byte, 4096))),
				Header:        make(http.Header),
			}, nil
		}),
	}
	dlErr := mgr.downloadAndExtractArchive(
		context.Background(),
		"https://github.com/k2-fsa/sherpa-onnx/releases/download/v2.0.4/test.tar.bz2",
		strings.Repeat("a", 64),
		4096,
		filepath.Join(mgr.cacheDir, "models", "test"),
		nil,
		nil,
	)
	if !errors.Is(dlErr, errLocalSTTDiskFull) || !strings.HasPrefix(dlErr.Error(), "disk_full: ") {
		t.Fatalf("expected errLocalSTTDiskFull with disk_full: prefix from STT preflight, got %v", dlErr)
	}
}
