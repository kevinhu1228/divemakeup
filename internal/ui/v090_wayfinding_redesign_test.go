package ui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
)

func TestV090_All8LocalesDictionaryCompleteAndNoEnglishLeaks(t *testing.T) {
	allLocales := []Language{LangZH, LangZHTW, LangEN, LangJA, LangKO, LangDE, LangES, LangFR}
	enDict := v090Strings[LangEN]
	if len(enDict) == 0 {
		t.Fatal("v090Strings[LangEN] must not be empty")
	}
	for _, lang := range allLocales {
		dict, ok := v090Strings[lang]
		if !ok {
			t.Fatalf("missing v090Strings table for locale %s", lang)
		}
		for key, enVal := range enDict {
			val := strings.TrimSpace(dict[key])
			if val == "" {
				t.Errorf("locale=%s key=%q is empty", lang, key)
				continue
			}
			if lang != LangEN && len(strings.Fields(enVal)) >= 2 && val == enVal {
				t.Errorf("locale=%s key=%q leaked raw English %q", lang, key, val)
			}
			if key == "island_step_fmt" {
				formatted := fmt.Sprintf(val, 2)
				if !strings.Contains(formatted, "2") {
					t.Errorf("locale=%s island_step_fmt %q did not interpolate step number", lang, val)
				}
			}
		}
	}
}

func TestV090_CompactIslandWayfindingStates(t *testing.T) {
	mygoui.TakeTurn(t)
	lb := NewCompactLiveBarState(LangZH, 1)
	lb.LauncherConnected.Set(true)
	lb.ExecMode.Set(true)
	lb.Theme.Set(ThemeDark)

	tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, liveBarCompactExecWidth, liveBarCompactHeight)
	defer tt.Close()
	tt.Frame()

	// 1. Idle state: calm prompt + OrbIdle (even when ExecMode is enabled).
	if got := lb.currentOrbState(); got != OrbIdle {
		t.Fatalf("idle ExecMode must stay calm OrbIdle, got %v", got)
	}
	if !tt.HasText(v090Label(LangZH, "island_idle_prompt")) {
		t.Fatalf("expected calm Wayfinding idle prompt, texts=%v", tt.Texts())
	}

	// 2. Listening state: live heard transcript visible.
	lb.Listening.Set(true)
	lb.SetHeard("t1", "帮我打开计算器")
	lb.MicRMS.Set(0.75)
	tt.Frame()
	if !tt.HasText("帮我打开计算器") {
		t.Fatalf("expected live heard transcript in listening state, texts=%v", tt.Texts())
	}

	// 3. Executing state: yellow wayfinding sign band with live step numeral and Stop action.
	lb.Listening.Set(false)
	lb.ExecTaskActive.Set(true)
	lb.ExecStepNumber.Set(3)
	lb.ExecTaskStage.Set("正在点击搜索框")
	tt.Frame()
	if got := lb.currentOrbState(); got != OrbExec {
		t.Fatalf("active execution must show OrbExec, got %v", got)
	}
	wantStep := fmt.Sprintf(v090Label(LangZH, "island_step_fmt"), 3)
	if !tt.HasText(wantStep) || !tt.HasText("正在点击搜索框") {
		t.Fatalf("expected executing step badge %q and stage, texts=%v", wantStep, tt.Texts())
	}
}

