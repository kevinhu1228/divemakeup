package classic

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/media/speech"
)

// TestV0716MOSSLiveRoundTripSmoke exercises the real MOSS Platform (https://api.mosi.cn/v1)
// across FetchModels, Classic Planner (Nex-N2.6 + screenshot + reasoning_effort=low),
// MOSS TTS (48kHz -> 24kHz PCM16 pure-Go downsample), and MOSS Transcribe Pro round-trip.
// Strictly opt-in (skipped unless DIVE_LIVE_MOSS_SMOKE=1 and MOSS_API_KEY are set); never logs keys.
func TestV0716MOSSLiveRoundTripSmoke(t *testing.T) {
	if os.Getenv("DIVE_LIVE_MOSS_SMOKE") != "1" {
		t.Skip("set DIVE_LIVE_MOSS_SMOKE=1 and MOSS_API_KEY to run live MOSS API smoke test")
	}
	key := bytes.TrimSpace([]byte(os.Getenv("MOSS_API_KEY")))
	defer config.ZeroBytes(key)
	if len(key) == 0 {
		t.Fatal("MOSS_API_KEY must be set when DIVE_LIVE_MOSS_SMOKE=1")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Live GET /v1/models discovery with ExcludeAudioOnly=true.
	models, err := speech.FetchModels(ctx, speech.DiscoverOptions{
		BaseURL:          config.DefaultMOSSBaseURL,
		APIKeyBytes:      key,
		ExcludeAudioOnly: true,
		Timeout:          15 * time.Second,
	})
	if err != nil {
		t.Fatalf("FetchModels(MOSS): %v", err)
	}
	if len(models) == 0 {
		t.Fatal("FetchModels(MOSS) returned 0 models")
	}
	var sawNex bool
	for _, m := range models {
		if m.AudioOnly {
			t.Fatalf("audio-only model leaked through FetchModels(ExcludeAudioOnly=true): %q", m.ID)
		}
		if m.ID == config.DefaultMOSSVisionModel {
			sawNex = true
		}
	}
	if !sawNex {
		t.Fatalf("expected %q in MOSS /v1/models, got %+v", config.DefaultMOSSVisionModel, models)
	}
	t.Logf("FetchModels OK: %d non-audio models discovered (nex-n2.6 present)", len(models))

	// 2. Live Classic Planner with Nex-N2.6 + inline JPEG screenshot.
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 32, G: 140, B: 220, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 75}); err != nil {
		t.Fatalf("encode test jpeg: %v", err)
	}
	planner, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:    config.DefaultMOSSBaseURL + "/chat/completions",
		Model:       config.DefaultMOSSVisionModel,
		APIKeyBytes: key,
		SendImage:   true,
		MaxTokens:   2048,
		Timeout:     30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatPlanner(MOSS): %v", err)
	}
	defer planner.Close()

	dec, err := planner.Plan(ctx, PlanRequest{
		TaskID:  "moss-live-smoke",
		Prompt:  "Open https://www.google.com in Safari",
		StepSeq: 1,
		Observation: domain.ObservationSnapshot{
			ObservationID: "moss-obs-1",
			CapturedAt:    time.Now(),
			EncodedJPEG:   jpgBuf.Bytes(),
			ActiveWindow: domain.WindowIdentity{
				WindowID: "win-finder",
				AppID:    "com.apple.finder",
				Title:    "Desktop",
				Bounds:   domain.Rect{X: 0, Y: 0, Width: 1440, Height: 900},
			},
		},
	})
	if err != nil {
		t.Fatalf("ClassicPlanner(Nex-N2.6): %v", err)
	}
	if dec.Action == nil || dec.Action.Kind != domain.ActionOpenURL {
		t.Fatalf("expected ActionOpenURL from Nex-N2.6, got %+v", dec.Action)
	}
	t.Logf("ClassicPlanner(Nex-N2.6) OK: kind=%s text=%q app=%q summary=%q", dec.Action.Kind, dec.Action.Text, dec.Action.App, dec.Summary)

	// 3. Live MOSS TTS 2.0 (48kHz -> 24kHz PCM16 pure-Go resample).
	tts, err := speech.NewTTSClient(speech.TTSConfig{
		BaseURL: config.DefaultMOSSBaseURL,
		Model:   config.DefaultMOSSTTSModel,
		Voice:   config.DefaultMOSSTTSVoiceZH,
		APIKeyFunc: func() ([]byte, error) {
			return bytes.Clone(key), nil
		},
		Timeout: 25 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewTTSClient(MOSS): %v", err)
	}
	defer tts.Close()

	pcm24k, err := tts.SynthesizePCM24k(ctx, "打开浏览器")
	if err != nil {
		t.Fatalf("MOSS TTS SynthesizePCM24k: %v", err)
	}
	if len(pcm24k) < 4800 {
		t.Fatalf("MOSS TTS returned unexpectedly short PCM24k: %d bytes", len(pcm24k))
	}
	t.Logf("MOSS TTS OK: pcm24k=%d bytes (~%.2fs at 24kHz)", len(pcm24k), float64(len(pcm24k))/(24000*2))

	// 4. Round-trip resampled audio back into MOSS Transcribe Pro (24kHz -> 16kHz -> WAV -> STT).
	pcm16k := speech.ResamplePCM16Mono(pcm24k, 24000, 16000)
	stt, err := speech.NewSTTClient(speech.STTConfig{
		BaseURL:  config.DefaultMOSSBaseURL,
		Model:    config.DefaultMOSSSTTModel,
		Language: "zh",
		APIKeyFunc: func() ([]byte, error) {
			return bytes.Clone(key), nil
		},
		Timeout: 25 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSTTClient(MOSS): %v", err)
	}
	defer stt.Close()

	transcript, err := stt.Transcribe(ctx, pcm16k, 16000)
	if err != nil {
		t.Fatalf("MOSS STT Transcribe: %v", err)
	}
	if strings.TrimSpace(transcript) == "" {
		t.Fatal("MOSS STT returned empty transcript for synthesized speech")
	}
	t.Logf("MOSS STT round-trip OK: transcript=%q", transcript)
}
