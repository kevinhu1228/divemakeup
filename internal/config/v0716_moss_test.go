package config

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestV0716MOSSPlatformRegistryAndKeyIsolation(t *testing.T) {
	spec, ok := LookupPlatform(PlatformMOSS)
	if !ok {
		t.Fatal("LookupPlatform(PlatformMOSS) returned false")
	}
	if spec.PrimaryKey != SecretKeyMOSSAPIKey {
		t.Fatalf("PrimaryKey = %q, want %q", spec.PrimaryKey, SecretKeyMOSSAPIKey)
	}
	if spec.DefaultBaseURL != DefaultMOSSBaseURL {
		t.Fatalf("DefaultBaseURL = %q, want %q", spec.DefaultBaseURL, DefaultMOSSBaseURL)
	}
	if spec.SupportsRealtimeWS || !spec.SupportsSpeechStandalone {
		t.Fatalf("unexpected capabilities: realtime=%v speech=%v", spec.SupportsRealtimeWS, spec.SupportsSpeechStandalone)
	}
	if got := VendorFallbackSecretKeyForURL("https://api.mosi.cn/v1"); got != SecretKeyMOSSAPIKey {
		t.Fatalf("VendorFallbackSecretKeyForURL(api.mosi.cn) = %q, want %q", got, SecretKeyMOSSAPIKey)
	}
	if got := VendorFallbackSecretKeyForURL("https://api.mosi.cn/v1/audio/speech"); got != SecretKeyMOSSAPIKey {
		t.Fatalf("VendorFallbackSecretKeyForURL(audio/speech) = %q, want %q", got, SecretKeyMOSSAPIKey)
	}
	if got := VendorFallbackSecretKeyForURL("https://api.mosi.cn.evil.example/v1"); got != "" {
		t.Fatalf("expected fail-closed empty fallback for lookalike host, got %q", got)
	}
	if got := ClassifyRemoteAIProviderID("https://api.mosi.cn/v1/chat/completions"); got != "moss" {
		t.Fatalf("ClassifyRemoteAIProviderID(api.mosi.cn) = %q, want moss", got)
	}
	if !slices.Contains(AllTrackedSecretKeys(), SecretKeyMOSSAPIKey) {
		t.Fatal("AllTrackedSecretKeys missing SecretKeyMOSSAPIKey")
	}
	if !slices.Contains(HostBoundSecretSlots(), SecretKeyMOSSAPIKey) {
		t.Fatal("HostBoundSecretSlots missing SecretKeyMOSSAPIKey")
	}
	if lbl := TargetVendorLabelForSecretKey(SecretKeyMOSSAPIKey); lbl != "MOSS Platform" {
		t.Fatalf("TargetVendorLabelForSecretKey = %q, want MOSS Platform", lbl)
	}

	canary := "secret-moss-canary-9988"
	adv := CheckAPIKeyPrefixAdvisory(SecretKeyMOSSAPIKey, []byte("sk-ant-"+canary))
	if adv == "" {
		t.Fatal("expected non-empty prefix advisory for foreign key prefix on MOSS slot")
	}
	if strings.Contains(adv, canary) {
		t.Fatal("prefix advisory leaked secret canary material")
	}

	mem := NewMemorySecretStore()
	if err := mem.Set(SecretKeyMOSSAPIKey, []byte("moss-dummy-key")); err != nil {
		t.Fatalf("MemorySecretStore.Set(SecretKeyMOSSAPIKey): %v", err)
	}
	got, err := mem.Get(SecretKeyMOSSAPIKey)
	if err != nil {
		t.Fatalf("MemorySecretStore.Get(SecretKeyMOSSAPIKey): %v", err)
	}
	defer ZeroBytes(got)
	if !bytes.Equal(got, []byte("moss-dummy-key")) {
		t.Fatalf("MemorySecretStore.Get(SecretKeyMOSSAPIKey) mismatch (len=%d)", len(got))
	}
}

