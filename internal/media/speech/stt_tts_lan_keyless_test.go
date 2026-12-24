package speech

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
)

type speechStubRT struct {
	sawAuth string
	err     error
}

func (s *speechStubRT) RoundTrip(r *http.Request) (*http.Response, error) {
	s.sawAuth = r.Header.Get("Authorization")
	return nil, s.err
}

func TestSTTTTSKeylessLAN(t *testing.T) {
	const lanBase = "http://192.168.1.50:11434/v1"

	// Rejected when AllowLANPlaintextHTTP=false.
	if _, err := NewSTTClient(STTConfig{BaseURL: lanBase, AllowLANPlaintextHTTP: false}); err == nil {
		t.Fatal("expected STT to reject RFC1918 HTTP when AllowLANPlaintextHTTP=false")
	}
	if _, err := NewTTSClient(TTSConfig{BaseURL: lanBase, AllowLANPlaintextHTTP: false}); err == nil {
		t.Fatal("expected TTS to reject RFC1918 HTTP when AllowLANPlaintextHTTP=false")
	}

	// Public HTTP and non-numeric hostnames rejected even when AllowLANPlaintextHTTP=true.
	for _, bad := range []string{"http://example.com:8000/v1", "http://8.8.8.8:8000/v1", "http://whisper.local:8000/v1"} {
		if _, err := NewSTTClient(STTConfig{BaseURL: bad, AllowLANPlaintextHTTP: true}); err == nil {
			t.Fatalf("expected STT to reject %q", bad)
		}
		if _, err := NewTTSClient(TTSConfig{BaseURL: bad, AllowLANPlaintextHTTP: true}); err == nil {
			t.Fatalf("expected TTS to reject %q", bad)
		}
	}

	// Keyless RFC1918 LAN HTTP passes auth gate and hits transport layer with no Authorization header.
	sentinel := errors.New("reached transport")
	sttRT := &speechStubRT{err: sentinel}
	stt, err := NewSTTClient(STTConfig{
		BaseURL:               lanBase,
		AllowLANPlaintextHTTP: true,
		Timeout:               time.Second,
		APIKeyFunc:            func() ([]byte, error) { return nil, config.ErrSecretNotFound },
	})
	if err != nil {
		t.Fatalf("NewSTTClient LAN failed: %v", err)
	}
	stt.client.Transport = sttRT
	_, err = stt.Transcribe(context.Background(), make([]byte, 32), 16000)
	if !errors.Is(err, sentinel) || sttRT.sawAuth != "" {
		t.Fatalf("STT keyless LAN did not reach transport cleanly: err=%v auth=%q", err, sttRT.sawAuth)
	}

	ttsRT := &speechStubRT{err: sentinel}
	tts, err := NewTTSClient(TTSConfig{
		BaseURL:               lanBase,
		AllowLANPlaintextHTTP: true,
		Timeout:               time.Second,
	})
	if err != nil {
		t.Fatalf("NewTTSClient LAN failed: %v", err)
	}
	tts.client.Transport = ttsRT
	_, err = tts.SynthesizePCM24k(context.Background(), "hello")
	if !errors.Is(err, sentinel) || ttsRT.sawAuth != "" {
		t.Fatalf("TTS keyless LAN did not reach transport cleanly: err=%v auth=%q", err, ttsRT.sawAuth)
	}

	// Non-missing secret error must still fail closed.
	sttBadSecret, err := NewSTTClient(STTConfig{
		BaseURL:               lanBase,
		AllowLANPlaintextHTTP: true,
		APIKeyFunc:            func() ([]byte, error) { return nil, errors.New("keychain corrupted") },
	})
	if err != nil {
		t.Fatalf("NewSTTClient: %v", err)
	}
	if _, err := sttBadSecret.Transcribe(context.Background(), make([]byte, 32), 16000); err == nil || !strings.Contains(err.Error(), "credential error") {
		t.Fatalf("expected non-missing secret error to fail closed, got %v", err)
	}
}
