package launcher

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/buildflags"
	"github.com/web-casa/divemakeup/internal/config"
)

func TestV0713ResumableDownload206And416AndDiskFullAndCancel(t *testing.T) {
	payload := bytes.Repeat([]byte("dive-v0713-resumable-chunk-"), 4096)
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	var calls atomic.Int32
	var sawRange atomic.Bool
	var sawIfRange atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		switch r.URL.Path {
		case "/resume":
			if n == 1 {
				w.Header().Set("ETag", `"etag-v1"`)
				w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
				w.WriteHeader(http.StatusOK)
				cut := len(payload) / 3
				_, _ = w.Write(payload[:cut])
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				// Drop connection mid-stream by hijacking and closing socket.
				if hj, ok := w.(http.Hijacker); ok {
					conn, _, herr := hj.Hijack()
					if herr == nil {
						_ = conn.Close()
					}
				}
				return
			}
			rng := r.Header.Get("Range")
			if strings.HasPrefix(rng, "bytes=") {
				sawRange.Store(true)
			}
			if r.Header.Get("If-Range") == `"etag-v1"` {
				sawIfRange.Store(true)
			}
			var start int
			_, err := fmt.Sscanf(rng, "bytes=%d-", &start)
			if err != nil || start <= 0 || start >= len(payload) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			rest := payload[start:]
			w.Header().Set("ETag", `"etag-v1"`)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(rest)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(rest)

		case "/416":
			if r.Header.Get("Range") != "" {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)

		case "/full":
			w.Header().Set("Content-Length", "1048576")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("x"))
		}
	}))
	defer srv.Close()

	// 1. Simulated mid-stream drop followed by HTTP 206 resume + full SHA-256 verification.
	dir := t.TempDir()
	mgr := NewLocalLLMManager(t.TempDir(), dir, nil, nil)
	mgr.diskFreeFn = func(string) (uint64, bool) { return 10 * 1024 * 1024 * 1024, true }
	dst := filepath.Join(dir, "model.gguf")
	if err := mgr.downloadFileAtomic(context.Background(), srv.URL+"/resume", dst, wantSHA, 0, 1); err == nil {
		t.Fatal("expected first truncated attempt to return error")
	}
	// Temp file and sidecar MUST remain for resume after transient drop.
	scPath := resumeSidecarPath(dir, wantSHA)
	if _, err := os.Stat(scPath); err != nil {
		t.Fatalf("expected resume sidecar preserved after transient drop: %v", err)
	}
	if err := mgr.downloadFileAtomic(context.Background(), srv.URL+"/resume", dst, wantSHA, 0, 1); err != nil {
		t.Fatalf("second resumed download failed: %v", err)
	}
	if !sawRange.Load() || !sawIfRange.Load() {
		t.Fatalf("expected Range and If-Range headers on resume, got range=%v ifRange=%v", sawRange.Load(), sawIfRange.Load())
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("resumed file content mismatch: err=%v len=%d want=%d", err, len(got), len(payload))
	}
	if _, err := os.Stat(scPath); !os.IsNotExist(err) {
		t.Fatalf("expected resume sidecar removed after completion")
	}

	// 2. HTTP 416 falls back immediately to fresh HTTP 200 GET without Range.
	dir416 := t.TempDir()
	tmpPart, err := os.CreateTemp(dir416, ".dive-dl-*")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tmpPart.Write(bytes.Repeat([]byte("Z"), len(payload)+100))
	_ = tmpPart.Close()
	if err := writeResumeSidecar(resumeSidecarPath(dir416, wantSHA), downloadResumeSidecar{
		TempName: filepath.Base(tmpPart.Name()),
		SHA256:   wantSHA,
		ETag:     `"stale"`,
	}); err != nil {
		t.Fatal(err)
	}
	dst416 := filepath.Join(dir416, "model416.gguf")
	if err := mgr.downloadFileAtomic(context.Background(), srv.URL+"/416", dst416, wantSHA, 0, 1); err != nil {
		t.Fatalf("expected 416 fallback to 200 to succeed, got %v", err)
	}
	got416, _ := os.ReadFile(dst416)
	if !bytes.Equal(got416, payload) {
		t.Fatal("416 fallback payload mismatch")
	}

	// 3. Disk-full preflight fails with errLocalDiskFull -> "local_disk_full".
	mgrFull := NewLocalLLMManager(t.TempDir(), t.TempDir(), nil, nil)
	mgrFull.diskFreeFn = func(string) (uint64, bool) { return 10 * 1024 * 1024, true }
	dstFull := filepath.Join(t.TempDir(), "full.gguf")
	if err := mgrFull.downloadFileAtomic(context.Background(), srv.URL+"/full", dstFull, wantSHA, 0, 1); !errors.Is(err, errLocalDiskFull) {
		t.Fatalf("expected errLocalDiskFull, got %v", err)
	}
	if gotCode := classifyLocalLLMError(errLocalDiskFull); gotCode != "local_disk_full" {
		t.Fatalf("expected local_disk_full classification, got %q", gotCode)
	}

	// 4. CancelDownload removes BOTH .dive-dl-* temp file AND .dive-resume-* sidecar.
	cancelCache := t.TempDir()
	binDir := filepath.Join(cancelCache, "bin")
	_ = os.MkdirAll(binDir, 0o700)
	_ = os.WriteFile(filepath.Join(binDir, llamaServerBinaryName()), []byte("stub"), 0o700)
	mgrCancel := NewLocalLLMManager(t.TempDir(), cancelCache, nil, nil)
	mgrCancel.diskFreeFn = func(string) (uint64, bool) { return 10 * 1024 * 1024 * 1024, true }
	started := make(chan struct{})
	mgrCancel.httpCli = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: 1024 * 1024,
				Header:        http.Header{"ETag": []string{`"c1"`}},
				Body: &callbackReadCloser{
					readFn: func(p []byte) (int, error) {
						select {
						case <-started:
						default:
							close(started)
						}
						<-req.Context().Done()
						return 0, req.Context().Err()
					},
				},
			}, nil
		}),
	}
	if _, err := mgrCancel.StartDownload(config.DefaultLocalModelID, false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	<-started
	mgrCancel.CancelDownload()
	entries, _ := os.ReadDir(filepath.Join(cancelCache, "models"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".dive-dl-") || strings.HasPrefix(e.Name(), ".dive-resume-") {
			t.Fatalf("CancelDownload leaked %s", e.Name())
		}
	}
}

