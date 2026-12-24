package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/buildflags"
)

func TestSTTAndTTSEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/audio/transcriptions"):
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, "missing file", http.StatusBadRequest)
				return
			}
			wav, _ := io.ReadAll(f)
			_ = f.Close()
			if len(wav) < 44 || string(wav[:4]) != "RIFF" {
				http.Error(w, "invalid wav", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"open settings please"}`))
		case strings.HasSuffix(r.URL.Path, "/audio/speech"):
			pcm := []byte{1, 2, 3, 4, 5, 6, 7, 8}
			_, _ = w.Write(EncodePCM16WAV(pcm, 24000))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stt, err := NewSTTClient(STTConfig{
		BaseURL: srv.URL + "/v1",
		Model:   "whisper-1",
	})
	if err != nil {
		t.Fatalf("NewSTTClient: %v", err)
	}
	defer stt.Close()

	txt, err := stt.Transcribe(context.Background(), make([]byte, 3200), 16000)
	if err != nil || txt != "open settings please" {
		t.Fatalf("unexpected STT result: txt=%q err=%v", txt, err)
	}

	tts, err := NewTTSClient(TTSConfig{
		BaseURL: srv.URL + "/v1",
		Model:   "kokoro",
		Voice:   "alloy",
	})
	if err != nil {
		t.Fatalf("NewTTSClient: %v", err)
	}
	defer tts.Close()

	pcm, err := tts.SynthesizePCM24k(context.Background(), "hello world")
	if err != nil || len(pcm) != 8 {
		t.Fatalf("expected 8 stripped PCM bytes, got len=%d err=%v", len(pcm), err)
	}
}

type fakeTranscriber struct {
	calls     atomic.Int32
	cancelled atomic.Int32
	delay     time.Duration
}

func (f *fakeTranscriber) Transcribe(ctx context.Context, pcm16 []byte, _ int) (string, error) {
	f.calls.Add(1)
	select {
	case <-time.After(f.delay):
		return "speculative ok", nil
	case <-ctx.Done():
		f.cancelled.Add(1)
		return "", ctx.Err()
	}
}

func TestSpeculativeSTTReuseAndAbortOnResume(t *testing.T) {
	ft := &fakeTranscriber{delay: 15 * time.Millisecond}
	spec := NewSpeculativeSTT(ft, 16000)

	// 1. Prestart then commit with tiny trailing silence -> reuses in-flight call!
	spec.Prestart(context.Background(), make([]byte, 6400))
	txt, err := spec.Commit(context.Background(), make([]byte, 6400+1600))
	if err != nil || txt != "speculative ok" {
		t.Fatalf("Commit reuse failed: txt=%q err=%v", txt, err)
	}
	if ft.calls.Load() != 1 {
		t.Fatalf("expected exactly 1 backend call via reuse, got %d", ft.calls.Load())
	}

	// 2. Prestart slow call then user resumes speaking -> Abort cancels immediately!
	slow := &fakeTranscriber{delay: 2 * time.Second}
	spec2 := NewSpeculativeSTT(slow, 16000)
	spec2.Prestart(context.Background(), make([]byte, 3200))
	time.Sleep(15 * time.Millisecond)
	spec2.Abort()
	time.Sleep(25 * time.Millisecond)
	if slow.cancelled.Load() != 1 {
		t.Fatalf("expected speculative request cancellation on Abort, got %d", slow.cancelled.Load())
	}
	reused, aborted := spec.Stats()
	if reused != 1 || aborted != 0 {
		t.Fatalf("unexpected stats: reused=%d aborted=%d", reused, aborted)
	}
}

type payloadEchoTranscriber struct {
	calls     atomic.Int32
	cancelled atomic.Int32
	delay     time.Duration
}

func (p *payloadEchoTranscriber) Transcribe(ctx context.Context, pcm16 []byte, _ int) (string, error) {
	p.calls.Add(1)
	tag := "empty"
	if len(pcm16) > 0 {
		tag = string(pcm16[:1])
	}
	if p.delay > 0 {
		select {
		case <-time.After(p.delay):
		case <-ctx.Done():
			p.cancelled.Add(1)
			return "", ctx.Err()
		}
	}
	return "tag:" + tag, nil
}

func TestSpeculativeSTTRejectsPrefixMismatchSameLength(t *testing.T) {
	tr := &payloadEchoTranscriber{delay: 25 * time.Millisecond}
	spec := NewSpeculativeSTT(tr, 16000)

	turnA := bytes.Repeat([]byte{'A'}, 6400)
	turnB := bytes.Repeat([]byte{'B'}, 6400)
	turnBWithTail := append(bytes.Clone(turnB), bytes.Repeat([]byte{0}, 1600)...)

	// 1. Cross-turn same-length + trailing-silence audio with mismatched prefix must NOT reuse.
	spec.Prestart(context.Background(), turnA)
	time.Sleep(5 * time.Millisecond)
	txt, err := spec.Commit(context.Background(), turnBWithTail)
	if err != nil {
		t.Fatalf("Commit mismatch: %v", err)
	}
	if txt != "tag:B" {
		t.Fatalf("Commit reused mismatched cross-turn audio: got %q, want %q", txt, "tag:B")
	}
	if tr.calls.Load() != 2 {
		t.Fatalf("expected 2 Transcribe calls (stale + fresh), got %d", tr.calls.Load())
	}
	reused, aborted := spec.Stats()
	if reused != 0 || aborted != 1 {
		t.Fatalf("unexpected stats after mismatch: reused=%d aborted=%d", reused, aborted)
	}
	time.Sleep(10 * time.Millisecond)
	if tr.cancelled.Load() != 1 {
		t.Fatalf("expected mismatched speculative call to be cancelled, got %d", tr.cancelled.Load())
	}

	// 2. Prestart with a different same-length buffer replaces the stale speculative attempt.
	tr2 := &payloadEchoTranscriber{delay: 30 * time.Millisecond}
	spec2 := NewSpeculativeSTT(tr2, 16000)
	spec2.Prestart(context.Background(), turnA)
	time.Sleep(5 * time.Millisecond)
	spec2.Prestart(context.Background(), turnB)
	txt2, err := spec2.Commit(context.Background(), turnBWithTail)
	if err != nil || txt2 != "tag:B" {
		t.Fatalf("Commit after same-length Prestart replacement failed: txt=%q err=%v", txt2, err)
	}
	reused2, aborted2 := spec2.Stats()
	if reused2 != 1 || aborted2 != 1 {
		t.Fatalf("expected (reused=1, aborted=1) after replacement, got (%d, %d)", reused2, aborted2)
	}

	// 3. Matching prefix with single flipped interior byte must still reject reuse.
	tr3 := &payloadEchoTranscriber{delay: 20 * time.Millisecond}
	spec3 := NewSpeculativeSTT(tr3, 16000)
	orig := bytes.Repeat([]byte{'C'}, 6400)
	mutated := bytes.Clone(orig)
	mutated[3200] = 'D'
	spec3.Prestart(context.Background(), orig)
	time.Sleep(5 * time.Millisecond)
	if _, err := spec3.Commit(context.Background(), mutated); err != nil {
		t.Fatalf("Commit interior mutation: %v", err)
	}
	reused3, aborted3 := spec3.Stats()
	if reused3 != 0 || aborted3 != 1 || tr3.calls.Load() != 2 {
		t.Fatalf("interior mutation must reject reuse: reused=%d aborted=%d calls=%d", reused3, aborted3, tr3.calls.Load())
	}

	// 4. Already-cancelled parent context must not launch a speculative request.
	tr4 := &payloadEchoTranscriber{}
	spec4 := NewSpeculativeSTT(tr4, 16000)
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	spec4.Prestart(canceledCtx, orig)
	if tr4.calls.Load() != 0 {
		t.Fatalf("expected 0 calls for cancelled parent context, got %d", tr4.calls.Load())
	}
}

func TestSecretPathProxyBlocksCSRFAndForwardsAuthorizedLoopback(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok:" + r.URL.Path))
	}))
	defer upstream.Close()

	proxy, err := StartSecretPathProxy(upstream.URL)
	if buildflags.DisableLocalLoopbackProxy {
		if !errors.Is(err, ErrLoopbackProxyDisabled) {
			t.Fatalf("expected ErrLoopbackProxyDisabled when DisableLocalLoopbackProxy=true, got proxy=%v err=%v", proxy, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("StartSecretPathProxy: %v", err)
	}
	defer func() { _ = proxy.Close(context.Background()) }()

	// 1. Missing secret path -> 403
	resp, err := http.Get("http://" + proxy.Addr() + "/v1/audio/transcriptions")
	if err != nil {
		t.Fatalf("GET missing secret: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without secret path, got %d", resp.StatusCode)
	}

	// 2. Browser Origin header -> 403 even with secret path!
	req, _ := http.NewRequest(http.MethodGet, proxy.BaseURL()+"/v1/health", nil)
	req.Header.Set("Origin", "https://evil.example")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET with Origin: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 with Origin header, got %d", resp2.StatusCode)
	}

	// 3. Valid authorized call -> 200 with stripped prefix!
	resp3, err := http.Get(proxy.BaseURL() + "/v1/health")
	if err != nil {
		t.Fatalf("GET authorized: %v", err)
	}
	body, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK || string(body) != "ok:/v1/health" {
		t.Fatalf("unexpected proxied response: status=%d body=%q", resp3.StatusCode, string(body))
	}
}

func TestFetchOllamaModelsRejectsCloudForwardedAndFiltersVision(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"name": "qwen2.5vl:7b"},
					{"name": "llama3:8b"},
					{"name": "deepseek-cloud:latest", "remote_host": "https://cloud.ollama.com"},
				},
			})
		case "/api/show":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req["name"] {
			case "qwen2.5vl:7b":
				_ = json.NewEncoder(w).Encode(map[string]any{"capabilities": []string{"completion", "vision"}})
			case "deepseek-cloud:latest":
				_ = json.NewEncoder(w).Encode(map[string]any{"capabilities": []string{"completion", "vision"}, "remote_host": "https://cloud.ollama.com"})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"capabilities": []string{"completion"}})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	models, err := FetchModels(context.Background(), DiscoverOptions{
		BaseURL:           srv.URL + "/v1",
		AllowOllamaRemote: false,
		VisionOnly:        true,
	})
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "qwen2.5vl:7b" {
		t.Fatalf("expected only local vision model qwen2.5vl:7b, got %+v", models)
	}
	if err := ValidateOllamaModelLocal(context.Background(), srv.URL+"/v1", "deepseek-cloud:latest", false); !errors.Is(err, ErrOllamaRemoteBlocked) {
		t.Fatalf("expected ErrOllamaRemoteBlocked, got %v", err)
	}
}

func TestOnsetGuardWatchdogAndBilingualRevisionCues(t *testing.T) {
	now := time.Now()
	g := NewOnsetGuard(3 * time.Second)
	g.nowFn = func() time.Time { return now }

	tok := g.AcquireOnset()
	if !g.IsLocked() {
		t.Fatal("expected guard to be locked after AcquireOnset")
	}
	if g.Release(tok - 1) {
		t.Fatal("stale token must not unlock")
	}
	now = now.Add(3100 * time.Millisecond)
	if g.IsLocked() {
		t.Fatal("watchdog must auto-expire lock after 3s")
	}

	if !ContainsRevisionCue("不对，帮我改成明天") || !ContainsRevisionCue("actually wait open firefox") {
		t.Fatal("expected bilingual revision cue detection")
	}
	if ContainsRevisionCue("打开设置页面") {
		t.Fatal("normal command should not trigger revision cue")
	}
	if d := EffectiveSilenceDeadline(320*time.Millisecond, "等一下换个按钮"); d < 750*time.Millisecond {
		t.Fatalf("expected extended deadline on revision cue, got %v", d)
	}
}
