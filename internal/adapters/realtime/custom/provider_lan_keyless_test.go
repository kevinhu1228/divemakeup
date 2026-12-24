package custom

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

type customLANRT func(*http.Request) (*http.Response, error)

func (f customLANRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderKeylessLANHTTP(t *testing.T) {
	const lanBase = "http://192.168.1.50:11434/v1"
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = lanBase
	cfg.Provider.CustomModel = "qwen3:8b"
	cfg.Privacy.AllowLANPlaintextHTTP = true

	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-custom-lan",
		Epoch:           1,
		PinnedDisplayID: "display-1",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy LAN: %v", err)
	}

	// Disallowed when AllowLANPlaintextHTTP=false.
	cfgOff := cfg
	cfgOff.Privacy.AllowLANPlaintextHTTP = false
	if _, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:    cfgOff,
		SessionID: "sess-custom-nolan",
		Epoch:     1,
	}); err == nil {
		t.Fatal("expected RFC1918 HTTP rejected when AllowLANPlaintextHTTP=false")
	}

	p, err := NewProvider(Options{
		Secrets:     config.NewMemorySecretStore(),
		TurnTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("custom.NewProvider LAN: %v", err)
	}
	var sawAuth string
	p.httpClient.Transport = customLANRT(func(r *http.Request) (*http.Response, error) {
		sawAuth = r.Header.Get("Authorization")
		body := `{"choices":[{"message":{"content":"LAN reply ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(body))}, nil
	})
	if err := p.Connect(context.Background(), pol); err != nil {
		t.Fatalf("Connect LAN: %v", err)
	}
	defer func() { _ = p.Close() }()

	if err := p.SubmitTurn(context.Background(), realtime.TurnInput{Epoch: 1, TurnID: "t1", Text: "hi"}); err != nil {
		t.Fatalf("SubmitTurn LAN: %v", err)
	}

	var gotComplete bool
	var gotCost float64 = -1
	deadline := time.After(3 * time.Second)
	for !gotComplete {
		select {
		case ev := <-p.Events():
			if ev.Kind == realtime.EventError && !errors.Is(ev.Err, nil) {
				t.Fatalf("unexpected EventError on keyless LAN turn: %v", ev.Err)
			}
			if ev.Kind == realtime.EventUsage && ev.Usage != nil {
				gotCost = ev.Usage.ConfirmedCostUSD
			}
			if ev.Kind == realtime.EventTurnComplete {
				gotComplete = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for EventTurnComplete")
		}
	}
	if sawAuth != "" {
		t.Fatalf("expected empty Authorization header for keyless LAN, got %q", sawAuth)
	}
	if gotCost != 0 {
		t.Fatalf("expected $0 estimated cost for keyless LAN endpoint, got %v", gotCost)
	}
}