func TestV0713RuntimeZipSymlinksManifestCollisionAndProbe(t *testing.T) {
	// 1. Zip intra-dir symlink extraction (multi-hop .dylib + >4-hop rejected/skipped) + manifest.
	zipPath := filepath.Join(t.TempDir(), "rt.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	addReg := func(name, content string) {
		h := &zip.FileHeader{Name: "llama/" + name, Method: zip.Deflate}
		h.SetMode(0o755)
		w, werr := zw.CreateHeader(h)
		if werr != nil {
			t.Fatal(werr)
		}
		_, _ = io.WriteString(w, content)
	}
	addLink := func(name, target string) {
		h := &zip.FileHeader{Name: "llama/" + name, Method: zip.Store}
		h.SetMode(os.ModeSymlink | 0o777)
		w, werr := zw.CreateHeader(h)
		if werr != nil {
			t.Fatal(werr)
		}
		_, _ = io.WriteString(w, target)
	}
	addReg(llamaServerBinaryName(), "fake-bin")
	addReg("libllama.1.2.0.dylib", "dylib-payload")
	addLink("libllama.1.dylib", "libllama.1.2.0.dylib")
	addLink("libllama.dylib", "libllama.1.dylib")
	addLink("libh4.dylib", "libh3.dylib")
	addLink("libh3.dylib", "libh2.dylib")
	addLink("libh2.dylib", "libh1.dylib")
	addLink("libh1.dylib", "libllama.1.2.0.dylib")
	addLink("libh5.dylib", "libh4.dylib") // 5 hops -> skipped
	_ = zw.Close()
	_ = zf.Close()

	outBin := filepath.Join(t.TempDir(), "bin")
	if err := extractLlamaRuntimeArchive(zipPath, "zip", outBin); err != nil {
		t.Fatalf("zip extract failed: %v", err)
	}
	requireRegular(t, filepath.Join(outBin, "libllama.1.dylib"), "dylib-payload")
	requireRegular(t, filepath.Join(outBin, "libllama.dylib"), "dylib-payload")
	requireRegular(t, filepath.Join(outBin, "libh4.dylib"), "dylib-payload")
	if _, err := os.Lstat(filepath.Join(outBin, "libh5.dylib")); !os.IsNotExist(err) {
		t.Fatal("5-hop symlink chain must NOT be materialized")
	}
	manBytes, err := os.ReadFile(filepath.Join(outBin, runtimeManifestFilename))
	if err != nil {
		t.Fatalf("expected runtime manifest: %v", err)
	}
	var man runtimeManifest
	if err := json.Unmarshal(manBytes, &man); err != nil || len(man.Files[llamaServerBinaryName()]) != 64 {
		t.Fatalf("invalid runtime manifest: %s err=%v", string(manBytes), err)
	}

	// 2. Case-insensitive basename collision MUST fail extraction explicitly.
	colTar := writeRuntimeTar(t, []tar.Header{
		{Typeflag: tar.TypeReg, Name: "llama/" + llamaServerBinaryName()},
		{Typeflag: tar.TypeReg, Name: "llama/libLlama.so.1"},
		{Typeflag: tar.TypeReg, Name: "llama/libllama.so.1"},
	})
	if err := extractLlamaRuntimeArchive(colTar, "tar.gz", filepath.Join(t.TempDir(), "bin-col")); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("expected case-insensitive collision error, got %v", err)
	}

	// 3. probeLlamaRuntimeBinary MUST reject #! scripts fail-closed.
	shPath := filepath.Join(t.TempDir(), llamaServerBinaryName())
	if err := os.WriteFile(shPath, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := probeLlamaRuntimeBinary(context.Background(), shPath); !errors.Is(err, errLocalRuntimeProbeFailed) {
		t.Fatalf("expected errLocalRuntimeProbeFailed on shebang script, got %v", err)
	}

	// 4. Broken cached runtime self-heals by wiping cacheDir/bin and re-downloading.
	if !buildflags.DisableExternalRuntimeDownload {
		rtSpec, supported := config.CuratedLlamaRuntime(runtime.GOOS, runtime.GOARCH)
		if supported {
			cacheDir := t.TempDir()
			binDir := filepath.Join(cacheDir, "bin")
			_ = os.MkdirAll(binDir, 0o700)
			if err := os.WriteFile(filepath.Join(binDir, llamaServerBinaryName()), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			mgr := NewLocalLLMManager(t.TempDir(), cacheDir, nil, nil)
			mgr.diskFreeFn = func(string) (uint64, bool) { return 10 * 1024 * 1024 * 1024, true }
			var probeCalls atomic.Int32
			mgr.probeFn = func(_ context.Context, p string) error {
				if probeCalls.Add(1) == 1 {
					return errLocalRuntimeProbeFailed
				}
				return probeLlamaRuntimeBinary(context.Background(), p)
			}
			var downloadedRuntime atomic.Bool
			mgr.httpCli = &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.String() == rtSpec.URL {
						downloadedRuntime.Store(true)
						return nil, errors.New("stop-after-runtime-redownload-triggered")
					}
					return nil, errors.New("unexpected-url")
				}),
			}
			spec, _ := config.LookupLocalModel(config.DefaultLocalModelID)
			modelsDir := filepath.Join(cacheDir, "models")
			_ = os.MkdirAll(modelsDir, 0o700)
			_ = mgr.runDownloadPipeline(context.Background(), 1, spec, false, modelsDir)
			if !downloadedRuntime.Load() {
				t.Fatal("expected broken cached runtime to trigger wipe & re-download")
			}
			if _, err := os.Stat(filepath.Join(binDir, llamaServerBinaryName())); !os.IsNotExist(err) {
				t.Fatal("expected broken cached runtime binary to be wiped before re-download")
			}
		}
	}
}

