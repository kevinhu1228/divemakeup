package ui

import (
	"slices"
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
)

func TestV0716_MOSSOnboardingCapabilitiesFetchAndAutoSwitch(t *testing.T) {
	mygoui.TakeTurn(t)
	langSig := mygoui.NewSignal(LangEN)
	st := NewOnboardingUIState(
		langSig,
		control.OnboardingState{Step: control.OnboardingStepProviderSetup},
		control.PermissionSnapshot{},
	)
	st.ChooseAISubview.Set("multi_platform")
	st.SelectedPlatform.Set(config.PlatformBailian)
	st.SelectedModel.Set(firstPlatformPreset(config.PlatformBailian))

	var discoverCalls int
	var gotDiscPlatform config.PlatformID
	st.OnDiscoverCloudModels = func(platform config.PlatformID, apiKey, region, customURL string) {
		discoverCalls++
		gotDiscPlatform = platform
		st.CloudDiscoveredModels.Set([]string{"nex-n2.6", "nex-n2.6-2026-11-05"})
		st.CloudDiscoverStatus.Set(v0716Format(LangEN, "fetch_models_found", 2))
	}

	tt := mygoui.NewTester(func() { RenderOnboarding(st) }, 760, 660)
	defer tt.Close()
	tt.Frame()

	// 1. Auto-switch platform on pasting an unambiguous OpenRouter key prefix (sk-or-).
	if err := tt.Click(v070For(LangEN).OnbAPIKeyInputLabel); err != nil {
		t.Fatalf("focus API key input: %v", err)
	}
	tt.Type("sk-or-v1-dummy-test-key")
	tt.Frame()
	if st.SelectedPlatform.Get() != config.PlatformOpenRouter {
		t.Fatalf("expected auto-switch to OpenRouter on sk-or- prefix, got %q", st.SelectedPlatform.Get())
	}
	if !strings.Contains(st.AutoSwitchedNotice.Get(), "OpenRouter") {
		t.Fatalf("expected AutoSwitchedNotice to mention OpenRouter, got %q", st.AutoSwitchedNotice.Get())
	}

	// 2. Manual click on MOSS Platform overrides auto-switch and selects nex-n2.6 with Vision/Reasoning badges.
	mossLabel := platformDisplayLabel(config.PlatformMOSS, LangEN)
	if err := tt.Click(mossLabel); err != nil {
		t.Fatalf("click MOSS platform pill %q: %v", mossLabel, err)
	}
	tt.Frame()
	if st.SelectedPlatform.Get() != config.PlatformMOSS {
		t.Fatalf("SelectedPlatform = %q, want %q", st.SelectedPlatform.Get(), config.PlatformMOSS)
	}
	if st.SelectedModel.Get() != config.DefaultMOSSVisionModel {
		t.Fatalf("SelectedModel = %q, want %q", st.SelectedModel.Get(), config.DefaultMOSSVisionModel)
	}
	if !tt.HasText(v0716Label(LangEN, "cap_vision")) || !tt.HasText(v0716Label(LangEN, "cap_reasoning")) {
		t.Fatalf("expected Vision & Reasoning capability badges on nex-n2.6 chip, texts=%v", tt.Texts())
	}

	// 3. Clicking "Fetch models" invokes OnDiscoverCloudModels and renders newly discovered chip.
	if err := tt.Click(v0716Label(LangEN, "fetch_models_btn")); err != nil {
		t.Fatalf("click Fetch models button: %v", err)
	}
	tt.Frame()
	if discoverCalls != 1 || gotDiscPlatform != config.PlatformMOSS {
		t.Fatalf("OnDiscoverCloudModels calls=%d platform=%q, want 1 moss", discoverCalls, gotDiscPlatform)
	}
	if err := tt.Click("nex-n2.6-2026-11-05"); err != nil {
		t.Fatalf("click discovered model chip: %v", err)
	}
	tt.Frame()
	if st.SelectedModel.Get() != "nex-n2.6-2026-11-05" {
		t.Fatalf("SelectedModel after clicking discovered chip = %q", st.SelectedModel.Get())
	}
}