func TestV090_UnifiedTaskPanelHonestStepsAndRecentTasks(t *testing.T) {
	mygoui.TakeTurn(t)
	qi := NewQuickInputState(LangZH)
	qi.Theme.Set(ThemeDark)
	qi.LauncherConnected.Set(true)
	qi.ExecMode.Set(true)
	qi.ShowTaskPanelFooter.Set(true)
	qi.SetExecProgress(true, 2, []string{"打开 Safari 浏览器"}, "在地址栏输入 google.com")
	qi.AddRecentTask("整理下载文件夹", "13:50", false)
	qi.AddRecentTask("打开计算器", "14:20", true)

	var replayed string
	var undone bool
	var voiceToggled bool
	qi.OnReplayTask = func(p string) { replayed = p }
	qi.OnUndoLastTask = func() { undone = true }
	qi.OnToggleVoice = func() { voiceToggled = true }

	w, h := qi.DesiredSizePeek()
	if w < islandSheetTaskPanelWidth {
		t.Fatalf("expanded Task Panel width=%d, want >= %d", w, islandSheetTaskPanelWidth)
	}
	tt := mygoui.NewTester(func() { RenderQuickInput(qi) }, float32(w), float32(h))
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{
		v090Label(LangZH, "tp_in_progress"),
		fmt.Sprintf(v090Label(LangZH, "island_step_fmt"), 2),
		"打开 Safari 浏览器",
		"在地址栏输入 google.com",
		v090Label(LangZH, "tp_recent_tasks"),
		"打开计算器",
		v090Label(LangZH, "tp_all_settings"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("Task Panel missing %q, texts=%v", want, tt.Texts())
		}
	}
	if allBtn, ok := tt.Find(v090Label(LangZH, "tp_all_settings")); !ok {
		t.Fatal("missing bottom All Settings button")
	} else if allBtn.Y+allBtn.H > float32(h)+1 {
		t.Fatalf("Task Panel bottom button clipped: bottom=%.1f > desiredH=%d", allBtn.Y+allBtn.H, h)
	}

	if err := tt.Click(v090Label(LangZH, "tp_replay") + " · 打开计算器"); err != nil {
		t.Fatalf("click Replay on recent task: %v", err)
	}
	if replayed != "打开计算器" {
		t.Fatalf("OnReplayTask got %q, want %q", replayed, "打开计算器")
	}
	if err := tt.Click(v090Label(LangZH, "tp_undo") + " · 打开计算器"); err != nil {
		t.Fatalf("click Undo on recent task: %v", err)
	}
	if !undone {
		t.Fatal("expected OnUndoLastTask callback")
	}
	if err := tt.Click(v090Label(LangZH, "tp_voice_on")); err != nil {
		t.Fatalf("click Voice toggle in Task Panel footer: %v", err)
	}
	if !voiceToggled {
		t.Fatal("expected OnToggleVoice callback")
	}

	// Switching off ExecMode hides the Undo button so non-exec users never see a dead control.
	qi.ExecMode.Set(false)
	tt.Frame()
	if _, ok := tt.Find(v090Label(LangZH, "tp_undo") + " · 打开计算器"); ok {
		t.Fatal("Undo button must stay hidden when ExecMode is disabled")
	}
}

func TestV090_ControlCenterSidebarFitsLongLocales(t *testing.T) {
	mygoui.TakeTurn(t)
	for _, lang := range []Language{LangEN, LangDE, LangES, LangFR} {
		cfg := config.DefaultConfig()
		cfg.Provider.Active = config.ProviderOpenAI
		st := NewSettingsState(mygoui.NewSignal(lang), cfg, true, nil)
		tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
		tt.Frame()
		for _, key := range []string{"cc_tab_ai_voice", "cc_tab_safety_perms", "cc_tab_general"} {
			lbl := v090Label(lang, key)
			rect, ok := tt.Find(lbl)
			if !ok {
				t.Fatalf("locale=%s missing sidebar tab %q", lang, lbl)
			}
			if rect.X+rect.W > 214 {
				t.Fatalf("locale=%s sidebar tab %q overflowed 214px sidebar: right=%.1f", lang, lbl, rect.X+rect.W)
			}
		}
		tt.Close()
	}
}

func TestV090_OnboardingPlatformSwitchInvalidatesProviderReady(t *testing.T) {
	mygoui.TakeTurn(t)
	st := NewOnboardingUIState(
		mygoui.NewSignal(LangEN),
		control.OnboardingState{Step: control.OnboardingStepProviderSetup},
		control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"},
	)
	st.SelectedPlatform.Set(config.PlatformOpenAI)
	st.ProviderReady.Set(true)
	st.ProbeStatusText.Set("Connected")

	setOnboardingPlatform(st, config.PlatformGemini)
	if st.ProviderReady.Peek() {
		t.Fatal("switching platform must reset ProviderReady to false until newly verified")
	}
	if st.ProbeStatusText.Peek() != "" {
		t.Fatalf("switching platform must clear stale ProbeStatusText, got %q", st.ProbeStatusText.Peek())
	}
}

