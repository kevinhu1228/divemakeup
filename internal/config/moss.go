package config

import (
	"net/url"
	"strings"
)

// Verified MOSS Platform (https://api.mosi.cn/v1) canonical defaults and public TTS voices.
const (
	DefaultMOSSBaseURL     = "https://api.mosi.cn/v1"
	DefaultMOSSVisionModel = "nex-n2.6"
	DefaultMOSSSTTModel    = "moss-transcribe-diarize-pro"
	DefaultMOSSTTSModel    = "moss-tts-2.0-flash-preview"
	DefaultMOSSTTSVoiceZH  = "6cc93520-3207-4f7a-bca9-2d560b9c306b" // 沐沐 (zh-CN)
	DefaultMOSSTTSVoiceZH2 = "6c3152b1-1d4f-4e49-ade3-09f447712fec" // 暖暖 (zh-CN)
	DefaultMOSSTTSVoiceEN  = "8145ed9d-8938-4eaf-9a33-8a0973585334" // Osric (en-US)
	DefaultMOSSTTSVoiceEN2 = "74e5f1da-742d-48ab-bbe2-e579e66a5945" // Cyril (en-US)
	DefaultMOSSTTSVoiceEN3 = "502dcc08-051e-47e3-8376-d70b43e49e8e" // Niles (en-US)
)

// MOSSPublicVoice describes one verified public voice exposed by GET /v1/audio/voices/public.
type MOSSPublicVoice struct {
	VoiceID string
	Name    string
	Locale  string
}

// MOSSPublicVoices returns a fresh slice of verified MOSS public TTS voices.
func MOSSPublicVoices() []MOSSPublicVoice {
	return []MOSSPublicVoice{
		{VoiceID: DefaultMOSSTTSVoiceZH, Name: "沐沐", Locale: "zh-CN"},
		{VoiceID: DefaultMOSSTTSVoiceZH2, Name: "暖暖", Locale: "zh-CN"},
		{VoiceID: DefaultMOSSTTSVoiceEN, Name: "Osric", Locale: "en-US"},
		{VoiceID: DefaultMOSSTTSVoiceEN2, Name: "Cyril", Locale: "en-US"},
		{VoiceID: DefaultMOSSTTSVoiceEN3, Name: "Niles", Locale: "en-US"},
	}
}

// IsMOSSEndpoint reports whether rawURL targets MOSS Platform's official domain (api.mosi.cn / *.mosi.cn).
func IsMOSSEndpoint(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	return host == "mosi.cn" || strings.HasSuffix(host, ".mosi.cn")
}

// IsMOSSReasoningModel reports whether model is a MOSS Nex reasoning-enabled multimodal model
// that rejects thinking.type="disabled" (HTTP 400) and requires reasoning_effort="low".
func IsMOSSReasoningModel(model string) bool {
	slug := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndexByte(slug, '/'); idx >= 0 && idx+1 < len(slug) {
		slug = slug[idx+1:]
	}
	return slug == "nex-n2.6" || strings.HasPrefix(slug, "nex-n2.6-")
}

// DefaultMOSSTTSVoiceForLanguage selects a verified public MOSS voice UUID matching lang.
func DefaultMOSSTTSVoiceForLanguage(lang string) string {
	switch NormalizeLanguageCode(lang) {
	case "zh", "zh-TW":
		return DefaultMOSSTTSVoiceZH
	default:
		return DefaultMOSSTTSVoiceEN
	}
}

// ResolveMOSSTTSVoiceID normalizes a configured TTS voice string into a valid MOSS voice_id UUID.
// Valid UUIDs pass through unchanged; friendly public voice names map to their canonical UUID;
// empty or non-UUID OpenAI placeholders (e.g. "alloy") safely fall back to DefaultMOSSTTSVoiceZH.
func ResolveMOSSTTSVoiceID(raw string) string {
	s := strings.TrimSpace(raw)
	if isUUIDLike(s) {
		return s
	}
	switch strings.ToLower(s) {
	case "沐沐", "mumu":
		return DefaultMOSSTTSVoiceZH
	case "暖暖", "nuannuan":
		return DefaultMOSSTTSVoiceZH2
	case "osric":
		return DefaultMOSSTTSVoiceEN
	case "cyril":
		return DefaultMOSSTTSVoiceEN2
	case "niles":
		return DefaultMOSSTTSVoiceEN3
	default:
		return DefaultMOSSTTSVoiceZH
	}
}