func TestV0716MOSSOneKeyActivatesAllRoles(t *testing.T) {
	baseZH := DefaultConfig()
	baseZH.UI.Language = "zh"
	patchedZH, roles, err := BuildPlatformConfigPatchDetailed(baseZH, PlatformMOSS, "", "", "", "")
	if err != nil {
		t.Fatalf("BuildPlatformConfigPatchDetailed(MOSS zh): %v", err)
	}
	if patchedZH.Provider.Active != ProviderCustom ||
		patchedZH.Provider.CustomBaseURL != DefaultMOSSBaseURL ||
		patchedZH.Provider.CustomModel != DefaultMOSSVisionModel ||
		!patchedZH.Provider.DisableThinking {
		t.Fatalf("unexpected primary config: %+v", patchedZH.Provider)
	}
	if !patchedZH.Grounding.Enabled || patchedZH.Grounding.BaseURL != DefaultMOSSBaseURL || patchedZH.Grounding.Model != DefaultMOSSVisionModel {
		t.Fatalf("unexpected grounding config: %+v", patchedZH.Grounding)
	}
	if !patchedZH.Planner.Enabled || !patchedZH.Planner.SendImage || !patchedZH.Planner.DisableThinking || patchedZH.Planner.BaseURL != DefaultMOSSBaseURL || patchedZH.Planner.Model != DefaultMOSSVisionModel {
		t.Fatalf("unexpected planner config: %+v", patchedZH.Planner)
	}
	if !patchedZH.Speech.STTEnabled || patchedZH.Speech.STTProvider != SpeechSTTOpenAICompat || patchedZH.Speech.STTBaseURL != DefaultMOSSBaseURL || patchedZH.Speech.STTModel != DefaultMOSSSTTModel {
		t.Fatalf("unexpected STT config: %+v", patchedZH.Speech)
	}
	if !patchedZH.Speech.TTSEnabled || patchedZH.Speech.TTSProvider != SpeechTTSOpenAICompat || patchedZH.Speech.TTSBaseURL != DefaultMOSSBaseURL || patchedZH.Speech.TTSModel != DefaultMOSSTTSModel || patchedZH.Speech.TTSVoice != DefaultMOSSTTSVoiceZH {
		t.Fatalf("unexpected TTS config: %+v", patchedZH.Speech)
	}
	wantRoles := []ActivatedRoleCode{RoleCodeVisionGrounding, RoleCodeDecision, RoleCodePlanner, RoleCodeSpeechSTTTTS}
	if !slices.Equal(roles, wantRoles) {
		t.Fatalf("activated roles = %v, want %v", roles, wantRoles)
	}

	// English locale selects verified English public voice (Osric).
	baseEN := DefaultConfig()
	baseEN.UI.Language = "en"
	patchedEN, _, err := BuildPlatformConfigPatchDetailed(baseEN, PlatformMOSS, "", "", "", "")
	if err != nil {
		t.Fatalf("BuildPlatformConfigPatchDetailed(MOSS en): %v", err)
	}
	if patchedEN.Speech.TTSVoice != DefaultMOSSTTSVoiceEN {
		t.Fatalf("EN TTSVoice = %q, want %q", patchedEN.Speech.TTSVoice, DefaultMOSSTTSVoiceEN)
	}

	// Selecting an audio-only model for primary vision/planner must fail closed.
	for _, badModel := range []string{"moss-tts-2.0-flash-preview", "moss-transcribe-diarize-pro", "moss-speech"} {
		if _, _, err := BuildPlatformConfigPatchDetailed(baseZH, PlatformMOSS, "", "", "", badModel); err == nil {
			t.Fatalf("expected error rejecting audio-only model %q as primary vision/planner", badModel)
		}
	}
}

func TestV0716MOSSApplyDisableThinkingAndStrip(t *testing.T) {
	localCfg := DefaultConfig().LocalLLM
	p := map[string]any{"model": "nex-n2.6"}
	if !ApplyDisableThinkingForModel(p, "https://api.mosi.cn/v1/chat/completions", "nex-n2.6", localCfg) {
		t.Fatal("expected ApplyDisableThinkingForModel to inject reasoning_effort for MOSS")
	}
	if p["reasoning_effort"] != "low" {
		t.Fatalf("reasoning_effort = %v, want low", p["reasoning_effort"])
	}
	if _, hasThinking := p["thinking"]; hasThinking {
		t.Fatalf("MOSS payload must NEVER contain thinking.type=disabled (causes HTTP 400): %+v", p)
	}
	if _, hasThink := p["think"]; hasThink {
		t.Fatalf("MOSS payload must not contain think: %+v", p)
	}
	if _, hasKwargs := p["chat_template_kwargs"]; hasKwargs {
		t.Fatalf("MOSS payload must not contain chat_template_kwargs: %+v", p)
	}

	// Caller-supplied reasoning_effort must be respected.
	pCustom := map[string]any{"model": "nex-n2.6", "reasoning_effort": "high"}
	ApplyDisableThinkingForModel(pCustom, "https://api.mosi.cn/v1/chat/completions", "nex-n2.6", localCfg)
	if pCustom["reasoning_effort"] != "high" {
		t.Fatalf("expected caller reasoning_effort=high preserved, got %v", pCustom["reasoning_effort"])
	}

	// StripDisableThinkingPayload removes thinking/think/chat_template_kwargs while preserving
	// caller-configured reasoning_effort (Codex P2).
	pCustom["thinking"] = map[string]any{"type": "disabled"}
	StripDisableThinkingPayload(pCustom)
	if _, has := pCustom["thinking"]; has {
		t.Fatal("expected StripDisableThinkingPayload to remove thinking")
	}
	if pCustom["reasoning_effort"] != "high" {
		t.Fatalf("expected StripDisableThinkingPayload to preserve caller reasoning_effort=high, got %v", pCustom["reasoning_effort"])
	}
}