func TestV0713StartWaitAbortedByConcurrentStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub sleep test is Unix-only")
	}
	cacheDir := t.TempDir()
	binDir := filepath.Join(cacheDir, "bin")
	modelsDir := filepath.Join(cacheDir, "models")
	_ = os.MkdirAll(binDir, 0o700)
	_ = os.MkdirAll(modelsDir, 0o700)
	binPath := filepath.Join(binDir, llamaServerBinaryName())
	// Use exec so SIGTERM kills the sleeping process directly without leaving a grandchild holding stderr open.
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	gguf := filepath.Join(modelsDir, "dummy.gguf")
	if err := os.WriteFile(gguf, []byte("gguf"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewLocalLLMManager(t.TempDir(), cacheDir, nil, nil)
	mgr.probeFn = func(context.Context, string) error { return nil }
	mgr.startupTimeout = 120 * time.Second

	startErrCh := make(chan error, 1)
	go func() {
		_, err := mgr.Start(context.Background(), "", gguf, "", config.LocalAccelCPU, 0, 4096)
		startErrCh <- err
	}()

	// Wait briefly until Start has spawned the child and entered the /health wait loop.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		hasCancel := mgr.startCancel != nil
		hasProc := mgr.proc != nil
		mgr.mu.Unlock()
		if hasCancel && hasProc {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	t0 := time.Now()
	if err := mgr.Stop(context.Background()); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	elapsed := time.Since(t0)
	if elapsed > 300*time.Millisecond {
		t.Fatalf("Stop() took %v to interrupt 120s Start(), want <= 300ms", elapsed)
	}
	select {
	case err := <-startErrCh:
		if err == nil || err.Error() != "local_llm_err:canceled" {
			t.Fatalf("expected Start() to exit with local_llm_err:canceled, got %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("Start() did not return after Stop()")
	}
}

type cancelAfterChecksCtx struct {
	context.Context
	cancelAfter int32
	checks      atomic.Int32
}

func (c *cancelAfterChecksCtx) Err() error {
	if c.checks.Add(1) > c.cancelAfter {
		return context.Canceled
	}
	return nil
}

func TestV0713StartVerifiesRuntimeManifestAndProbe(t *testing.T) {
	srvName := llamaServerBinaryName()
	shaOf := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}

	// 1. Tampered manifest-listed binary MUST fail closed with local_llm_err:sha256_mismatch.
	cacheTampered := t.TempDir()
	binTampered := filepath.Join(cacheTampered, "bin")
	modelsTampered := filepath.Join(cacheTampered, "models")
	_ = os.MkdirAll(binTampered, 0o700)
	_ = os.MkdirAll(modelsTampered, 0o700)
	goodBin := []byte("authentic-llama-server")
	_ = os.WriteFile(filepath.Join(binTampered, srvName), []byte("tampered-llama-server"), 0o700)
	if err := writeRuntimeManifest(binTampered, map[string]string{srvName: shaOf(goodBin)}); err != nil {
		t.Fatal(err)
	}
	gguf := filepath.Join(modelsTampered, "dummy.gguf")
	_ = os.WriteFile(gguf, []byte("gguf"), 0o600)
	mgr := NewLocalLLMManager(t.TempDir(), cacheTampered, nil, nil)
	mgr.probeFn = func(context.Context, string) error {
		t.Fatal("probeFn must NOT run when manifest verification fails")
		return nil
	}
	if _, err := mgr.Start(context.Background(), "", gguf, "", config.LocalAccelCPU, 0, 4096); err == nil || err.Error() != "local_llm_err:sha256_mismatch" {
		t.Fatalf("expected local_llm_err:sha256_mismatch on tampered manifest binary, got %v", err)
	}

	// 2. Missing manifest-listed file MUST fail closed with local_llm_err:sha256_mismatch.
	_ = os.WriteFile(filepath.Join(binTampered, srvName), goodBin, 0o700)
	if err := writeRuntimeManifest(binTampered, map[string]string{
		srvName:             shaOf(goodBin),
		"libmissing.so.1.0": shaOf([]byte("missing")),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Start(context.Background(), "", gguf, "", config.LocalAccelCPU, 0, 4096); err == nil || err.Error() != "local_llm_err:sha256_mismatch" {
		t.Fatalf("expected local_llm_err:sha256_mismatch on missing manifest file, got %v", err)
	}

	// 3. Symlink .runtime-manifest.json MUST fail closed with local_llm_err:symlink_blocked.
	if runtime.GOOS != "windows" {
		victim := filepath.Join(cacheTampered, "real-manifest.json")
		_ = os.WriteFile(victim, []byte(`{"files":{}}`), 0o600)
		manPath := filepath.Join(binTampered, runtimeManifestFilename)
		_ = os.Remove(manPath)
		if err := os.Symlink(victim, manPath); err == nil {
			if _, err := mgr.Start(context.Background(), "", gguf, "", config.LocalAccelCPU, 0, 4096); err == nil || err.Error() != "local_llm_err:symlink_blocked" {
				t.Fatalf("expected local_llm_err:symlink_blocked on symlink manifest, got %v", err)
			}
		}
	}

	// 4. Pre-v0.7.13 manifest missing repaired SONAME refreshes manifest atomically once verified;
	//    a tampered non-manifest SONAME sibling MUST fail closed with local_llm_err:sha256_mismatch.
	cacheSoname := t.TempDir()
	binSoname := filepath.Join(cacheSoname, "bin")
	modelsSoname := filepath.Join(cacheSoname, "models")
	_ = os.MkdirAll(binSoname, 0o700)
	_ = os.MkdirAll(modelsSoname, 0o700)
	libBytes := []byte("verified-libllama-bytes")
	_ = os.WriteFile(filepath.Join(binSoname, srvName), goodBin, 0o700)
	_ = os.WriteFile(filepath.Join(binSoname, "libllama.so.1.2.0"), libBytes, 0o700)
	if err := writeRuntimeManifest(binSoname, map[string]string{
		srvName:             shaOf(goodBin),
		"libllama.so.1.2.0": shaOf(libBytes),
	}); err != nil {
		t.Fatal(err)
	}
	gguf2 := filepath.Join(modelsSoname, "dummy.gguf")
	_ = os.WriteFile(gguf2, []byte("gguf"), 0o600)
	var probeRan atomic.Bool
	mgrSoname := NewLocalLLMManager(t.TempDir(), cacheSoname, nil, nil)
	mgrSoname.probeFn = func(context.Context, string) error {
		probeRan.Store(true)
		return errLocalRuntimeProbeFailed
	}
	if _, err := mgrSoname.Start(context.Background(), "", gguf2, "", config.LocalAccelCPU, 0, 4096); err == nil || err.Error() != "local_llm_err:runtime_probe_failed" {
		t.Fatalf("expected Start() to pass manifest refresh and hit probeFn, got %v", err)
	}
	if !probeRan.Load() {
		t.Fatal("expected probeFn to run after valid manifest + repaired SONAME")
	}
	refreshedRaw, err := os.ReadFile(filepath.Join(binSoname, runtimeManifestFilename))
	if err != nil {
		t.Fatalf("read refreshed manifest: %v", err)
	}
	var refreshed runtimeManifest
	if err := json.Unmarshal(refreshedRaw, &refreshed); err != nil {
		t.Fatalf("unmarshal refreshed manifest: %v", err)
	}
	if refreshed.Files["libllama.so.1"] != shaOf(libBytes) {
		t.Fatalf("expected refreshed manifest to record libllama.so.1=%s, got %q", shaOf(libBytes), refreshed.Files["libllama.so.1"])
	}

	// Now remove libllama.so.1 from manifest and place a tampered libllama.so.1 on disk.
	if err := writeRuntimeManifest(binSoname, map[string]string{
		srvName:             shaOf(goodBin),
		"libllama.so.1.2.0": shaOf(libBytes),
	}); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(binSoname, "libllama.so.1"), []byte("tampered-soname"), 0o700)
	probeRan.Store(false)
	if _, err := mgrSoname.Start(context.Background(), "", gguf2, "", config.LocalAccelCPU, 0, 4096); err == nil || err.Error() != "local_llm_err:sha256_mismatch" {
		t.Fatalf("expected tampered non-manifest SONAME to fail with local_llm_err:sha256_mismatch, got %v", err)
	}
	if probeRan.Load() {
		t.Fatal("probeFn must NOT run when non-manifest SONAME is tampered")
	}

	// 5. Tampered #! script without manifest MUST be rejected by probeLlamaRuntimeBinary inside Start().
	cacheSh := t.TempDir()
	binSh := filepath.Join(cacheSh, "bin")
	modelsSh := filepath.Join(cacheSh, "models")
	_ = os.MkdirAll(binSh, 0o700)
	_ = os.MkdirAll(modelsSh, 0o700)
	_ = os.WriteFile(filepath.Join(binSh, srvName), []byte("#!/bin/sh\nexit 0\n"), 0o700)
	ggufSh := filepath.Join(modelsSh, "dummy.gguf")
	_ = os.WriteFile(ggufSh, []byte("gguf"), 0o600)
	mgrSh := NewLocalLLMManager(t.TempDir(), cacheSh, nil, nil)
	if _, err := mgrSh.Start(context.Background(), "", ggufSh, "", config.LocalAccelCPU, 0, 4096); err == nil || err.Error() != "local_llm_err:runtime_probe_failed" {
		t.Fatalf("expected Start() to reject shebang script with local_llm_err:runtime_probe_failed, got %v", err)
	}
}

func TestV0713DownloadPipelineCancelDoesNotDeleteHealthyBinDir(t *testing.T) {
	spec, ok := config.LookupLocalModel(config.DefaultLocalModelID)
	if !ok {
		t.Fatal("default local model missing")
	}

	cacheDir := t.TempDir()
	binDir := filepath.Join(cacheDir, "bin")
	modelsDir := filepath.Join(cacheDir, "models")
	_ = os.MkdirAll(binDir, 0o700)
	_ = os.MkdirAll(modelsDir, 0o700)
	rtPath := filepath.Join(binDir, llamaServerBinaryName())
	if err := os.WriteFile(rtPath, []byte("healthy-runtime"), 0o700); err != nil {
		t.Fatal(err)
	}

	mgr := NewLocalLLMManager(t.TempDir(), cacheDir, nil, nil)
	mgr.diskFreeFn = func(string) (uint64, bool) { return 10 * 1024 * 1024 * 1024, true }

	// Case 1: ctx already cancelled before repairRuntimeSonames.
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := mgr.runDownloadPipeline(cancelledCtx, 1, spec, false, modelsDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from pre-cancelled repairRuntimeSonames, got %v", err)
	}
	if _, err := os.Stat(rtPath); err != nil {
		t.Fatalf("healthy binDir MUST NOT be deleted on pre-cancelled repairRuntimeSonames: %v", err)
	}

	// Case 2: ctx cancelled while probeFn is running.
	probeCtx, probeCancel := context.WithCancel(context.Background())
	mgr.probeFn = func(ctx context.Context, _ string) error {
		probeCancel()
		return errLocalRuntimeProbeFailed
	}
	if err := mgr.runDownloadPipeline(probeCtx, 1, spec, false, modelsDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled when ctx cancelled during probe, got %v", err)
	}
	if got, err := os.ReadFile(rtPath); err != nil || string(got) != "healthy-runtime" {
		t.Fatalf("healthy binDir MUST NOT be deleted on cancelled probe: got=%q err=%v", string(got), err)
	}
}

func TestV0713StopInterruptsVerifyAndLargeFileSHA256Ctx(t *testing.T) {
	// 1. Deterministic mid-file cancellation of verifyRegularFileSHA256Ctx across 128 KiB chunks.
	tmpFile := filepath.Join(t.TempDir(), "large.gguf")
	data := bytes.Repeat([]byte("A"), 2*1024*1024)
	if err := os.WriteFile(tmpFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	wantSHA := hex.EncodeToString(sum[:])

	ctx := &cancelAfterChecksCtx{Context: context.Background(), cancelAfter: 2}
	t0 := time.Now()
	if _, err := verifyRegularFileSHA256Ctx(ctx, tmpFile, wantSHA); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from mid-file verifyRegularFileSHA256Ctx, got %v", err)
	}
	if elapsed := time.Since(t0); elapsed > 200*time.Millisecond {
		t.Fatalf("verifyRegularFileSHA256Ctx cancel took %v, want <= 200ms", elapsed)
	}
	if ctx.checks.Load() != 3 {
		t.Fatalf("expected cancellation on 3rd ctx.Err() check (chunk 2), got %d", ctx.checks.Load())
	}

	// 2. Concurrent Stop() cancels Start()'s early startCtx immediately during pre-spawn verification.
	cacheDir := t.TempDir()
	binDir := filepath.Join(cacheDir, "bin")
	modelsDir := filepath.Join(cacheDir, "models")
	_ = os.MkdirAll(binDir, 0o700)
	_ = os.MkdirAll(modelsDir, 0o700)
	_ = os.WriteFile(filepath.Join(binDir, llamaServerBinaryName()), []byte("stub"), 0o700)
	gguf := filepath.Join(modelsDir, "dummy.gguf")
	_ = os.WriteFile(gguf, []byte("gguf"), 0o600)

	mgr := NewLocalLLMManager(t.TempDir(), cacheDir, nil, nil)
	enteredProbe := make(chan struct{})
	mgr.probeFn = func(pCtx context.Context, _ string) error {
		close(enteredProbe)
		<-pCtx.Done()
		return pCtx.Err()
	}

	startErrCh := make(chan error, 1)
	go func() {
		_, err := mgr.Start(context.Background(), "", gguf, "", config.LocalAccelCPU, 0, 4096)
		startErrCh <- err
	}()
	select {
	case <-enteredProbe:
	case <-time.After(1 * time.Second):
		t.Fatal("Start() did not reach probeFn")
	}

	t1 := time.Now()
	if err := mgr.Stop(context.Background()); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if elapsed := time.Since(t1); elapsed > 200*time.Millisecond {
		t.Fatalf("Stop() took %v to interrupt Start() during verification, want <= 200ms", elapsed)
	}
	select {
	case err := <-startErrCh:
		if err == nil || err.Error() != "local_llm_err:canceled" {
			t.Fatalf("expected Start() to exit with local_llm_err:canceled, got %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("Start() did not return after Stop()")
	}
}
