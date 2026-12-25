package classic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestOpenAICompatPlannerGPT61TerraParamsAnd400Fallback(t *testing.T) {
	// 1. Proactively rewrites gpt-6.1-terra payload to use max_completion_tokens without max_tokens/temperature.
	var gotBody map[string]any
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"ok\"}"}}]}`))
	}))
	defer srv.Close()

	p, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:   srv.URL + "/v1/chat/completions",
		Model:      "gpt-6.1-terra",
		MaxTokens:  1536,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatPlanner: %v", err)
	}
	defer p.Close()

	dec, err := p.Plan(context.Background(), PlanRequest{TaskID: "t-gpt61", Prompt: "check", StepSeq: 1})
	if err != nil || !dec.Done {
		t.Fatalf("Plan(gpt-6.1-terra) = %+v err=%v, want done=true", dec, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 call without retry, got %d", calls.Load())
	}
	if mt, ok := gotBody["max_completion_tokens"].(float64); !ok || mt != 1536 {
		t.Fatalf("expected max_completion_tokens=1536, got %#v", gotBody["max_completion_tokens"])
	}
	if _, has := gotBody["max_tokens"]; has {
		t.Fatalf("must not send max_tokens for gpt-6.1-terra: %+v", gotBody)
	}
	if _, has := gotBody["temperature"]; has {
		t.Fatalf("must not send temperature for gpt-6.1-terra: %+v", gotBody)
	}

	// 2. Non-standard aliased model hitting HTTP 400 mentioning max_completion_tokens retries once cleanly.
	var aliasCalls atomic.Int32
	var retryBody map[string]any
	aliasSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := aliasCalls.Add(1)
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if n == 1 {
			if mt, ok := b["max_tokens"].(float64); !ok || mt != 1024 {
				t.Errorf("attempt 1 expected max_tokens=1024, got %#v", b["max_tokens"])
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead."}}`))
			return
		}
		retryBody = b
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"retried-ok\"}"}}]}`))
	}))
	defer aliasSrv.Close()

	pAlias, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:   aliasSrv.URL + "/v1/chat/completions",
		Model:      "custom-proxy-alias",
		MaxTokens:  1024,
		HTTPClient: aliasSrv.Client(),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatPlanner(alias): %v", err)
	}
	defer pAlias.Close()

	dec2, err := pAlias.Plan(context.Background(), PlanRequest{TaskID: "t-alias", Prompt: "check", StepSeq: 1})
	if err != nil || !dec2.Done || dec2.Summary != "retried-ok" {
		t.Fatalf("Plan(alias) = %+v err=%v, want retried-ok", dec2, err)
	}
	if aliasCalls.Load() != 2 {
		t.Fatalf("expected 2 calls for 400 retry, got %d", aliasCalls.Load())
	}
	if mt, ok := retryBody["max_completion_tokens"].(float64); !ok || mt != 1024 {
		t.Fatalf("retry expected max_completion_tokens=1024, got %#v", retryBody["max_completion_tokens"])
	}
	if _, has := retryBody["max_tokens"]; has {
		t.Fatalf("retry must delete max_tokens: %+v", retryBody)
	}
	if _, has := retryBody["temperature"]; has {
		t.Fatalf("retry must delete temperature: %+v", retryBody)
	}
}