func TestV0716_MOSSSettingsSpeechVoicesDiscoveryConsentAnd8Locales(t *testing.T) {
	mygoui.TakeTurn(t)
	// 1. Consent display name, Key Vault ordering, and Diagnostics slot parity.
	if got := ConsentProviderDisplayName("moss"); got != "MOSS Platform (api.mosi.cn)" {
		t.Fatalf("ConsentProviderDisplayName(moss) = %q", got)
	}
	idxOC := slices.IndexFunc(canonicalVendorVaultEntries, func(e vendorVaultEntry) bool {
		return e.Key == config.SecretKeyOpenCodeGoAPIKey
	})
	idxMOSS := slices.IndexFunc(canonicalVendorVaultEntries, func(e vendorVaultEntry) bool {
		return e.Key == config.SecretKeyMOSSAPIKey
	})
	if idxOC < 0 || idxMOSS != idxOC+1 {
		t.Fatalf("expected SecretKeyMOSSAPIKey right after SecretKeyOpenCodeGoAPIKey (idxOC=%d idxMOSS=%d)", idxOC, idxMOSS)
	}
	rep := BuildSanitizedSupportReport(config.DefaultConfig(), control.PermissionSnapshot{}, 1, func(sk config.SecretKey) bool {
		return sk == config.SecretKeyMOSSAPIKey
	}, nil)
	if !rep.ConfiguredKeySlots[string(config.SecretKeyMOSSAPIKey)] {
		t.Fatalf("expected ConfiguredKeySlots[%q]=true", config.SecretKeyMOSSAPIKey)
	}

	// 2. All 8 languages have non-empty MOSS platform, vendor, STT/TTS, voice, and v0.7.16 labels.
	for _, lang := range all8GateLangs {
		if got := platformDisplayLabel(config.PlatformMOSS, lang); strings.TrimSpace(got) == "" || got == string(config.PlatformMOSS) {
			t.Errorf("lang=%s platformDisplayLabel(PlatformMOSS) = %q", lang, got)
		}
		if got := vendorDisplayName(lang, config.SecretKeyMOSSAPIKey); strings.TrimSpace(got) == "" {
			t.Errorf("lang=%s vendorDisplayName(SecretKeyMOSSAPIKey) empty", lang)
		}
		for key := range v0716Labels {
			if got := v0716Label(lang, key); strings.TrimSpace(got) == "" || got == key {
				t.Errorf("lang=%s v0716Label(%q) = %q", lang, key, got)
			}
		}
	}

	// 3. Settings Speech pane renders MOSS STT/TTS presets and MOSS Public Voice chips.
	cfg := config.DefaultConfig()
	cfg.Speech.STTEnabled = true
	cfg.Speech.STTProvider = config.SpeechSTTOpenAICompat
	cfg.Speech.STTBaseURL = config.DefaultMOSSBaseURL
	cfg.Speech.STTModel = config.DefaultMOSSSTTModel
	cfg.Speech.TTSEnabled = true
	cfg.Speech.TTSProvider = config.SpeechTTSOpenAICompat
	cfg.Speech.TTSBaseURL = config.DefaultMOSSBaseURL
	cfg.Speech.TTSModel = config.DefaultMOSSTTSModel
	cfg.Speech.TTSVoice = config.DefaultMOSSTTSVoiceZH

	langSig := mygoui.NewSignal(LangEN)
	st := NewSettingsState(langSig, cfg, true, nil)
	st.ActiveTab.Set(TabModels)
	st.AdvancedAIExpanded.Set(true)
	st.ModelsSub.Set(ModelsSubSpeech)

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 980)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText(v050Label(LangEN, "stt_moss_transcribe")) {
		t.Fatalf("missing MOSS Transcribe STT preset chip")
	}
	if !tt.HasText(v050Label(LangEN, "tts_moss_tts")) {
		t.Fatalf("missing MOSS TTS preset chip")
	}
	osricLbl := mossVoiceDisplayLabel(LangEN, config.DefaultMOSSTTSVoiceEN)
	if err := tt.Click(osricLbl); err != nil {
		t.Fatalf("click MOSS public voice chip %q: %v", osricLbl, err)
	}
	tt.Frame()
	if st.V030.TTSVoice.Get() != config.DefaultMOSSTTSVoiceEN {
		t.Fatalf("TTSVoice after clicking Osric = %q, want %q", st.V030.TTSVoice.Get(), config.DefaultMOSSTTSVoiceEN)
	}

	// 4. Settings Custom Primary cloud /v1/models fetch button invokes callback with protocol + excludeDedicated and applies clicked model.
	st.Provider.Set(string(config.ProviderCustom))
	st.CustomProtocol.Set(string(config.CustomProtocolAnthropic))
	st.CustomBaseURL.Set("https://api.anthropic.com/v1")
	st.CustomModel.Set("claude-sonnet-5-5")
	st.ModelsSub.Set(ModelsSubRealtime)
	var settingsFetchCalls int
	var gotProto config.CustomProtocol
	var gotExcludeDedicated bool
	st.V030.OnDiscoverCloudModels = func(role string, proto config.CustomProtocol, baseURL string, keySlot config.SecretKey, rawDraftKey string, excludeDedicated bool) {
		settingsFetchCalls++
		gotProto = proto
		gotExcludeDedicated = excludeDedicated
		st.V030.CloudDiscoverRole.Set(role)
		st.V030.CloudDiscoverURL.Set(baseURL)
		st.V030.CloudDiscoveredModels.Set([]string{"claude-sonnet-5-5-preview", "claude-opus-5-stale"})
		st.V030.CloudDiscoverStatus.Set(v0716Format(LangEN, "fetch_models_found", 2))
	}
	tt.Frame()
	if err := tt.Click(localizedDiscoveryRoleLabel(LangEN, "custom_primary") + " · " + v0716Label(LangEN, "fetch_models_btn")); err != nil {
		t.Fatalf("click Settings custom_primary Fetch models button: %v", err)
	}
	tt.Frame()
	if settingsFetchCalls != 1 {
		t.Fatalf("settingsFetchCalls = %d, want 1", settingsFetchCalls)
	}
	if gotProto != config.CustomProtocolAnthropic {
		t.Fatalf("gotProto = %q, want anthropic_compat", gotProto)
	}
	if !gotExcludeDedicated {
		t.Fatal("expected excludeDedicated=true when CustomBaseURL changed from persisted default host")
	}
	if err := tt.Click("claude-sonnet-5-5-preview"); err != nil {
		t.Fatalf("click discovered model in Settings: %v", err)
	}
	tt.Frame()
	if st.CustomModel.Get() != "claude-sonnet-5-5-preview" {
		t.Fatalf("CustomModel after clicking discovered chip = %q", st.CustomModel.Get())
	}
	// Editing BaseURL to a different endpoint must immediately hide stale discovered chips and status.
	st.CustomBaseURL.Set(config.DefaultMOSSBaseURL)
	tt.Frame()
	if tt.HasText("claude-opus-5-stale") || tt.HasText(v0716Format(LangEN, "fetch_models_found", 2)) {
		t.Fatal("expected stale discovered model chips and status to hide after BaseURL changed")
	}

	// 4b. Host-changed Settings Fetch models must NOT leak old dedicated keySlot draft (DeepSeek P2-3).
	st.KeyVault.DraftFor(config.SecretKeyCustomAPIKey).Set("sk-old-host-draft-secret")
	st.KeyVault.DraftFor(config.SecretKeyMOSSAPIKey).Set("")
	var capturedDraft string
	st.V030.OnDiscoverCloudModels = func(role string, proto config.CustomProtocol, baseURL string, keySlot config.SecretKey, rawDraftKey string, excludeDedicated bool) {
		capturedDraft = rawDraftKey
	}
	tt.Frame()
	if err := tt.Click(localizedDiscoveryRoleLabel(LangEN, "custom_primary") + " · " + v0716Label(LangEN, "fetch_models_btn")); err != nil {
		t.Fatalf("click Settings custom_primary Fetch models after host change: %v", err)
	}
	if capturedDraft != "" {
		t.Fatalf("expected old dedicated draft to be suppressed after host change, got len=%d", len(capturedDraft))
	}

	// 5. Loopback discovery must never leak an unsaved cloud key draft (Codex P1).
	app := &DesktopApp{Core: &SessionCore{secrets: config.NewMemorySecretStore()}}
	gotKey, err := app.resolveCloudDiscoveryKey(config.SecretKeyCustomAPIKey, "sk-cloud-secret-draft", "http://127.0.0.1:11434/v1", false, false)
	if err != nil {
		t.Fatalf("resolveCloudDiscoveryKey(loopback): %v", err)
	}
	if len(gotKey) != 0 {
		t.Fatalf("expected loopback discovery to ignore cloud key draft, got non-empty key (len=%d)", len(gotKey))
	}

	// 6. Role-specific default URL resolution prevents blank Planner/Grounding fields from falling back to CustomBaseURL.
	if got := effectiveDiscoveryURLForRole("planner", ""); got != normalizedDiscoveryURL(config.DefaultPlannerBaseURL) {
		t.Fatalf("effectiveDiscoveryURLForRole(planner, empty) = %q, want %q", got, config.DefaultPlannerBaseURL)
	}
	if got := effectiveDiscoveryURLForRole("grounding", ""); got != normalizedDiscoveryURL(config.DefaultGroundingBaseURL) {
		t.Fatalf("effectiveDiscoveryURLForRole(grounding, empty) = %q, want %q", got, config.DefaultGroundingBaseURL)
	}

	// 7. Switching onboarding platform clears unsaved APIKeyDraft to prevent cross-vendor leakage (DeepSeek P1-2).
	onbSwitch := NewOnboardingUIState(
		mygoui.NewSignal(LangZH),
		control.OnboardingState{Step: control.OnboardingStepProviderSetup},
		control.PermissionSnapshot{},
	)
	onbSwitch.SelectedPlatform.Set(config.PlatformMOSS)
	onbSwitch.APIKeyDraft.Set("sk-moss-secret-draft")
	setOnboardingPlatform(onbSwitch, config.PlatformOpenRouter)
	if got := onbSwitch.APIKeyDraft.Peek(); got != "" {
		t.Fatalf("setOnboardingPlatform must clear APIKeyDraft on platform switch, got len=%d", len(got))
	}

	// 8. UI.Language="system" resolves effective UI language for MOSS TTS voice while keeping "system" (DeepSeek P1-1).
	sysCfg := config.DefaultConfig()
	sysCfg.UI.Language = "system"
	patchedSysZH, _, err := buildPlatformPatchForEffectiveLang(sysCfg, LangZH, config.PlatformMOSS, "", "", "", "")
	if err != nil {
		t.Fatalf("buildPlatformPatchForEffectiveLang(system/zh): %v", err)
	}
	if patchedSysZH.Speech.TTSVoice != config.DefaultMOSSTTSVoiceZH {
		t.Fatalf("system+zh MOSS TTSVoice = %q, want %q", patchedSysZH.Speech.TTSVoice, config.DefaultMOSSTTSVoiceZH)
	}
	if patchedSysZH.UI.Language != "system" {
		t.Fatalf("expected UI.Language preference preserved as system, got %q", patchedSysZH.UI.Language)
	}
	patchedSysEN, _, err := buildPlatformPatchForEffectiveLang(sysCfg, LangEN, config.PlatformMOSS, "", "", "", "")
	if err != nil {
		t.Fatalf("buildPlatformPatchForEffectiveLang(system/en): %v", err)
	}
	if patchedSysEN.Speech.TTSVoice != config.DefaultMOSSTTSVoiceEN {
		t.Fatalf("system+en MOSS TTSVoice = %q, want %q", patchedSysEN.Speech.TTSVoice, config.DefaultMOSSTTSVoiceEN)
	}
}
