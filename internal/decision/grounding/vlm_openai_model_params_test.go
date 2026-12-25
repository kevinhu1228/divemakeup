package grounding

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenAICompatVLMResolverGPT61TerraParams(t *testing.T) {
	frame := makeTestJPEG(t, 800, 600)
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"found\":true,\"x\":500,\"y\":500,\"confidence\":0.9}"}}]}`))
	}))
	defer srv.Close()

	res, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
		Endpoint:   srv.URL + "/v1",
		Model:      "gpt-6.1-terra",
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatVLMResolver: %v", err)
	}
	pt, conf, err := res.Resolve(context.Background(), "OK button", frame)
	if err != nil || pt.X != 400 || pt.Y != 300 || conf != 0.9 {
		t.Fatalf("unexpected Resolve result: pt=%+v conf=%.2f err=%v", pt, conf, err)
	}
	if mt, ok := gotBody["max_completion_tokens"].(float64); !ok || mt != 1024 {
		t.Fatalf("expected max_completion_tokens=1024, got %#v", gotBody["max_completion_tokens"])
	}
	if _, has := gotBody["max_tokens"]; has {
		t.Fatalf("must not send max_tokens for gpt-6.1-terra: %+v", gotBody)
	}
	if _, has := gotBody["temperature"]; has {
		t.Fatalf("must not send temperature for gpt-6.1-terra: %+v", gotBody)
	}
}
