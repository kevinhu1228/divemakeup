package platform

import "io"

type safeStderrWriter struct {
	w io.Writer
}

// NewSafeStderrWriter wraps w so write errors (such as EPIPE or os.ErrClosed when stderr
// is detached or closed) are silently absorbed and never fail io.MultiWriter or slog.
func NewSafeStderrWriter(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return &safeStderrWriter{w: w}
}

func (s *safeStderrWriter) Write(p []byte) (int, error) {
	if s == nil || s.w == nil {
		return len(p), nil
	}
	_, _ = s.w.Write(p)
	return len(p), nil
}
