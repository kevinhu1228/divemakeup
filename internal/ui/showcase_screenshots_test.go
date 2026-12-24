package ui

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
	"github.com/web-casa/divemakeup/internal/skills"
)

// TestExportBilingualShowcaseScreenshots exports symmetric ZH/EN MyGo GPU raster PNGs
// into docs/screenshots/{zh,en}/ when DIVE_EXPORT_SHOWCASE=1 is explicitly set.
func TestExportBilingualShowcaseScreenshots(t *testing.T) {
	if os.Getenv("DIVE_EXPORT_SHOWCASE") != "1" {
		t.Skip("set DIVE_EXPORT_SHOWCASE=1 to regenerate docs/screenshots/{zh,en}")
	}

	root := filepath.Join("..", "..", "docs", "screenshots")
	langs := []struct {
		lang Language
		dir  string
	}{
		{LangZH, "zh"},
		{LangEN, "en"},
	}

	for _, item := range langs {
		outDir := filepath.Join(root, item.dir)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}

		// 1. Control Center (920x640) across key tabs
		langSig := mygoui.NewSignal(item.lang)
		displays := []DisplayChoice{
			{ID: "disp-primary", Label: "Built-in Retina Display", Primary: true, Width: 2560, Height: 1600},
			{ID: "disp-ext", Label: "Studio Display", Primary: false, Width: 5120, Height: 2880},
		}
		cfg := config.DefaultConfig()
		cfg.Provider.Active = config.ProviderQwen
		cfg.Provider.QwenRegion = config.QwenRegionCN
		cfg.Decision.Strategy = config.DecisionStrategyHybrid
		cfg.Decision.Backend = config.DecisionBackendGemini
		cfg.Decision.GeminiModel = config.DefaultDecisionGeminiModel
		cfg.Planner.Enabled = true
		cfg.Planner.Protocol = config.DefaultPlannerProtocol
		cfg.Planner.BaseURL = config.DefaultPlannerBaseURL
		cfg.Planner.Model = config.DefaultPlannerModel
		cfg.UI.Theme = string(ThemeLight)

		st := NewSettingsState(langSig, cfg, true, displays)
		st.ScreenPermStatus.Set("granted")
		st.MicPermStatus.Set("granted")
		st.ShowRestartButton.Set(false)
		sc := config.ShareConfig{
			DefaultShareMode:     domain.SharePinnedDisplay,
			AuthorizedDisplayIDs: []string{"disp-primary"},
			IncludeSecondaryTile: true,
		}
		st.ShareConfig.Set(&sc)

		ttSettings := newVisualTester(t, func() { RenderSettings(st) }, 920, 640)

		// Models -> Primary (主模型)
		st.ActiveTab.Set(TabModels)
		st.ModelsSub.Set(ModelsSubRealtime)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-models.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Models -> Role Routing (进阶分工)
		st.ModelsSub.Set(ModelsSubDecision)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-decision.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Models -> API Keys Vault (服务商密钥)
		st.ModelsSub.Set(ModelsSubKeys)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-grounding.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// General (9 languages + LiveBar recovery + shortcuts)
		st.ActiveTab.Set(TabGeneral)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-general.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Screen & Permissions + Multi-Display cards
		st.ActiveTab.Set(TabScreenPerms)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-permissions.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Privacy & Budget
		st.ActiveTab.Set(TabPrivacyBudget)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-privacy.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// 2. Onboarding Welcome & 3-Sandbox Practice (680x600)
		initOnb := control.DefaultOnboardingState()
		perms := control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}
		onb := NewOnboardingUIState(langSig, initOnb, perms)
		onb.Theme.Set(ThemeLight)
		onb.Step.Set(control.OnboardingStepWelcome)
		ttOnb := newVisualTester(t, func() { RenderOnboarding(onb) }, 680, 600)
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-welcome.png"), rasterizeFrame(t, ttOnb, 680, 600))

		onb.Step.Set(control.OnboardingStepPractice)
		onb.SetCompletedSandboxes([]string{"flyer_annotate", "guide_finder"})
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-practice.png"), rasterizeFrame(t, ttOnb, 680, 600))

		// 3. Native GPU Replay Timeline (640x360)
		repStore := NewReplayStore()
		repTitle := "Deploy Audit Task"
		repSum := "Highlight Save Button [REDACTED]"
		if item.lang == LangZH {
			repTitle = "发布前安全核验任务"
			repSum = "圈选并验证“发布确认”按钮 [已脱敏]"
		}
		repStore.Load("task-v040-1", repTitle, []ReplayStep{
			{
				Seq: 1, ActionID: "a1", ActionKind: "annotate", Summary: repSum,
				Outcome: "verified", Verified: true, LatencyMS: 18.4,
				Annotations: []dsl.AnnotationCommand{
					{Op: dsl.AnnotCircle, ID: "rep-c1", Points: []domain.Point{{X: 220, Y: 140}}, Radius: 44, Color: "#38BDF8"},
				},
			},
			{
				Seq: 2, ActionID: "a2", ActionKind: "click", Summary: "Confirm Deploy",
				Outcome: "verified", Verified: true, LatencyMS: 24.1,
			},
		})
		repState := NewReplayUIState(langSig, repStore)
		repState.Theme.Set(ThemeLight)
		repState.TaskHeader.Set(repTitle + " (task-v040-1)")
		repState.ExclusionVerifier = func() bool { return true }
		repState.OnSuspendSharing = func(string) bool { return true }
		repState.RefreshFromStore()
		ttRep := newVisualTester(t, func() { RenderReplay(repState) }, 640, 360)
		exportShowcasePNG(t, filepath.Join(outDir, "replay-timeline.png"), rasterizeFrame(t, ttRep, 640, 360))
	}
}

func exportShowcasePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

// TestExportAllLangsShowcaseScreenshots exports all 8 concrete UI languages
// (en, zh, zh-tw, ja, de, ko, es, fr) at 2x Retina into DIVEMAKEUP_SHOWCASE_OUT
// when DIVE_EXPORT_ALL_LANGS=1 is explicitly set.
func TestExportAllLangsShowcaseScreenshots(t *testing.T) {
	if os.Getenv("DIVE_EXPORT_ALL_LANGS") != "1" {
		t.Skip("set DIVE_EXPORT_ALL_LANGS=1 to export 8-language 2x Retina showcase assets")
	}
	root := os.Getenv("DIVEMAKEUP_SHOWCASE_OUT")
	if root == "" {
		t.Fatal("DIVEMAKEUP_SHOWCASE_OUT is required")
	}

	type langSpec struct {
		lang       Language
		dir        string
		step1Text  string
		step2Text  string
		repTitle   string
		repSum     string
		heardText  string
		execDone   string
		execActive string
		recent1    string
		recent2    string
	}

	langs := []langSpec{
		{
			LangEN, "en", "1. Authorize primary display", "2. Save scope",
			"Pre-Release Audit", "Circled 'Publish' button [REDACTED]",
			"Check weekend train tickets to Kyoto",
			"Opened Safari browser", "Searching train tickets",
			"Organize desktop screenshots into folder", "Add tomorrow 10 AM meeting note",
		},
		{
			LangZH, "zh", "1. 仅勾选允许观察的主屏幕", "2. 保存权限边界",
			"发布前安全核验", "圈选并验证“发布确认”按钮 [已脱敏]",
			"帮我查周末去杭州的高铁票",
			"打开 12306 网页", "查周末杭州高铁票",
			"整理桌面截图进文件夹", "打开备忘录记明天 10 点开会",
		},
		{
			LangZHTW, "zh-tw", "1. 僅勾選允許觀察的主螢幕", "2. 儲存權限邊界",
			"發佈前安全核驗", "圈選並驗證「發佈確認」按鈕 [已脫敏]",
			"幫我查週末去台中的高鐵票",
			"開啟高鐵訂票網頁", "查週末台中高鐵票",
			"整理桌面截圖進資料夾", "開啟備忘錄記明天 10 點開會",
		},
		{
			LangJA, "ja", "1. 主ディスプレイのみ許可", "2. 範囲を保存",
			"リリース前監査", "「公開確認」ボタンを丸囲み [マスク済]",
			"週末の京都行き新幹線を調べて",
			"Safari を開きました", "週末の新幹線を検索",
			"デスクトップのスクショを整理", "明日10時の会議をメモに追加",
		},
		{
			LangDE, "de", "1. Hauptdisplay freigeben", "2. Auswahl sichern",
			"Release-Prüfung", "Schaltfläche markiert [GESCHWÄRZT]",
			"Prüfe Zugtickets für das Wochenende",
			"Safari wurde geöffnet", "Suche Zugtickets",
			"Desktop-Screenshots in Ordner sortieren", "Meeting morgen 10 Uhr notieren",
		},
		{
			LangKO, "ko", "1. 기본 디스플레이만 허용", "2. 범위 저장",
			"배포 전 감사", "'게시 확인' 버튼 강조 표시 [마스킹됨]",
			"주말 부산행 KTX 기차표 찾아줘",
			"Safari 브라우저 열기 완료", "주말 기차표 조회 중",
			"바탕화면 스크린샷 폴더 정리", "내일 10시 회의 메모 추가",
		},
		{
			LangES, "es", "1. Autorizar pantalla principal", "2. Guardar alcance",
			"Auditoría previa", "Botón 'Publicar' marcado [CENSURADO]",
			"Busca billetes de tren para el fin de semana",
			"Navegador Safari abierto", "Buscando billetes",
			"Organizar capturas del escritorio", "Anotar reunión de mañana a las 10 h",
		},
		{
			LangFR, "fr", "1. Autoriser l'écran principal", "2. Enregistrer",
			"Audit pré-sortie", "Bouton « Publier » entouré [MASQUÉ]",
			"Cherche les trains pour ce week-end",
			"Navigateur Safari ouvert", "Recherche des trains",
			"Ranger les captures du bureau", "Noter la réunion demain à 10 h",
		},
	}

	for _, item := range langs {
		outDir := filepath.Join(root, item.dir)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}

		langSig := mygoui.NewSignal(item.lang)
		displays := []DisplayChoice{
			{ID: "disp-primary", Label: "Built-in Retina Display", Primary: true, Width: 2560, Height: 1600},
			{ID: "disp-ext", Label: "Studio Display", Primary: false, Width: 5120, Height: 2880},
		}
		cfg := config.DefaultConfig()
		cfg.Provider.Active = config.ProviderQwen
		cfg.Provider.QwenRegion = config.QwenRegionCN
		cfg.Decision.Strategy = config.DecisionStrategyHybrid
		cfg.Decision.Backend = config.DecisionBackendGemini
		cfg.Decision.GeminiModel = config.DefaultDecisionGeminiModel
		cfg.Planner.Enabled = true
		cfg.Planner.Protocol = config.DefaultPlannerProtocol
		cfg.Planner.BaseURL = config.DefaultPlannerBaseURL
		cfg.Planner.Model = config.DefaultPlannerModel
		cfg.UI.Theme = string(ThemeLight)

		st := NewSettingsState(langSig, cfg, true, displays)
		st.ExecMode.Set(true)
		st.ExecApprovalTier.Set(config.ApprovalPolicyRelaxedSafe)
		st.OnCheckKey = func(sk config.SecretKey) (bool, error) {
			switch sk {
			case config.SecretKeyQwenAPIKey, config.SecretKeyGeminiAPIKey, config.SecretKeyDeepSeekAPIKey, config.SecretKeyDoubaoAPIKey:
				return true, nil
			default:
				return false, nil
			}
		}
		st.refreshAllKeyStatuses()
		st.LocalLLM.SetSnapshot(LocalLLMSnapshot{
			PackageFlavor:     "thin",
			LauncherConnected: true,
			AcceleratorLabel:  "Apple Metal",
			OllamaReachable:   true,
			OllamaModels:      []string{"qwen3-vl:4b", "gemma4:e4b"},
			LMStudioReachable: true,
			LMStudioModels:    []string{"qwen3-vl-4b-instruct"},
			LemonadeReachable: true,
			LemonadeBaseURL:   "http://127.0.0.1:13305/api/v1",
			LemonadeModels:    []string{"Qwen3-VL-4B-GGUF", "Whisper-Tiny"},
			OMLXReachable:     true,
			OMLXModels:        []string{"mlx-community/Qwen3-VL-4B-4bit"},
		})
		st.LocalLLM.OnDownloadModel = func(_ context.Context, _ string, _ bool) (LocalLLMSnapshot, error) {
			return LocalLLMSnapshot{}, nil
		}
		st.ScreenPermStatus.Set("granted")
		st.MicPermStatus.Set("granted")
		st.ShowRestartButton.Set(false)
		sc := config.ShareConfig{
			DefaultShareMode:     domain.SharePinnedDisplay,
			AuthorizedDisplayIDs: []string{"disp-primary"},
			IncludeSecondaryTile: true,
		}
		st.ShareConfig.Set(&sc)

		ttSettings := newVisualTester(t, func() { RenderSettings(st) }, 920, 640)

		// Default v0.9.0 clean 3-tab AI & Voice view (Light + Dark)
		st.Theme.Set(ThemeLight)
		st.ActiveTab.Set(TabModels)
		st.AdvancedAIExpanded.Set(false)
		st.ModelsSub.Set(ModelsSubRealtime)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-models.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.Theme.Set(ThemeDark)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-models-dark.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Expanded Advanced AI views (Light)
		st.Theme.Set(ThemeLight)
		st.AdvancedAIExpanded.Set(true)
		st.ModelsSub.Set(ModelsSubDecision)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-decision.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ModelsSub.Set(ModelsSubLocalEngine)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-local-engine.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ModelsSub.Set(ModelsSubKeys)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-grounding.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ModelsSub.Set(DetailPaneCLIBridge)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-cli-bridge.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Safety & Permissions + Privacy + General
		st.ActiveTab.Set(TabScreenPerms)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-permissions.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ActiveTab.Set(TabPrivacyBudget)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-privacy.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ActiveTab.Set(TabGeneral)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-general.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Standalone Desktop Skills & Practice showcase (920x640)
		skillsReg, err := skills.NewRegistry(skills.RegistryOptions{IncludeBuiltin: true})
		if err != nil {
			t.Fatalf("NewRegistry: %v", err)
		}
		skillsSt := NewSkillsPanelState(langSig, skillsReg)
		ttSkills := newVisualTester(t, func() {
			applyGlacierTheme(mygoui.Current(), ThemeLight, false)
			RenderSkillsPanel(skillsSt)
		}, 920, 640)
		exportShowcasePNG(t, filepath.Join(outDir, "skills-practice.png"), rasterizeFrame(t, ttSkills, 920, 640))

		// Onboarding 3-Step Horizontal Route: Welcome, Connect AI, Try One (680x600)
		initOnb := control.DefaultOnboardingState()
		perms := control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}
		onb := NewOnboardingUIState(langSig, initOnb, perms)
		onb.Theme.Set(ThemeLight)
		onb.Step.Set(control.OnboardingStepWelcome)
		ttOnb := newVisualTester(t, func() { RenderOnboarding(onb) }, 680, 600)
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-welcome.png"), rasterizeFrame(t, ttOnb, 680, 600))

		onb.Step.Set(control.OnboardingStepProviderSetup)
		onb.ChooseAISubview.Set("")
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-models.png"), rasterizeFrame(t, ttOnb, 680, 600))

		onb.Step.Set(control.OnboardingStepPractice)
		onb.SetCompletedSandboxes([]string{"flyer_annotate", "guide_finder"})
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-practice.png"), rasterizeFrame(t, ttOnb, 680, 600))

		// Replay Timeline (640x360)
		repStore := NewReplayStore()
		repStore.Load("task-v090-1", item.repTitle, []ReplayStep{
			{
				Seq: 1, ActionID: "a1", ActionKind: "annotate", Summary: item.repSum,
				Outcome: "verified", Verified: true, LatencyMS: 16.2,
				Annotations: []dsl.AnnotationCommand{
					{Op: dsl.AnnotCircle, ID: "rep-c1", Points: []domain.Point{{X: 220, Y: 140}}, Radius: 44, Color: "#1B5CFF"},
				},
			},
			{
				Seq: 2, ActionID: "a2", ActionKind: "approve", Summary: item.step2Text,
				Outcome: "verified", Verified: true, LatencyMS: 21.8,
			},
		})
		repState := NewReplayUIState(langSig, repStore)
		repState.Theme.Set(ThemeLight)
		repState.TaskHeader.Set(item.repTitle + " (v0.9.0)")
		repState.ExclusionVerifier = func() bool { return true }
		repState.OnSuspendSharing = func(string) bool { return true }
		repState.RefreshFromStore()
		ttRep := newVisualTester(t, func() { RenderReplay(repState) }, 640, 360)
		exportShowcasePNG(t, filepath.Join(outDir, "replay-timeline.png"), rasterizeFrame(t, ttRep, 640, 360))

		// v0.9.0 Compact Floating Island (3 states) + Expanded Unified Task Panel (Light & Dark)
		for _, tc := range []struct {
			suffix string
			mode   ThemeMode
		}{
			{"", ThemeLight},
			{"-dark", ThemeDark},
		} {
			lb := NewCompactLiveBarState(item.lang, 1)
			lb.Theme.Set(tc.mode)
			lb.LauncherConnected.Set(true)
			lb.ExecMode.Set(true)
			lb.ApprovalTier.Set(string(config.ApprovalPolicyRelaxedSafe))
			ttLB := newVisualTester(t, func() { RenderLiveBar(lb) }, 348, 64)
			exportShowcasePNG(t, filepath.Join(outDir, "island-idle"+tc.suffix+".png"), rasterizeFrame(t, ttLB, 348, 64))

			lb.Listening.Set(true)
			lb.SetHeard("p1", item.heardText)
			lb.MicRMS.Set(0.72)
			exportShowcasePNG(t, filepath.Join(outDir, "island-listening"+tc.suffix+".png"), rasterizeFrame(t, ttLB, 348, 64))

			lb.Listening.Set(false)
			lb.ExecTaskActive.Set(true)
			lb.ExecStepNumber.Set(2)
			lb.ExecTaskStage.Set(item.execActive)
			exportShowcasePNG(t, filepath.Join(outDir, "island-executing"+tc.suffix+".png"), rasterizeFrame(t, ttLB, 348, 64))

			qi := NewQuickInputState(item.lang)
			qi.Theme.Set(tc.mode)
			qi.LauncherConnected.Set(true)
			qi.ExecMode.Set(true)
			qi.ApprovalTier.Set(string(config.ApprovalPolicyRelaxedSafe))
			qi.ShowTaskPanelFooter.Set(true)
			qi.SetExecProgress(true, 2, []string{item.execDone}, item.execActive)
			qi.AddRecentTask(item.recent2, "13:45", false)
			qi.AddRecentTask(item.recent1, "14:12", true)
			qi.OnStop = func() {}
			qi.OnUndoLastTask = func() {}
			qi.OnReplayTask = func(string) {}
			qw, qh := qi.DesiredSizePeek()
			ttQI := newVisualTester(t, func() { RenderQuickInput(qi) }, float32(qw), float32(qh))
			exportShowcasePNG(t, filepath.Join(outDir, "task-panel"+tc.suffix+".png"), rasterizeFrame(t, ttQI, qw, qh))
		}

		// Transparent Whiteboard DSL v2 Overlay layer
		ovStore := NewOverlayStore(1, false)
		ovStore.SetSharingActive(true)
		guideBatch := []dsl.AnnotationCommand{
			{Op: dsl.AnnotRect, ID: "g-rect", Points: []domain.Point{{X: 336, Y: 362}, {X: 576, Y: 526}}, Color: "#1B5CFF"},
			{Op: dsl.AnnotCircle, ID: "g-circle", Points: []domain.Point{{X: 540, Y: 404}}, Radius: 28, Color: "#F59E0B"},
			{Op: dsl.AnnotLine, ID: "g-arrow", Points: []domain.Point{{X: 578, Y: 492}, {X: 742, Y: 586}}, Color: "#1B5CFF"},
			{Op: dsl.AnnotPlatter, ID: "g-platter", Points: []domain.Point{{X: 642, Y: 432}}, Text: item.step1Text, Color: "#1B5CFF"},
			{Op: dsl.AnnotLabel, ID: "g-label", Points: []domain.Point{{X: 704, Y: 540}}, Text: item.step2Text, Color: "#141821"},
		}
		if err := ovStore.ApplyBatch(1, guideBatch); err != nil {
			t.Fatalf("overlay batch %s: %v", item.dir, err)
		}
		exportShowcasePNG(t, filepath.Join(outDir, "overlay-tutor-layer.png"), renderOverlayTransparentRGBA(t, ovStore, 920, 640))
	}
}