func TestV090_WCAGContrastOnNordicCeramicAccentAndRoutePill(t *testing.T) {
	dark := GlacierDarkTheme()
	if ratio := wcagContrastRatio(dark.AccentHover, dark.AccentText); ratio < 4.5 {
		t.Fatalf("Dark AccentHover vs AccentText contrast=%.2f, want >= 4.5", ratio)
	}
	_, darkAccentInk, ok := tokAccentInk.Pair()
	if !ok {
		t.Fatal("tokAccentInk must define light and dark colors")
	}
	if ratio := wcagContrastRatio(dark.Surface, darkAccentInk); ratio < 4.5 {
		t.Fatalf("Dark Surface vs tokAccentInk contrast=%.2f, want >= 4.5", ratio)
	}
	lightSig, darkSig, ok := tokSignal.Pair()
	if !ok {
		t.Fatal("tokSignal must define light and dark colors")
	}
	if ratio := wcagContrastRatio(tokSignalInk, lightSig); ratio < 4.5 {
		t.Fatalf("Light route step numeral white-bg vs tokSignal contrast=%.2f, want >= 4.5", ratio)
	}
	if ratio := wcagContrastRatio(tokSignalInk, darkSig); ratio < 4.5 {
		t.Fatalf("Dark route step numeral white-bg vs tokSignal contrast=%.2f, want >= 4.5", ratio)
	}
	if ratio := wcagContrastRatio(gradPrimaryPill.From, tokOnPrimary); ratio < 4.5 {
		t.Fatalf("gradPrimaryPill.From vs tokOnPrimary contrast=%.2f, want >= 4.5", ratio)
	}
}

func TestV090_ControlCenterThreeTabsAndCollapsibleAdvancedAI(t *testing.T) {
	mygoui.TakeTurn(t)
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderQwen
	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, true, nil)
	st.Theme.Set(ThemeDark)

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()
	tt.Frame()

	// Exactly 3 consolidated sidebar tabs visible; everyday-user active platform card + collapsed advanced bar shown first.
	for _, want := range []string{
		v090Label(LangZH, "cc_tab_ai_voice"),
		v090Label(LangZH, "cc_tab_safety_perms"),
		v090Label(LangZH, "cc_tab_general"),
		v090Label(LangZH, "cc_active_using"),
		v090Label(LangZH, "cc_active_connected"),
		v090Label(LangZH, "cc_active_change"),
		v090Label(LangZH, "cc_adv_ai_title"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("Control Center default view missing %q, texts=%v", want, tt.Texts())
		}
	}

	// Clicking "更换" expands the full advanced multi-role model controls immediately.
	if err := tt.Click(v090Label(LangZH, "cc_active_change")); err != nil {
		t.Fatalf("click Change button: %v", err)
	}
	tt.Frame()
	if !st.AdvancedAIExpanded.Get() || !tt.HasText(v090Label(LangZH, "cc_adv_ai_hide")) {
		t.Fatalf("expected advanced AI panel expanded after clicking Change, texts=%v", tt.Texts())
	}

	// Switch to Safety & Permissions and General tabs cleanly.
	if err := tt.Click(v090Label(LangZH, "cc_tab_safety_perms")); err != nil {
		t.Fatalf("click Safety & Permissions tab: %v", err)
	}
	tt.Frame()
	if st.ActiveTab.Get() != TabScreenPerms {
		t.Fatalf("expected TabScreenPerms, got %v", st.ActiveTab.Get())
	}
	if err := tt.Click(v090Label(LangZH, "cc_tab_general")); err != nil {
		t.Fatalf("click General tab: %v", err)
	}
	tt.Frame()
	if st.ActiveTab.Get() != TabGeneral {
		t.Fatalf("expected TabGeneral, got %v", st.ActiveTab.Get())
	}
}

