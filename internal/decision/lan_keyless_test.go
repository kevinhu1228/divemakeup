package decision

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
)

type lanStubRoundTripper func(*http.Request) (*http.Response, error)

func (f lanStubRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStructuredAndOpenAIDecisionsKeylessLAN(t *testing.T) {
	const lanBase = "http://192.168.1.50:11434/v1"
	const lanChat = "http://192.168.1.50:11434/v1/chat/completions"

	// Disallowed when AllowLANPlaintextHTTP=false.
	if _, err := NewStructuredDecisionEngine(StructuredDecisionOptions{
		Endpoint:              lanChat,
		AllowLANPlaintextHTTP: false,
		Model:                 "qwen3:8b",
		Secret:                func() ([]byte, error) { return nil, config.ErrSecretNotFound },
	}); err == nil {
		t.Fatal("expected structured decider to reject RFC1918 HTTP when AllowLANPlaintextHTTP=false")
	}
	if _, err := NewOpenAIDecisionEngine(OpenAIDecisionOptions{
		Name:                  "openai_decisions",
		BaseURL:               lanBase,
		AllowLANPlaintextHTTP: false,
		Model:                 "decider",
		SecretFunc:            func() ([]byte, error) { return nil, config.ErrSecretNotFound },
	}); err == nil {
		t.Fatal("expected openai_decisions to reject RFC1918 HTTP when AllowLANPlaintextHTTP=false")
	}

	// Public HTTP and non-numeric hostnames remain rejected even when AllowLANPlaintextHTTP=true.
	for _, bad := range []string{
		"http://example.com:11434/v1/chat/completions",
		"http://8.8.8.8:11434/v1/chat/completions",
		"http://nas.local:11434/v1/chat/completions",
	} {
		if _, err := NewStructuredDecisionEngine(StructuredDecisionOptions{
			Endpoint:              bad,
			AllowLANPlaintextHTTP: true,
			Model:                 "qwen3:8b",
			Secret:                func() ([]byte, error) { return nil, config.ErrSecretNotFound },
		}); err == nil {
			t.Fatalf("expected structured decider to reject %q even with AllowLANPlaintextHTTP=true", bad)
		}
		if _, err := NewOpenAIDecisionEngine(OpenAIDecisionOptions{
			Name:                  "openai_decisions",
			BaseURL:               bad,
			AllowLANPlaintextHTTP: true,
			Model:                 "decider",
			SecretFunc:            func() ([]byte, error) { return nil, config.ErrSecretNotFound },
		}); err == nil {
			t.Fatalf("expected openai_decisions to reject %q even with AllowLANPlaintextHTTP=true", bad)
		}
	}

	// Keyless RFC1918 LAN HTTP succeeds when AllowLANPlaintextHTTP=true (zero Authorization header).
	var sawAuth string
	cliStructured := &http.Client{
		Transport: lanStubRoundTripper(func(r *http.Request) (*http.Response, error) {
			sawAuth = r.Header.Get("Authorization")
			body := `{"choices":[{"message":{"content":"{\"answers\":{\"ok\":{\"probability\":0.9,\"confidence\":0.95,\"refusal\":\"\"}}}"}}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(body))}, nil
		}),
	}
	se, err := NewStructuredDecisionEngine(StructuredDecisionOptions{
		Endpoint:              lanChat,
		AllowLANPlaintextHTTP: true,
		Model:                 "qwen3:8b",
		Secret:                func() ([]byte, error) { return nil, config.ErrSecretNotFound },
		HTTPClient:            cliStructured,
	})
	if err != nil {
		t.Fatalf("NewStructuredDecisionEngine LAN failed: %v", err)
	}
	ans, err := se.Decide(context.Background(), &domain.ObservationSnapshot{}, []Question{{Name: "ok", Kind: KindPredicate, Instructions: "test"}})
	if err != nil {
		t.Fatalf("StructuredDecisionEngine keyless LAN Decide failed: %v", err)
	}
	if ans["ok"].Probability == nil || *ans["ok"].Probability != 0.9 || sawAuth != "" {
		t.Fatalf("unexpected structured LAN result ans=%+v auth=%q", ans["ok"], sawAuth)
	}

	var sawOpenAIAuth string
	cliOpenAI := &http.Client{
		Transport: lanStubRoundTripper(func(r *http.Request) (*http.Response, error) {
			sawOpenAIAuth = r.Header.Get("Authorization")
			body := `{"decisions":[{"name":"ok","value":0.8,"confidence":0.9}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(body))}, nil
		}),
	}
	oe, err := NewOpenAIDecisionEngine(OpenAIDecisionOptions{
		Name:                  "openai_decisions",
		BaseURL:               lanBase,
		AllowLANPlaintextHTTP: true,
		Model:                 "decider",
		SecretFunc:            nil,
		HTTPClient:            cliOpenAI,
	})
	if err != nil {
		t.Fatalf("NewOpenAIDecisionEngine LAN failed: %v", err)
	}
	oAns, err := oe.Decide(context.Background(), &domain.ObservationSnapshot{}, []Question{{Name: "ok", Kind: KindPredicate, Instructions: "test"}})
	if err != nil {
		t.Fatalf("OpenAIDecisionEngine keyless LAN Decide failed: %v", err)
	}
	if oAns["ok"].Probability == nil || *oAns["ok"].Probability != 0.8 || sawOpenAIAuth != "" {
		t.Fatalf("unexpected openai_decisions LAN result ans=%+v auth=%q", oAns["ok"], sawOpenAIAuth)
	}
}
