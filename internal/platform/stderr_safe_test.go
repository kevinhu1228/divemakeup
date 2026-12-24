package platform

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"testing"
)

func TestNewSafeStderrWriterAbsorbsClosedAndBrokenPipeErrors(t *testing.T) {
	IgnoreSIGPIPE()

	if n, err := NewSafeStderrWriter(nil).Write([]byte("hello")); err != nil || n != 5 {
		t.Fatalf("nil writer returned (%d, %v), want (5, nil)", n, err)
	}

	// Closed write end (os.ErrClosed).
	r1, w1, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	_ = r1.Close()
	_ = w1.Close()

	var buf bytes.Buffer
	mw := io.MultiWriter(NewSafeStderrWriter(w1), &buf)
	const payload = "diagnostic line after stderr closed\n"
	if n, err := mw.Write([]byte(payload)); err != nil || n != len(payload) {
		t.Fatalf("MultiWriter with closed pipe returned (%d, %v), want (%d, nil)", n, err, len(payload))
	}
	if buf.String() != payload {
		t.Fatalf("sibling buffer got %q, want %q", buf.String(), payload)
	}

	// Broken pipe (read end closed, write end still open -> EPIPE on Unix).
	r2, w2, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer func() { _ = w2.Close() }()
	_ = r2.Close()

	buf.Reset()
	mw2 := io.MultiWriter(NewSafeStderrWriter(w2), &buf)
	if n, err := mw2.Write([]byte(payload)); err != nil || n != len(payload) {
		t.Fatalf("MultiWriter with broken pipe returned (%d, %v), want (%d, nil)", n, err, len(payload))
	}
	if buf.String() != payload {
		t.Fatalf("sibling buffer with broken pipe got %q, want %q", buf.String(), payload)
	}

	// slog handler wrapped with safe stderr writer must never fail or panic.
	logger := slog.New(slog.NewTextHandler(NewSafeStderrWriter(w1), nil))
	logger.Info("still alive with closed stderr", "k", "v")
}
