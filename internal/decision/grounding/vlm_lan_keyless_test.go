package grounding

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
)

type vlmLANRT func(*http.Request) (*http.Response, error)

func (f vlmLANRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOpenAICompatVLMKeylessLAN(t *testing.T) {
	const lanBase = "http://192.168.1.50:11434/v1"
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 100, 100)), nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}

	if _, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
		Endpoint:              lanBase,
		AllowLANPlaintextHTTP: false,
		Model:                 "qwen2.5-vl",
	}); err == nil {
		t.Fatal("expected VLM resolver to reject RFC1918 HTTP when AllowLANPlaintextHTTP=false")
	}
	for _, bad := range []string{"http://example.com:11434/v1", "http://8.8.8.8:11434/v1", "http://gpu-box.lan:11434/v1"} {
		if _, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
			Endpoint:              bad,
			AllowLANPlaintextHTTP: true,
			Model:                 "qwen2.5-vl",
		}); err == nil {
			t.Fatalf("expected VLM resolver to reject %q even with AllowLANPlaintextHTTP=true", bad)
		}
	}

	var sawAuth string
	cli := &http.Client{
		Transport: vlmLANRT(func(r *http.Request) (*http.Response, error) {
			sawAuth = r.Header.Get("Authorization")
			body := `{"choices":[{"message":{"content":"{\"found\":true,\"x\":500,\"y\":250,\"confidence\":0.9}"}}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(body))}, nil
		}),
	}
	res, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
		Endpoint:              lanBase,
		AllowLANPlaintextHTTP: true,
		Model:                 "qwen2.5-vl",
		Secret:                func() ([]byte, error) { return nil, config.ErrSecretNotFound },
		HTTPClient:            cli,
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatVLMResolver LAN failed: %v", err)
	}
	pt, conf, err := res.Resolve(context.Background(), "submit button", buf.Bytes())
	if err != nil {
		t.Fatalf("Resolve keyless LAN failed: %v", err)
	}
	if sawAuth != "" || pt.X != 50 || pt.Y != 25 || conf < 0.8 {
		t.Fatalf("unexpected VLM LAN result pt=%+v conf=%v auth=%q", pt, conf, sawAuth)
	}
}
