package launcher

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func writeRuntimeTar(t *testing.T, headers []tar.Header) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rt.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		body := []byte("body:" + h.Name)
		if h.Typeflag == tar.TypeSymlink {
			body = nil
		}
		h.Mode, h.Size = 0o755, int64(len(body))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireRegular(t *testing.T, path, want string) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.Mode().IsRegular() {
		t.Fatalf("%s must be a regular file, got %v", path, fi.Mode())
	}
	if raw, _ := os.ReadFile(path); string(raw) != want {
		t.Fatalf("%s = %q, want %q", path, raw, want)
	}
}

// The pinned Linux archive ships libllama.so.1 and friends only as symlinks; dropping them left
// llama-server unable to start.
func TestRuntimeExtractionMaterializesLibraryLinks(t *testing.T) {
	link := func(name, target string) tar.Header {
		return tar.Header{Typeflag: tar.TypeSymlink, Name: "llama/" + name, Linkname: target}
	}
	archive := writeRuntimeTar(t, []tar.Header{
		link("libllama.so", "libllama.so.1"), // chain, listed before its target
		link("libllama.so.1", "libllama.so.1.2.0"),
		{Typeflag: tar.TypeReg, Name: "llama/libllama.so.1.2.0"},
		{Typeflag: tar.TypeReg, Name: "llama/" + llamaServerBinaryName()},
		link("libabs.so.1", "/etc/passwd"),
		link("libup.so.1", "../../outside.so"),
		link("libsub.so.1", "sub/libllama.so.1.2.0"),
		link("libloop1.so", "libloop2.so"),
		link("libloop2.so", "libloop1.so"),
		link("libdangling.so", "libmissing.so"),
	})
	binDir := filepath.Join(t.TempDir(), "bin")
	for _, pass := range []string{"first install", "reinstall"} {
		if err := extractLlamaRuntimeArchive(archive, "tar.gz", binDir); err != nil {
			t.Fatalf("%s: %v", pass, err)
		}
	}
	for _, name := range []string{"libllama.so", "libllama.so.1", "libllama.so.1.2.0"} {
		requireRegular(t, filepath.Join(binDir, name), "body:llama/libllama.so.1.2.0")
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		t.Fatal(err)
	}
	var nonManifest []os.DirEntry
	for _, e := range entries {
		if e.Name() == runtimeManifestFilename {
			continue
		}
		nonManifest = append(nonManifest, e)
	}
	if len(nonManifest) != 4 {
		t.Fatalf("unsafe or unresolvable links must be skipped, got %v", nonManifest)
	}
}

// Runtimes downloaded before the fix are repaired in place, without another download.
func TestRepairRuntimeSonames(t *testing.T) {
	binDir := t.TempDir()
	for _, name := range []string{"libllama.so.1.2.0", "libggml-base.so.1.3.0", "libggml-cpu-x64.so", "libmtmd.1.2.0.dylib", "libhave.so.1.0.0", "libhave.so.1"} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := repairRuntimeSonames(context.Background(), binDir); err != nil {
			t.Fatal(err)
		}
	}
	requireRegular(t, filepath.Join(binDir, "libllama.so.1"), "libllama.so.1.2.0")
	requireRegular(t, filepath.Join(binDir, "libggml-base.so.1"), "libggml-base.so.1.3.0")
	requireRegular(t, filepath.Join(binDir, "libmtmd.1.dylib"), "libmtmd.1.2.0.dylib")
	requireRegular(t, filepath.Join(binDir, "libhave.so.1"), "libhave.so.1") // existing file untouched
	entries, _ := os.ReadDir(binDir)
	if len(entries) != 9 {
		t.Fatalf("unexpected files: %v", entries)
	}
}