func TestV090_OnboardingThreeStepRouteAndQuickTryChip(t *testing.T) {
	mygoui.TakeTurn(t)
	st := NewOnboardingUIState(
		mygoui.NewSignal(LangZH),
		control.OnboardingState{Step: control.OnboardingStepPractice},
		control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"},
	)
	var triedPrompt string
	st.OnTryPrompt = func(p string) { triedPrompt = p }

	tt := mygoui.NewTester(func() { RenderOnboarding(st) }, 680, 600)
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{
		v090Label(LangZH, "onb_route_2"),
		v090Label(LangZH, "onb_route_1"),
		v090Label(LangZH, "onb_route_3"),
		v090Label(LangZH, "onb_try_heading"),
		v090Label(LangZH, "onb_try_chip_1"),
		v090Label(LangZH, "onb_try_chip_2"),
		v090Label(LangZH, "onb_try_chip_3"),
		v090Label(LangZH, "onb_try_chip_4"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("Onboarding Step 3 missing %q, texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click(v090Label(LangZH, "onb_try_chip_2")); err != nil {
		t.Fatalf("click relatable quick-try chip: %v", err)
	}
	if triedPrompt != v090Label(LangZH, "onb_try_chip_2") {
		t.Fatalf("expected OnTryPrompt %q, got %q", v090Label(LangZH, "onb_try_chip_2"), triedPrompt)
	}
}

// TestV090_ExportWayfindingPreviewRenders dumps real MyGo-rendered PNGs for every redesigned
// surface in both Dark and Light themes when DIVECYOU_V090_PREVIEW_DIR is set.
func TestV090_ExportWayfindingPreviewRenders(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("DIVECYOU_V090_PREVIEW_DIR"))
	if outDir == "" {
		t.Skip("set DIVECYOU_V090_PREVIEW_DIR to export real UI preview PNGs")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	save := func(name string, img image.Image) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	for _, tc := range []struct {
		suffix string
		mode   ThemeMode
	}{
		{"dark", ThemeDark},
		{"light", ThemeLight},
	} {
		// 1. Compact Floating Island: Idle, Listening (yellow acoustic wave), Executing (yellow sign band)
		{
			lb := NewCompactLiveBarState(LangZH, 1)
			lb.Theme.Set(tc.mode)
			lb.LauncherConnected.Set(true)
			lb.ExecMode.Set(true)
			lb.ApprovalTier.Set(string(config.ApprovalPolicyRelaxedSafe))
			tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, 348, 64)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			save("island_idle_"+tc.suffix+".png", tt.Image())

			lb.Listening.Set(true)
			lb.SetHeard("p1", "帮我查周末去杭州的高铁票")
			lb.MicRMS.Set(0.72)
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
			save("island_listening_"+tc.suffix+".png", tt.Image())

			lb.Listening.Set(false)
			lb.ExecTaskActive.Set(true)
			lb.ExecStepNumber.Set(2)
			lb.ExecTaskStage.Set("正在查周末杭州高铁票")
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
			save("island_executing_"+tc.suffix+".png", tt.Image())
			tt.Close()
		}

		// 2. Expanded Unified Task Panel (honest live step route + relatable recent tasks + compact bottom bar)
		{
			qi := NewQuickInputState(LangZH)
			qi.Theme.Set(tc.mode)
			qi.LauncherConnected.Set(true)
			qi.ExecMode.Set(true)
			qi.ApprovalTier.Set(string(config.ApprovalPolicyRelaxedSafe))
			qi.ShowTaskPanelFooter.Set(true)
			qi.SetExecProgress(true, 2, []string{"打开 12306 网页"}, "查询周末去杭州的高铁票")
			qi.AddRecentTask("整理桌面截图进文件夹", "14:12", true)
			qi.AddRecentTask("打开备忘录记明天 10 点开会", "13:45", false)
			qi.OnStop = func() {}
			qi.OnUndoLastTask = func() {}
			qi.OnReplayTask = func(string) {}
			w, h := qi.DesiredSizePeek()
			tt := mygoui.NewTester(func() { RenderQuickInput(qi) }, float32(w), float32(h))
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			save("task_panel_"+tc.suffix+".png", tt.Image())
			tt.Close()
		}

		// 3. Consolidated 3-Tab Control Center (AI & Voice clean summary + Safety & Permissions + General)
		{
			cfg := config.DefaultConfig()
			cfg.Provider.Active = config.ProviderQwen
			cfg.UI.Theme = string(tc.mode)
			displays := []DisplayChoice{
				{ID: "disp-1", Label: "Built-in Retina (2560x1600)", Primary: true, Width: 2560, Height: 1600},
				{ID: "disp-2", Label: "Studio Display (3840x2160)", Primary: false, Width: 3840, Height: 2160},
			}
			st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, true, displays)
			st.Theme.Set(tc.mode)
			st.ExecMode.Set(true)
			st.ScreenPermStatus.Set("granted")
			st.MicPermStatus.Set("granted")
			tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 620)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			save("cc_ai_voice_"+tc.suffix+".png", tt.Image())

			st.ActiveTab.Set(TabScreenPerms)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			save("cc_safety_perms_"+tc.suffix+".png", tt.Image())

			st.ActiveTab.Set(TabGeneral)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			save("cc_general_"+tc.suffix+".png", tt.Image())
			tt.Close()
		}

		// 4. 3-Step Horizontal Onboarding (Welcome + Permissions + Step 3 "试一句")
		{
			onb := NewOnboardingUIState(
				mygoui.NewSignal(LangZH),
				control.OnboardingState{Step: control.OnboardingStepWelcome},
				control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"},
			)
			onb.Theme.Set(tc.mode)
			tt := mygoui.NewTester(func() { RenderOnboarding(onb) }, 680, 600)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			save("onb_welcome_"+tc.suffix+".png", tt.Image())

			onb.Step.Set(control.OnboardingStepProviderSetup)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			save("onb_connect_ai_"+tc.suffix+".png", tt.Image())

			onb.Step.Set(control.OnboardingStepPractice)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			save("onb_try_one_"+tc.suffix+".png", tt.Image())
			tt.Close()
		}
	}
}