func isUUIDLike(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// IsKnownAudioOnlyModel reports whether model is a speech/audio/image-utility model that MUST NOT
// be selected as a desktop vision planner or visual grounder.
func IsKnownAudioOnlyModel(model string) bool {
	slug := strings.ToLower(strings.TrimSpace(model))
	if slug == "" {
		return false
	}
	if idx := strings.LastIndexByte(slug, '/'); idx >= 0 && idx+1 < len(slug) {
		slug = slug[idx+1:]
	}
	for _, prefix := range []string{
		"moss-tts",
		"moss-transcribe",
		"moss-speech",
		"moss-voice-",
		"moss-image-prompt-",
		"whisper-",
		"tts-",
		"kokoro",
		"sensevoice",
		"paraformer",
		"cosyvoice",
	} {
		if strings.HasPrefix(slug, prefix) {
			return true
		}
	}
	for _, tok := range []string{"-transcribe", "-tts", "-diarize", "-asr"} {
		if strings.Contains(slug, tok) {
			return true
		}
	}
	return false
}

// ModelCapabilities summarizes deterministic capability badges for a model ID in UI selectors.
type ModelCapabilities struct {
	Vision    bool
	Reasoning bool
	Voice     bool
	FreeTier  bool
	AudioOnly bool
	TextOnly  bool
}

// InferModelCapabilities derives deterministic capability metadata for modelID (optionally
// enriched by platform metadata) for Onboarding and Settings capability badges.
func InferModelCapabilities(modelID string, platform PlatformID) ModelCapabilities {
	slug := strings.ToLower(strings.TrimSpace(modelID))
	if slug == "" {
		return ModelCapabilities{}
	}
	base := slug
	if idx := strings.LastIndexByte(slug, '/'); idx >= 0 && idx+1 < len(slug) {
		base = slug[idx+1:]
	}
	caps := ModelCapabilities{
		AudioOnly: IsKnownAudioOnlyModel(slug),
		TextOnly:  IsKnownTextOnlyModel(slug),
		FreeTier:  strings.Contains(slug, ":free") || strings.HasSuffix(slug, "/free") || strings.HasSuffix(base, "-free"),
	}
	if spec, ok := LookupPlatform(platform); ok && spec.FreeTierAvailable && (slug == strings.ToLower(spec.VisionModel) || (platform == PlatformGemini && strings.HasPrefix(slug, "gemini-"))) {
		caps.FreeTier = true
	}
	if caps.AudioOnly {
		caps.Voice = true
		return caps
	}
	if entry, ok := LookupModelCapability(slug); ok {
		caps.Vision = entry.ScreenVision == CapSupported
		caps.Voice = entry.AudioInOut == CapSupported
	}
	if !caps.Vision && !caps.TextOnly {
		for _, tok := range []string{
			"nex-n2.6", "vl", "vision", "omni", "gpt-4o", "gpt-5", "gpt-6", "gpt-realtime", "gpt-live",
			"claude-3", "claude-4", "claude-5", "claude-sonnet", "claude-opus", "claude-haiku",
			"gemini", "llava", "minicpm", "pixtral", "ui-tars", "gui-actor", "dexter",
			"glm-4.6v", "glm-5v", "glm-5.4", "deepseek-v4.1", "deepseek-flash", "kimi-k3", "minimax-m4", "qwen3.5", "qwen3.8",
			"openrouter/free",
		} {
			if strings.Contains(slug, tok) {
				caps.Vision = true
				break
			}
		}
	}
	if !caps.Voice {
		for _, tok := range []string{"realtime", "omni", "-live", "live-", "1.3.0.0"} {
			if strings.Contains(slug, tok) {
				caps.Voice = true
				break
			}
		}
	}
	for _, tok := range []string{"nex-n2.6", "reasoner", "r1", "o1", "o3", "o4", "thinking", "deepseek-v4", "glm-5.4", "kimi-k3", "qwen3.5-plus", "qwen3.8"} {
		if strings.Contains(slug, tok) {
			caps.Reasoning = true
			break
		}
	}
	return caps
}
