package speech

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
)

func synthSinePCM16(sampleRate int, freqHz float64, samples int) []byte {
	out := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		v := math.Sin(2*math.Pi*freqHz*float64(i)/float64(sampleRate)) * 16000
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(v)))
	}
	return out
}

func TestV0716MOSSTTSVoiceIDAnd48kTo24kResample(t *testing.T) {
	// 0.1s of 48kHz mono PCM16 (4800 samples = 9600 bytes) -> must downsample to 2400 samples (4800 bytes).
	src48k := synthSinePCM16(48000, 440, 4800)

	var gotPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speech" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "audio/pcm")
		w.Header().Set("X-Audio-Sample-Rate", "48000")
		w.Header().Set("X-Audio-Bit-Depth", "16")
		w.Header().Set("X-Audio-Channels", "1")
		_, _ = w.Write(src48k)
	}))
	defer srv.Close()

	tts, err := NewTTSClient(TTSConfig{
		BaseURL: srv.URL + "/v1",
		Model:   config.DefaultMOSSTTSModel,
		Voice:   "alloy", // non-UUID legacy default must safely resolve to MOSS public voice UUID
		Speed:   1.2,
	})
	if err != nil {
		t.Fatalf("NewTTSClient: %v", err)
	}
	defer tts.Close()

	pcm24k, err := tts.SynthesizePCM24k(context.Background(), "你好，欢迎使用 Dive Makeup")
	if err != nil {
		t.Fatalf("SynthesizePCM24k: %v", err)
	}
	if gotPayload["voice_id"] != config.DefaultMOSSTTSVoiceZH {
		t.Fatalf("expected voice_id=%q, got %+v", config.DefaultMOSSTTSVoiceZH, gotPayload)
	}
	if _, hasVoice := gotPayload["voice"]; hasVoice {
		t.Fatalf("MOSS TTS payload must not include OpenAI 'voice' field: %+v", gotPayload)
	}
	if _, hasSpeed := gotPayload["speed"]; hasSpeed {
		t.Fatalf("MOSS TTS payload must not include unsupported 'speed' field: %+v", gotPayload)
	}
	if len(pcm24k) != 4800 {
		t.Fatalf("expected 4800 bytes (24kHz 0.1s PCM16), got %d bytes", len(pcm24k))
	}
	// Verify first 24kHz sample matches boxcar average of first two 48kHz samples.
	s0 := int32(int16(binary.LittleEndian.Uint16(src48k[0:2])))
	s1 := int32(int16(binary.LittleEndian.Uint16(src48k[2:4])))
	wantFirst := int16((s0 + s1) / 2)
	gotFirst := int16(binary.LittleEndian.Uint16(pcm24k[0:2]))
	if gotFirst != wantFirst {
		t.Fatalf("first resampled sample = %d, want %d", gotFirst, wantFirst)
	}
}

func TestV0716ResamplePCM16MonoGeneralRatiosAndWAVHeader(t *testing.T) {
	// 16kHz -> 24kHz upsample (1600 samples -> 2400 samples).
	src16k := synthSinePCM16(16000, 440, 1600)
	up24k := ResamplePCM16Mono(src16k, 16000, 24000)
	if len(up24k) != 2400*2 {
		t.Fatalf("16k->24k len = %d, want %d", len(up24k), 2400*2)
	}
	// Odd-byte truncation safety.
	odd := append(append([]byte{}, src16k[:10]...), 0xFF)
	same := ResamplePCM16Mono(odd, 24000, 24000)
	if len(same) != 10 {
		t.Fatalf("odd-byte same-rate len = %d, want 10", len(same))
	}

	// WAV response with 48kHz header is stripped and resampled to 24kHz automatically.
	wav48k := EncodePCM16WAV(synthSinePCM16(48000, 440, 480), 48000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wav48k)
	}))
	defer srv.Close()

	tts, err := NewTTSClient(TTSConfig{BaseURL: srv.URL + "/v1", Model: "kokoro", Voice: "alloy"})
	if err != nil {
		t.Fatalf("NewTTSClient: %v", err)
	}
	defer tts.Close()
	out, err := tts.SynthesizePCM24k(context.Background(), "hello")
	if err != nil {
		t.Fatalf("SynthesizePCM24k WAV: %v", err)
	}
	if len(out) != 240*2 {
		t.Fatalf("WAV 48k->24k len = %d, want %d", len(out), 240*2)
	}
}

func TestV0716FetchModelsExcludesAudioOnlyAndDetectsMOSSVision(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{
				{"id": "nex-n2.6"},
				{"id": "moss-transcribe-diarize-pro"},
				{"id": "moss-tts-2.0-flash-preview"},
				{"id": "moss-speech"},
				{"id": "moss-voice-design-2.0"},
				{"id": "tob-kimi-k3"},
			},
		})
	}))
	defer srv.Close()

	models, err := FetchModels(context.Background(), DiscoverOptions{
		BaseURL:          srv.URL + "/v1",
		ExcludeAudioOnly: true,
	})
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 non-audio models (nex-n2.6, tob-kimi-k3), got %+v", models)
	}
	var sawNex bool
	for _, m := range models {
		if m.AudioOnly {
			t.Fatalf("audio-only model leaked through ExcludeAudioOnly: %+v", m)
		}
		if m.ID == "nex-n2.6" {
			sawNex = true
			if !m.VisionCapable || !m.ReasoningModel {
				t.Fatalf("expected nex-n2.6 vision+reasoning=true, got %+v", m)
			}
		}
	}
	if !sawNex {
		t.Fatalf("missing nex-n2.6 in discovered models: %+v", models)
	}
}

func TestV0716FetchModelsAnthropicHeadersAndInferencePathNormalization(t *testing.T) {
	var gotPath, gotAPIKey, gotVersion, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{
				{"id": "claude-sonnet-5-5"},
				{"id": "deepseek-reasoner"},
			},
		})
	}))
	defer srv.Close()

	// Full /v1/messages endpoint normalizes to /v1/models and uses x-api-key + anthropic-version.
	models, err := FetchModels(context.Background(), DiscoverOptions{
		BaseURL:          srv.URL + "/v1/messages",
		Protocol:         config.CustomProtocolAnthropic,
		APIKeyBytes:      []byte("test-ant-token"),
		VisionOnly:       true,
		ExcludeAudioOnly: true,
	})
	if err != nil {
		t.Fatalf("FetchModels(Anthropic): %v", err)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("normalized models path = %q, want /v1/models", gotPath)
	}
	if gotAPIKey != "test-ant-token" || gotVersion != discoveryAnthropicVersion || gotAuth != "" {
		t.Fatalf("unexpected Anthropic discovery auth headers: version=%q hasAuth=%v", gotVersion, gotAuth != "")
	}
	if len(models) != 1 || models[0].ID != "claude-sonnet-5-5" {
		t.Fatalf("expected VisionOnly to filter out text-only deepseek-reasoner, got %+v", models)
	}

	// OpenAI full /v1/chat/completions endpoint normalizes to /v1/models as well.
	if got := normalizeModelsListEndpoint("https://api.mosi.cn/v1/chat/completions"); got != "https://api.mosi.cn/v1/models" {
		t.Fatalf("normalizeModelsListEndpoint(chat/completions) = %q", got)
	}
	if got := normalizeModelsListEndpoint("https://api.openai.com/v1/responses"); got != "https://api.openai.com/v1/models" {
		t.Fatalf("normalizeModelsListEndpoint(responses) = %q", got)
	}
}
