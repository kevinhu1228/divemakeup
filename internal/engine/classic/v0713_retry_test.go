package classic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
)

type v0713SeqPlanner struct {
	name  string
	calls atomic.Int32
	fn    func(call int, ctx context.Context) (PlanDecision, error)
}

func (s *v0713SeqPlanner) Name() string { return s.name }
func (s *v0713SeqPlanner) Plan(ctx context.Context, _ PlanRequest) (PlanDecision, error) {
	n := int(s.calls.Add(1))
	return s.fn(n, ctx)
}

func TestV0713CooldownRouterMaxRetriesSingleAndMultiModel(t *testing.T) {
	// 1. Single-model retry on 429 then 503 then success.
	var slept []time.Duration
	prim := &v0713SeqPlanner{
		name: "primary",
		fn: func(call int, _ context.Context) (PlanDecision, error) {
			switch call {
			case 1:
				return PlanDecision{}, &PlannerHTTPError{Provider: "openai", StatusCode: 429, RetryAfter: 1200 * time.Millisecond}
			case 2:
				return PlanDecision{}, &PlannerHTTPError{Provider: "openai", StatusCode: 503}
			default:
				return PlanDecision{Done: true, Summary: "ok-after-retry"}, nil
			}
		},
	}
	router, err := NewCooldownRouter(CooldownRouterConfig{
		Primary:    PlannerRoute{Key: PlannerTargetKey{Endpoint: "https://api.example/v1", Model: "m1"}, Planner: prim},
		MaxRetries: 2,
		Sleep: func(_ context.Context, d time.Duration) error {
			slept = append(slept, d)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	dec, err := router.Plan(context.Background(), PlanRequest{})
	if err != nil || !dec.Done || dec.Summary != "ok-after-retry" {
		t.Fatalf("expected success after 2 retries, got dec=%+v err=%v", dec, err)
	}
	if prim.calls.Load() != 3 || len(slept) != 2 {
		t.Fatalf("expected 3 calls & 2 sleeps, got calls=%d sleeps=%d", prim.calls.Load(), len(slept))
	}
	if slept[0] < 1200*time.Millisecond {
		t.Fatalf("expected Retry-After honored (>=1.2s), got %v", slept[0])
	}

	// 2. Multi-model: exhaust primary retries before failing over to fallback and recording cooldown.
	prim2 := &v0713SeqPlanner{
		name: "prim2",
		fn: func(int, context.Context) (PlanDecision, error) {
			return PlanDecision{}, &PlannerHTTPError{Provider: "openai", StatusCode: 503}
		},
	}
	fb := &v0713SeqPlanner{
		name: "fb",
		fn: func(int, context.Context) (PlanDecision, error) {
			return PlanDecision{Done: true, Summary: "from-fb"}, nil
		},
	}
	router2, err := NewCooldownRouter(CooldownRouterConfig{
		Primary:    PlannerRoute{Key: PlannerTargetKey{Endpoint: "https://api.example/v1", Model: "m1"}, Planner: prim2},
		Fallbacks:  []PlannerRoute{{Key: PlannerTargetKey{Endpoint: "https://fb.example/v1", Model: "m2"}, Planner: fb}},
		MaxRetries: 2,
		Sleep:      func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	dec2, err := router2.Plan(context.Background(), PlanRequest{})
	if err != nil || dec2.Summary != "from-fb" {
		t.Fatalf("expected fallback success, got dec=%+v err=%v", dec2, err)
	}
	if prim2.calls.Load() != 3 || fb.calls.Load() != 1 {
		t.Fatalf("expected primary called 3 times before fallback 1 time, got prim=%d fb=%d", prim2.calls.Load(), fb.calls.Load())
	}
	if cooling, _ := router2.Registry().InCooldown(PlannerTargetKey{Endpoint: "https://api.example/v1", Model: "m1"}); !cooling {
		t.Fatal("expected primary marked in cooldown after exhausting retries")
	}

	// 3. Non-transient 401/403 MUST NEVER retry or fail over.
	for _, status := range []int{401, 403} {
		authFail := &v0713SeqPlanner{
			name: "auth",
			fn: func(int, context.Context) (PlanDecision, error) {
				return PlanDecision{}, &PlannerHTTPError{Provider: "openai", StatusCode: status}
			},
		}
		fbNever := &v0713SeqPlanner{name: "never", fn: func(int, context.Context) (PlanDecision, error) { return PlanDecision{Done: true}, nil }}
		rAuth, _ := NewCooldownRouter(CooldownRouterConfig{
			Primary:    PlannerRoute{Key: PlannerTargetKey{Endpoint: "https://api.example/v1", Model: "m1"}, Planner: authFail},
			Fallbacks:  []PlannerRoute{{Key: PlannerTargetKey{Endpoint: "https://fb.example/v1", Model: "m2"}, Planner: fbNever}},
			MaxRetries: 3,
			Sleep:      func(context.Context, time.Duration) error { return nil },
		})
		if _, err := rAuth.Plan(context.Background(), PlanRequest{}); err == nil {
			t.Fatalf("expected %d error returned", status)
		}
		if authFail.calls.Load() != 1 || fbNever.calls.Load() != 0 {
			t.Fatalf("HTTP %d must NOT retry or fall back (calls=%d fb=%d)", status, authFail.calls.Load(), fbNever.calls.Load())
		}
	}

	// 4. Context cancellation aborts retry backoff immediately.
	ctx, cancel := context.WithCancel(context.Background())
	slowFail := &v0713SeqPlanner{
		name: "slow",
		fn: func(int, context.Context) (PlanDecision, error) {
			return PlanDecision{}, &PlannerHTTPError{Provider: "openai", StatusCode: 429}
		},
	}
	rCancel, _ := NewCooldownRouter(CooldownRouterConfig{
		Primary:    PlannerRoute{Key: PlannerTargetKey{Endpoint: "https://api.example/v1", Model: "m1"}, Planner: slowFail},
		MaxRetries: 3,
	})
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	t0 := time.Now()
	_, err = rCancel.Plan(ctx, PlanRequest{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if time.Since(t0) > 300*time.Millisecond || slowFail.calls.Load() != 1 {
		t.Fatalf("expected immediate cancellation (calls=%d elapsed=%v)", slowFail.calls.Load(), time.Since(t0))
	}
}

func TestV0713ParseRetryAfterHeaderAndProviderPropagation(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "3")
	if got := parseRetryAfterHeader(h); got != 3*time.Second {
		t.Fatalf("expected 3s, got %v", got)
	}
	h.Set("Retry-After", "99")
	if got := parseRetryAfterHeader(h); got != maxRetryAfterCap {
		t.Fatalf("expected cap %v, got %v", maxRetryAfterCap, got)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate_limit"}`))
	}))
	defer srv.Close()

	p, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint: srv.URL + "/v1/chat/completions",
		Model:    "gpt-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Plan(context.Background(), PlanRequest{Observation: domain.ObservationSnapshot{}})
	var httpErr *PlannerHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != 429 || httpErr.RetryAfter != 2*time.Second {
		t.Fatalf("expected PlannerHTTPError{429, 2s}, got %#v", err)
	}
}
