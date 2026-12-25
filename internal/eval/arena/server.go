package arena

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ServerOption configures an ArenaServer.
type ServerOption func(*serverConfig)

type serverConfig struct {
	enableCOOPCOEP bool
}

// WithCOOPCOEP enables Cross-Origin-Opener-Policy and
// Cross-Origin-Embedder-Policy headers for WASM/SharedArrayBuffer workloads.
func WithCOOPCOEP(enable bool) ServerOption {
	return func(c *serverConfig) {
		c.enableCOOPCOEP = enable
	}
}

// ArenaServer serves a local Skydive-Arena checkout strictly read-only on
// 127.0.0.1 using os.OpenRoot to prevent path traversal and symlink escapes.
type ArenaServer struct {
	root     *os.Root
	listener net.Listener
	server   *http.Server
	handler  http.Handler
	addr     string

	mu        sync.Mutex
	started   bool
	closed    bool
	serveDone chan struct{}
}

// NewArenaServer opens arenaDir as an isolated os.Root, requires index.html to
// exist as a regular file, and binds strictly to 127.0.0.1:0.
func NewArenaServer(arenaDir string, opts ...ServerOption) (*ArenaServer, error) {
	if strings.TrimSpace(arenaDir) == "" {
		return nil, errors.New("arena directory path is required")
	}
	if strings.ContainsRune(arenaDir, 0) {
		return nil, errors.New("arena directory path contains NUL byte")
	}
	absDir, err := filepath.Abs(arenaDir)
	if err != nil {
		return nil, fmt.Errorf("resolve arena directory: %w", err)
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return nil, fmt.Errorf("stat arena directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("arena path %q is not a directory", absDir)
	}

	root, err := os.OpenRoot(absDir)
	if err != nil {
		return nil, fmt.Errorf("open arena root: %w", err)
	}
	idxInfo, err := root.Stat("index.html")
	if err != nil || !idxInfo.Mode().IsRegular() {
		_ = root.Close()
		return nil, fmt.Errorf("arena directory %q missing regular index.html", absDir)
	}

	var cfg serverConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("listen on 127.0.0.1:0: %w", err)
	}

	s := &ArenaServer{
		root:      root,
		listener:  ln,
		addr:      ln.Addr().String(),
		serveDone: make(chan struct{}),
	}
	s.handler = s.buildHandler(cfg)
	s.server = &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	return s, nil
}

// Addr returns the bound loopback host:port (always 127.0.0.1:<port>).
func (s *ArenaServer) Addr() string {
	return s.addr
}

// URL returns the base loopback URL (http://127.0.0.1:<port>/).
func (s *ArenaServer) URL() string {
	return "http://" + s.addr + "/"
}

// Handler returns the underlying read-only HTTP handler for testing.
func (s *ArenaServer) Handler() http.Handler {
	return s.handler
}

// Start begins serving HTTP requests in a background goroutine. It is safe to
// call multiple times; subsequent calls are no-ops.
func (s *ArenaServer) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("arena server already closed")
	}
	if s.started {
		return nil
	}
	s.started = true
	go func() {
		defer close(s.serveDone)
		_ = s.server.Serve(s.listener)
	}()
	return nil
}

// Close gracefully stops the HTTP server, closes the listener, and closes the
// underlying os.Root. Safe to call concurrently and multiple times.
func (s *ArenaServer) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	started := s.started
	s.mu.Unlock()

	var shutdownErr error
	if ctx == nil {
		ctx = context.Background()
	}
	if started {
		shutdownErr = s.server.Shutdown(ctx)
		select {
		case <-s.serveDone:
		case <-ctx.Done():
			_ = s.server.Close()
			<-s.serveDone
		}
	} else {
		_ = s.listener.Close()
	}
	rootErr := s.root.Close()
	return errors.Join(shutdownErr, rootErr)
}

func (s *ArenaServer) buildHandler(cfg serverConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header(), cfg)

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		relPath, err := sanitizeRequestPath(r.URL.Path, r.URL.RawPath)
		if err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		f, fi, err := s.openServableFile(relPath)
		if err != nil {
			if errors.Is(err, errTraversalDenied) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			http.NotFound(w, r)
			return
		}
		defer func() { _ = f.Close() }()

		if ct := contentTypeForName(fi.Name()); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	})
}

var errTraversalDenied = errors.New("path traversal denied")

func (s *ArenaServer) openServableFile(relPath string) (*os.File, os.FileInfo, error) {
	f, err := s.root.Open(relPath)
	if err != nil {
		return nil, nil, classifyRootError(err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if fi.IsDir() {
		_ = f.Close()
		indexRel := "index.html"
		if relPath != "." {
			indexRel = path.Join(relPath, "index.html")
		}
		idxFile, err := s.root.Open(indexRel)
		if err != nil {
			return nil, nil, classifyRootError(err)
		}
		idxInfo, err := idxFile.Stat()
		if err != nil || !idxInfo.Mode().IsRegular() {
			_ = idxFile.Close()
			return nil, nil, os.ErrNotExist
		}
		return idxFile, idxInfo, nil
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, errTraversalDenied
	}
	return f, fi, nil
}

func classifyRootError(err error) error {
	if err == nil {
		return nil
	}
	// os.Root returns an error containing "escapes from parent" on symlink or traversal escape.
	if strings.Contains(strings.ToLower(err.Error()), "escapes from parent") {
		return errTraversalDenied
	}
	return err
}

func sanitizeRequestPath(urlPath, rawPath string) (string, error) {
	for _, candidate := range []string{urlPath, rawPath} {
		if candidate == "" {
			continue
		}
		if strings.ContainsRune(candidate, 0) || strings.ContainsRune(candidate, '\\') {
			return "", errTraversalDenied
		}
		lower := strings.ToLower(candidate)
		if strings.Contains(lower, "%2e%2e") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
			return "", errTraversalDenied
		}
		for _, seg := range strings.Split(candidate, "/") {
			if seg == ".." {
				return "", errTraversalDenied
			}
		}
	}

	cleaned := path.Clean("/" + urlPath)
	rel := strings.TrimPrefix(cleaned, "/")
	if rel == "" {
		return ".", nil
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return "", errTraversalDenied
		}
	}
	return rel, nil
}

func setSecurityHeaders(h http.Header, cfg serverConfig) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	if cfg.enableCOOPCOEP {
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Embedder-Policy", "require-corp")
	}
}

func contentTypeForName(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".wasm":
		return "application/wasm"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	default:
		return mime.TypeByExtension(ext)
	}
}