func TestV0716ModelCapabilitiesVoiceHelpersAndMigration(t *testing.T) {
	capsNex := InferModelCapabilities("nex-n2.6", PlatformMOSS)
	if !capsNex.Vision || !capsNex.Reasoning || capsNex.AudioOnly {
		t.Fatalf("unexpected nex-n2.6 capabilities: %+v", capsNex)
	}
	capsTTS := InferModelCapabilities("moss-tts-2.0-flash-preview", PlatformMOSS)
	if !capsTTS.AudioOnly || capsTTS.Vision || !capsTTS.Voice {
		t.Fatalf("unexpected moss-tts capabilities: %+v", capsTTS)
	}
	capsSTT := InferModelCapabilities("moss-transcribe-diarize-pro", PlatformMOSS)
	if !capsSTT.AudioOnly || capsSTT.Vision || !capsSTT.Voice {
		t.Fatalf("unexpected moss-transcribe capabilities: %+v", capsSTT)
	}

	if got := ResolveMOSSTTSVoiceID("alloy"); got != DefaultMOSSTTSVoiceZH {
		t.Fatalf("ResolveMOSSTTSVoiceID(alloy) = %q, want %q", got, DefaultMOSSTTSVoiceZH)
	}
	if got := ResolveMOSSTTSVoiceID("Osric"); got != DefaultMOSSTTSVoiceEN {
		t.Fatalf("ResolveMOSSTTSVoiceID(Osric) = %q, want %q", got, DefaultMOSSTTSVoiceEN)
	}
	customUUID := "11111111-2222-3333-4444-555555555555"
	if got := ResolveMOSSTTSVoiceID(customUUID); got != customUUID {
		t.Fatalf("ResolveMOSSTTSVoiceID(uuid) = %q, want %q", got, customUUID)
	}
	if len(MOSSPublicVoices()) != 5 {
		t.Fatalf("expected 5 public MOSS voices, got %d", len(MOSSPublicVoices()))
	}

	// Retired moss-transcribe-1.0 on api.mosi.cn auto-migrates to moss-transcribe-diarize-pro.
	cfg := DefaultConfig()
	cfg.Speech.STTEnabled = true
	cfg.Speech.STTProvider = SpeechSTTOpenAICompat
	cfg.Speech.STTBaseURL = DefaultMOSSBaseURL
	cfg.Speech.STTModel = "moss-transcribe-1.0"
	migrated, notes := MigrateDeprecatedModelIDs(cfg)
	if migrated.Speech.STTModel != DefaultMOSSSTTModel || len(notes) == 0 {
		t.Fatalf("expected moss-transcribe-1.0 migration, got model=%q notes=%v", migrated.Speech.STTModel, notes)
	}

	// Non-Gemini platforms must not tag paid gemini-* models as FreeTier unless explicit :free.
	if capsPaidOR := InferModelCapabilities("google/gemini-2.5-pro", PlatformOpenRouter); capsPaidOR.FreeTier {
		t.Fatalf("expected paid openrouter gemini model to have FreeTier=false, got %+v", capsPaidOR)
	}
	if capsFreeOR := InferModelCapabilities("google/gemini-2.5-pro:free", PlatformOpenRouter); !capsFreeOR.FreeTier {
		t.Fatalf("expected :free openrouter gemini model to have FreeTier=true, got %+v", capsFreeOR)
	}

	// Switching to a MOSS text-only model must explicitly disable and reset prior vendor Grounding (DeepSeek P1-3).
	prev := DefaultConfig()
	prev.UI.Language = "zh"
	prev.Grounding.Enabled = true
	prev.Grounding.BaseURL = "https://api.siliconflow.cn/v1"
	prev.Grounding.Model = "Qwen/Qwen2.5-VL-72B-Instruct"
	patchedText, rolesText, err := BuildPlatformConfigPatchDetailed(prev, PlatformMOSS, "", "", "", "deepseek-v4-pro")
	if err != nil {
		t.Fatalf("BuildPlatformConfigPatchDetailed(MOSS text-only): %v", err)
	}
	if patchedText.Grounding.Enabled {
		t.Fatal("expected MOSS text-only activation to disable Grounding")
	}
	if patchedText.Grounding.BaseURL != DefaultMOSSBaseURL {
		t.Fatalf("expected MOSS text-only activation to clear prior vendor Grounding.BaseURL, got %q", patchedText.Grounding.BaseURL)
	}
	for _, rc := range rolesText {
		if rc == RoleCodeVisionGrounding {
			t.Fatalf("expected text-only MOSS activation to omit RoleCodeVisionGrounding, got %v", rolesText)
		}
	}
}
