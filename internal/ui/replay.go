package ui

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/dsl"
)

// ReplayStep represents a single sanitized historical task step for native GPU Replay scrubbing.
// By design, internal/ui never imports internal/store or internal/broker (ADR-0002 M1 allowlist).
type ReplayStep struct {
	Seq         int
	ActionID    string
	ActionKind  string
	Summary     string
	Outcome     string
	Verified    bool
	LatencyMS   float64
	Annotations []dsl.AnnotationCommand
}

// ReplayStore is a pure lock-protected Go timeline backing the native Replay window.
type ReplayStore struct {
	mu     sync.RWMutex
	taskID string
	title  string
	steps  []ReplayStep
	index  int
}

// NewReplayStore creates an empty ReplayStore.
func NewReplayStore() *ReplayStore {
	return &ReplayStore{}
}

// Load replaces the active replay timeline and resets the playhead to step 0.
func (r *ReplayStore) Load(taskID, title string, steps []ReplayStep) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.taskID = taskID
	r.title = title
	r.steps = make([]ReplayStep, len(steps))
	for i, st := range steps {
		st.Annotations = slices.Clone(st.Annotations)
		r.steps[i] = st
	}
	r.index = 0
}

// Count returns the total number of loaded replay steps.
func (r *ReplayStore) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.steps)
}

// Current returns the currently selected step (if any), its 0-based index, and total step count.
func (r *ReplayStore) Current() (ReplayStep, int, int, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.steps) == 0 || r.index < 0 || r.index >= len(r.steps) {
		return ReplayStep{}, 0, len(r.steps), false
	}
	st := r.steps[r.index]
	st.Annotations = slices.Clone(st.Annotations)
	return st, r.index, len(r.steps), true
}

// Next advances the playhead by one step (clamped at len-1).
func (r *ReplayStore) Next() (ReplayStep, int, int, bool) {
	r.mu.Lock()
	if len(r.steps) > 0 && r.index < len(r.steps)-1 {
		r.index++
	}
	r.mu.Unlock()
	return r.Current()
}

// Prev moves the playhead back by one step (clamped at 0).
func (r *ReplayStore) Prev() (ReplayStep, int, int, bool) {
	r.mu.Lock()
	if r.index > 0 {
		r.index--
	}
	r.mu.Unlock()
	return r.Current()
}

// Seek moves the playhead to a 0-based index (ignored when out of range).
func (r *ReplayStore) Seek(i int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= 0 && i < len(r.steps) {
		r.index = i
	}
}

// Steps returns a copy of the loaded timeline for the step list.
func (r *ReplayStore) Steps() []ReplayStep {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.steps)
}

// Reset jumps back to step 0.
func (r *ReplayStore) Reset() (ReplayStep, int, int, bool) {
	r.mu.Lock()
	r.index = 0
	r.mu.Unlock()
	return r.Current()
}

// ReplayViewStatus is what the Replay timeline is currently able to show.
type ReplayViewStatus int

const (
	// ReplayEmpty: no steps recorded (illustrated empty state, no step navigation).
	ReplayEmpty ReplayViewStatus = iota
	// ReplayPopulated: at least one step is shown and navigable.
	ReplayPopulated
	// ReplayHidden: capture exclusion is unverified, so content stays hidden fail-closed.
	ReplayHidden
)

// ReplayUIState holds reactive MyGo Signals for the 100% Native GPU Replay timeline window.
// All Signal writes MUST occur on the Replay window UI thread via ui.Context.Post (AGENTS.md §3.4).
type ReplayUIState struct {
	Lang            *ui.Signal[Language]
	Theme           *ui.Signal[ThemeMode]
	ReduceMotion    *ui.Signal[bool]
	Status          *ui.Signal[ReplayViewStatus]
	TaskHeader      *ui.Signal[string]
	StepCounter     *ui.Signal[string]
	StepDetail      *ui.Signal[string]
	ExclusionBanner *ui.Signal[string]

	Store                *ReplayStore
	IsSharingActive      func() bool // Optional: when explicitly false, live capture is inactive so Replay doesn't emit spurious pause banners.
	ExclusionVerifier    func() bool
	OnSuspendSharing     func(reason string) bool // Returns true ONLY when screen sharing is confirmed suspended.
	OnProjectAnnotations func(cmds []dsl.AnnotationCommand)
	OnClearOverlay       func()
	OnClose              func()
	OnContext            func(ctx *ui.Context)
}

// NewReplayUIState initializes reactive signals for the Native GPU Replay timeline.
func NewReplayUIState(langSig *ui.Signal[Language], store *ReplayStore) *ReplayUIState {
	if langSig == nil {
		langSig = ui.NewSignal(LangZH)
	}
	if store == nil {
		store = NewReplayStore()
	}
	c := copyFor(langSig.Get())
	return &ReplayUIState{
		Lang:            langSig,
		Theme:           ui.NewSignal(ThemeLight),
		ReduceMotion:    ui.NewSignal(false),
		Status:          ui.NewSignal(ReplayEmpty),
		TaskHeader:      ui.NewSignal(""), // empty = localized default title at render time
		StepCounter:     ui.NewSignal("0 / 0"),
		StepDetail:      ui.NewSignal(c.ReplayNoSteps),
		ExclusionBanner: ui.NewSignal(""),
		Store:           store,
	}
}

// EnforceCaptureExclusion verifies capture-side self-exclusion before revealing Replay content
// (AGENTS.md §2.4: NEVER rely solely on SetContentProtection(true) on macOS).
// Returns true ONLY when live sharing is inactive, capture exclusion is verified, OR
// OnSuspendSharing explicitly confirms screen sharing has been suspended fail-closed.
func (st *ReplayUIState) EnforceCaptureExclusion() bool {
	if st.IsSharingActive != nil && !st.IsSharingActive() {
		st.ExclusionBanner.Set("")
		return true
	}
	if st.ExclusionVerifier != nil && st.ExclusionVerifier() {
		st.ExclusionBanner.Set("")
		return true
	}
	const reason = "replay capture-side exclusion unverified; screen sharing suspended fail-closed"
	st.ExclusionBanner.Set(copyFor(st.Lang.Get()).ReplayExclusionWarn)
	if st.OnSuspendSharing != nil && st.OnSuspendSharing(reason) {
		return true
	}
	// Suspension NOT confirmed: content stays hidden fail-closed and we must not claim sharing paused.
	st.ExclusionBanner.Set("")
	return false
}

// RefreshFromStore updates UI signals on the Replay UI thread and projects the current step's
// read-only annotations onto the OverlayManager ONLY when capture exclusion or sharing suspension
// is confirmed (fail-closed). Returns true ONLY when Replay is safe to display.
func (st *ReplayUIState) RefreshFromStore() bool {
	c := copyFor(st.Lang.Get())
	if !st.EnforceCaptureExclusion() {
		st.setStatus(ReplayHidden)
		// Preserve st.TaskHeader untouched so recovery restores the real task title; RenderReplay
		// substitutes localized ReplayHiddenTitle whenever Status == ReplayHidden.
		st.StepCounter.Set("0 / 0")
		st.StepDetail.Set(c.ReplayHiddenDetail)
		if st.OnClearOverlay != nil {
			st.OnClearOverlay()
		}
		return false
	}
	step, idx, total, ok := st.Store.Current()
	if !ok {
		st.setStatus(ReplayEmpty)
		st.StepCounter.Set("0 / 0")
		st.StepDetail.Set(c.ReplayNoSteps)
		if st.OnClearOverlay != nil {
			st.OnClearOverlay()
		}
		return true
	}
	st.setStatus(ReplayPopulated)
	st.StepCounter.Set(fmt.Sprintf("%d / %d", idx+1, total))
	st.StepDetail.Set(formatReplayStepDetail(st.Lang.Get(), c, step))
	if st.OnProjectAnnotations != nil {
		st.OnProjectAnnotations(step.Annotations)
	}
	return true
}

// ReplayWindowOptions builds options for the 100% Native GPU Replay timeline window (zero WebView).
// Caller configures window protection via applyNormalWindowProtection alongside capture-side exclusion.
func ReplayWindowOptions(state *ReplayUIState) mygo.WindowOptions {
	title := copyFor(state.Lang.Get()).ReplayTitle
	return mygo.WindowOptions{
		Title:       title,
		Width:       640,
		Height:      360,
		Hidden:      true,
		AlwaysOnTop: true,
		Content:     ui.View(func() { RenderReplay(state) }),
	}
}

// NewReplayWindow creates the Native GPU Replay window and applies window icon;
// caller applies content protection policy via applyNormalWindowProtection.
func NewReplayWindow(state *ReplayUIState) *mygo.Window {
	win := mygo.NewWindow(ReplayWindowOptions(state))
	applyWindowAppIcon(win)
	return win
}

var (
	replayShell = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(s.Pad(22, 24)),
		s.Gap(16),
		s.Background(tokCanvas),
	)
	replayRow = s.Of(
		s.Width(s.Fill),
		s.Gap(8),
		s.Align(s.Center),
	)
)

// RenderReplay renders the 100% Native MyGo Signals Glacier Ceramic Replay timeline panel.
func RenderReplay(state *ReplayUIState) {
	ctx := ui.Current()
	mode := ThemeLight
	if state.Theme != nil {
		mode = state.Theme.Peek()
	}
	applyGlacierTheme(ctx, mode, false)
	if state.Theme != nil {
		ui.Watch(func() ThemeMode { return state.Theme.Get() }, func(next, _ ThemeMode) {
			applyGlacierTheme(ctx, next, false)
		})
	}
	if state.OnContext != nil {
		state.OnContext(ctx)
	}
	bindReduceMotion(ctx, state.ReduceMotion)
	ui.Watch(state.Lang.Get, func(_, _ Language) { state.relocalize() })

	ui.Column().Style(replayShell).Children(func() {
		// Header Row
		ui.Row().Style(replayRow).Children(func() {
			renderIconTile(iconPlay, tokAccentSoft, tokAccent)
			ui.Text(func() string {
				if state.Status != nil && state.Status.Get() == ReplayHidden {
					return copyFor(state.Lang.Get()).ReplayHiddenTitle
				}
				if h := strings.TrimSpace(state.TaskHeader.Get()); h != "" {
					return h
				}
				return copyFor(state.Lang.Get()).ReplayTitle
			}).Style(stylePageTitle, s.Grow(1))
			renderStatusPill(func() string { return state.StepCounter.Get() }, func() statusTone { return toneAccent })
		})

		ui.Show(state.hasSteps, func() {
			ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(14), s.Align(s.Stretch)).Children(func() {
				ui.Dynamic(func() { state.renderTimeline() })
			})
		})
		ui.Show(func() bool { return !state.hasSteps() || strings.TrimSpace(state.ExclusionBanner.Get()) != "" }, func() {
			// Step detail card; an illustrated empty state when nothing has been recorded yet.
			ui.Column().Style(styleCard, s.Justify(s.Center), s.Grow(func() float32 {
				if state.hasSteps() {
					return 0
				}
				return 1
			})).Children(func() {
				ui.Dynamic(func() {
					if state.isEmpty() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center), motionPageEnter).Children(func() {
							renderArt(artEmptyReplay, 156, 130)
							ui.Text(copyFor(state.Lang.Get()).ReplayNoSteps).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary), s.TextAlign(s.Center))
						})
						return
					}
					if state.hasSteps() {
						return
					}
					detail := state.StepDetail.Get()
					if state.Status != nil && state.Status.Get() == ReplayHidden {
						detail = copyFor(state.Lang.Get()).ReplayHiddenDetail
					}
					ui.Text(detail).Style(s.FontSize(15), s.LineHeight(1.5), s.TextColor(tokInkPrimary))
				})
				ui.Dynamic(func() {
					if strings.TrimSpace(state.ExclusionBanner.Get()) != "" {
						// Localized at render time so a language switch never leaves a stale warning.
						warn := copyFor(state.Lang.Get()).ReplayExclusionWarn
						if !state.hasSteps() {
							renderGlacierDivider()
						}
						ui.Text(warn).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(tokStatusWarnFg))
					}
				})
			})
		})

		// Clean Playback Controls Row
		ui.Row().Style(replayRow).Children(func() {
			ui.Show(state.hasSteps, func() {
				state.renderStepNav()
			})
			ui.Spacer()
			ui.Row().Style(styleGhostPillBtn).Label(func() string { return copyFor(state.Lang.Get()).ReplayClose }).OnClick(func() {
				if state.OnClearOverlay != nil {
					state.OnClearOverlay()
				}
				if state.OnClose != nil {
					state.OnClose()
				}
			}).Children(func() {
				ui.Text(func() string { return copyFor(state.Lang.Get()).ReplayClose }).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
			})
		})
	})
}

func formatReplayStepDetail(lang Language, c Copy, step ReplayStep) string {
	verStr := c.ReplayUnverified
	if step.Verified {
		verStr = c.ReplayVerified
	}
	return fmt.Sprintf("#%d [%s] %s — %s (%s, %.1f ms)",
		step.Seq, replayKindText(lang, step.ActionKind), step.Summary, replayOutcomeText(lang, step.Outcome), verStr, step.LatencyMS)
}

// relocalize re-renders only the localized parts of the current step (no capture checks, no overlay
// projection) after a language switch; hidden and empty states are localized at render time.
func (st *ReplayUIState) relocalize() {
	if st.Status == nil || st.Status.Peek() != ReplayPopulated || st.Store == nil {
		return
	}
	if step, _, _, ok := st.Store.Current(); ok {
		lang := st.Lang.Peek()
		st.StepDetail.Set(formatReplayStepDetail(lang, copyFor(lang), step))
	}
}

func (st *ReplayUIState) setStatus(v ReplayViewStatus) {
	if st.Status == nil {
		st.Status = ui.NewSignal(v)
		return
	}
	st.Status.Set(v)
}

// isEmpty reports whether the timeline currently has no recorded steps to show.
func (st *ReplayUIState) isEmpty() bool {
	return st.Status != nil && st.Status.Get() == ReplayEmpty
}

// hasSteps reports whether step navigation is meaningful (populated and not hidden fail-closed).
func (st *ReplayUIState) hasSteps() bool {
	return st.Status != nil && st.Status.Get() == ReplayPopulated
}

// renderStepNav draws the Previous / Next / Reset playback controls.
func (st *ReplayUIState) renderStepNav() {
	state := st
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Row().Style(styleGhostPillBtn).Label(func() string { return copyFor(state.Lang.Get()).ReplayPrev }).OnClick(func() {
			state.Store.Prev()
			state.RefreshFromStore()
		}).Children(func() {
			ui.Text(func() string { return copyFor(state.Lang.Get()).ReplayPrev }).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
		})
		ui.Row().Style(stylePrimaryPillBtn).Label(func() string { return copyFor(state.Lang.Get()).ReplayNext }).OnClick(func() {
			state.Store.Next()
			state.RefreshFromStore()
		}).Children(func() {
			ui.Text(func() string { return copyFor(state.Lang.Get()).ReplayNext }).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
		})
		ui.Row().Style(styleGhostPillBtn).Label(func() string { return copyFor(state.Lang.Get()).ReplayReset }).OnClick(func() {
			state.Store.Reset()
			state.RefreshFromStore()
		}).Children(func() {
			ui.Text(func() string { return copyFor(state.Lang.Get()).ReplayReset }).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
		})
	})
}

// replayI18nDict provides localized labels for all replay action kinds (all 13 domain.ActionKind values
// plus annotate/approve/unknown) and all domain.Outcome values across all 8 UI locales.
var replayI18nDict = map[string]locale8{
	// Action kinds (13 domain.ActionKind + annotate + approve + unknown fallback)
	"kind_annotate":     {zh: "圈选标注", tw: "圈選標註", en: "Annotate", ja: "マーキング", de: "Markieren", ko: "표시", es: "Marcar", fr: "Annoter"},
	"kind_approve":      {zh: "确认授权", tw: "確認授權", en: "Approve", ja: "承認", de: "Freigeben", ko: "승인", es: "Aprobar", fr: "Approuver"},
	"kind_click":        {zh: "点击", tw: "點擊", en: "Click", ja: "クリック", de: "Klicken", ko: "클릭", es: "Clic", fr: "Cliquer"},
	"kind_double_click": {zh: "双击", tw: "雙擊", en: "Double-click", ja: "ダブルクリック", de: "Doppelklick", ko: "더블클릭", es: "Doble clic", fr: "Double-clic"},
	"kind_right_click":  {zh: "右键点击", tw: "右鍵點擊", en: "Right-click", ja: "右クリック", de: "Rechtsklick", ko: "우클릭", es: "Clic derecho", fr: "Clic droit"},
	"kind_move":         {zh: "移动指针", tw: "移動指標", en: "Move pointer", ja: "ポインター移動", de: "Zeiger bewegen", ko: "포인터 이동", es: "Mover puntero", fr: "Déplacer le curseur"},
	"kind_press":        {zh: "按下按键", tw: "按下按鍵", en: "Press key", ja: "キーを押す", de: "Taste drücken", ko: "키 누르기", es: "Pulsar tecla", fr: "Appuyer sur une touche"},
	"kind_release":      {zh: "松开按键", tw: "放開按鍵", en: "Release key", ja: "キーを離す", de: "Taste loslassen", ko: "키 떼기", es: "Soltar tecla", fr: "Relâcher une touche"},
	"kind_text":         {zh: "输入文字", tw: "輸入文字", en: "Type text", ja: "文字入力", de: "Text eingeben", ko: "텍스트 입력", es: "Escribir", fr: "Saisir"},
	"kind_hotkey":       {zh: "快捷键", tw: "快速鍵", en: "Shortcut", ja: "ショートカット", de: "Tastenkürzel", ko: "단축키", es: "Atajo", fr: "Raccourci"},
	"kind_scroll":       {zh: "滚动", tw: "捲動", en: "Scroll", ja: "スクロール", de: "Scrollen", ko: "스크롤", es: "Desplazar", fr: "Défiler"},
	"kind_drag":         {zh: "拖动", tw: "拖曳", en: "Drag", ja: "ドラッグ", de: "Ziehen", ko: "드래그", es: "Arrastrar", fr: "Glisser"},
	"kind_focus_window": {zh: "切换窗口", tw: "切換視窗", en: "Focus window", ja: "ウィンドウ切替", de: "Fenster fokussieren", ko: "창 전환", es: "Enfocar ventana", fr: "Activer la fenêtre"},
	"kind_open_url":     {zh: "打开网页", tw: "開啟網頁", en: "Open page", ja: "ページを開く", de: "Seite öffnen", ko: "페이지 열기", es: "Abrir página", fr: "Ouvrir la page"},
	"kind_open_app":     {zh: "打开应用", tw: "開啟應用程式", en: "Open app", ja: "アプリを開く", de: "App öffnen", ko: "앱 열기", es: "Abrir app", fr: "Ouvrir l'app"},
	"kind_unknown":      {zh: "未知操作", tw: "未知操作", en: "Unknown action", ja: "不明な操作", de: "Unbekannte Aktion", ko: "알 수 없는 작업", es: "Acción desconocida", fr: "Action inconnue"},

	// Action outcomes (domain.Outcome strings + defensive aliases + unknown fallback)
	"outcome_not_started": {zh: "未开始", tw: "未開始", en: "Not started", ja: "未開始", de: "Nicht gestartet", ko: "시작되지 않음", es: "No iniciado", fr: "Non démarré"},
	"outcome_submitted":   {zh: "已提交", tw: "已提交", en: "Submitted", ja: "送信済み", de: "Gesendet", ko: "제출됨", es: "Enviado", fr: "Envoyé"},
	"outcome_verified":    {zh: "已验证", tw: "已驗證", en: "Verified", ja: "検証済み", de: "Geprüft", ko: "검증됨", es: "Verificado", fr: "Vérifié"},
	"outcome_rejected":    {zh: "已拒绝", tw: "已拒絕", en: "Rejected", ja: "拒否済み", de: "Abgelehnt", ko: "거부됨", es: "Rechazado", fr: "Rejeté"},
	"outcome_denied":      {zh: "已阻止", tw: "已阻止", en: "Denied", ja: "ブロック済み", de: "Verweigert", ko: "차단됨", es: "Denegado", fr: "Refusé"},
	"outcome_cancelled":   {zh: "已取消", tw: "已取消", en: "Cancelled", ja: "キャンセル済み", de: "Abgebrochen", ko: "취소됨", es: "Cancelado", fr: "Annulé"},
	"outcome_failed":      {zh: "已失败", tw: "已失敗", en: "Failed", ja: "失敗", de: "Fehlgeschlagen", ko: "실패", es: "Fallido", fr: "Échec"},
	"outcome_timeout":     {zh: "已超时", tw: "已逾時", en: "Timed out", ja: "タイムアウト", de: "Zeitüberschreitung", ko: "시간 초과", es: "Tiempo agotado", fr: "Délai dépassé"},
	"outcome_unverified":  {zh: "未验证", tw: "未驗證", en: "Unverified", ja: "未検証", de: "Ungeprüft", ko: "미검증", es: "Sin verificar", fr: "Non vérifié"},
	"outcome_invalid":     {zh: "无效状态", tw: "無效狀態", en: "Invalid state", ja: "無効な状態", de: "Ungültiger Status", ko: "잘못된 상태", es: "Estado no válido", fr: "État invalide"},
	"outcome_unknown":     {zh: "结果未知", tw: "結果未知", en: "Unknown outcome", ja: "結果不明", de: "Unbekanntes Ergebnis", ko: "결과 불명", es: "Resultado desconocido", fr: "Résultat inconnu"},

	// Durable task lifecycle statuses for Replay window header
	"task_queued":    {zh: "排队中", tw: "排隊中", en: "Queued", ja: "待機中", de: "Wartend", ko: "대기 중", es: "En cola", fr: "En file"},
	"task_active":    {zh: "执行中", tw: "執行中", en: "Running", ja: "実行中", de: "Aktiv", ko: "실행 중", es: "Activo", fr: "En cours"},
	"task_paused":    {zh: "已暂停", tw: "已暫停", en: "Paused", ja: "一時停止", de: "Pausiert", ko: "일시정지", es: "En pausa", fr: "En pause"},
	"task_completed": {zh: "已完成", tw: "已完成", en: "Completed", ja: "完了", de: "Abgeschlossen", ko: "완료됨", es: "Completado", fr: "Terminé"},
	"task_cancelled": {zh: "已取消", tw: "已取消", en: "Cancelled", ja: "キャンセル済み", de: "Abgebrochen", ko: "취소됨", es: "Cancelado", fr: "Annulé"},
	"task_failed":    {zh: "已失败", tw: "已失敗", en: "Failed", ja: "失敗", de: "Fehlgeschlagen", ko: "실패", es: "Fallido", fr: "Échec"},
	"task_has_more":  {zh: "（更多）", tw: "（更多）", en: "(+more)", ja: "（さらにあり）", de: "(+mehr)", ko: "(더 있음)", es: "(+más)", fr: "(+plus)"},
}

// replayTaskStatusText localizes durable task statuses (queued/active/paused/completed/cancelled/failed).
func replayTaskStatusText(lang Language, status string) string {
	st := strings.ToLower(strings.TrimSpace(status))
	if st == "canceled" {
		st = "cancelled"
	}
	if e, ok := replayI18nDict["task_"+st]; ok {
		return e.pick(lang)
	}
	return replayOutcomeText(lang, st)
}

// formatReplayTaskHeader formats the localized Replay header title without raw English status enums.
func formatReplayTaskHeader(lang Language, title, status string, hasMore bool) string {
	t := strings.TrimSpace(title)
	if strings.TrimSpace(status) == "" {
		return t
	}
	header := fmt.Sprintf("%s [%s]", t, replayTaskStatusText(lang, status))
	if hasMore {
		header += " " + replayI18nDict["task_has_more"].pick(lang)
	}
	return header
}

// replayKindText names an action in plain localized words; unknown kinds fall back to kind_unknown.
func replayKindText(lang Language, kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if e, ok := replayI18nDict["kind_"+k]; ok {
		return e.pick(lang)
	}
	return replayI18nDict["kind_unknown"].pick(lang)
}

// replayOutcomeText names an execution outcome in plain localized words; unknown values fall back to outcome_unknown.
func replayOutcomeText(lang Language, outcome string) string {
	o := strings.ToLower(strings.TrimSpace(outcome))
	if o == "canceled" {
		o = "cancelled"
	}
	if e, ok := replayI18nDict["outcome_"+o]; ok {
		return e.pick(lang)
	}
	return replayI18nDict["outcome_unknown"].pick(lang)
}

// renderTimeline draws the clickable step list beside the selected step's detail.
func (st *ReplayUIState) renderTimeline() {
	lang := st.Lang.Get()
	c := copyFor(lang)
	_ = st.StepCounter.Get() // re-render whenever the playhead moves
	_ = st.StepDetail.Get()
	cur, idx, _, ok := st.Store.Current()
	if !ok {
		return
	}
	ui.ScrollView().Style(s.Width(216), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			for i, step := range st.Store.Steps() {
				sel := i == idx
				row := s.Of(s.Width(s.Fill), s.Padding(s.Pad(8, 10)), s.Gap(10), s.Radius(10), s.Align(s.Center), s.Cursor(s.CursorPointer), motionState)
				if sel {
					row = s.Of(row, s.Background(tokAccentSoft))
				} else {
					row = s.Of(row, s.Hover(s.Background(tokSurfaceHover)))
				}
				kind := replayKindText(lang, step.ActionKind)
				ui.Row().Style(row).Label(fmt.Sprintf("%d. %s", i+1, kind)).AccessSelected(sel).OnClick(func() {
					st.Store.Seek(i)
					st.RefreshFromStore()
				}).Children(func() {
					bg, fg := tokStatusOKBg, tokStatusOKFg
					icon := iconCheck
					if !step.Verified {
						bg, fg, icon = tokStatusWarnBg, tokStatusWarnFg, iconInfo
					}
					ui.Box().Style(s.Width(22), s.Height(22), s.Radius(11), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Background(bg)).Children(func() {
						ui.Icon(icon).Style(s.Width(13), s.Height(13), s.TextColor(fg))
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						ui.Text(kind).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.SingleLine(true), s.Ellipsis("…"))
						ui.Text(step.Summary).Style(s.FontSize(12), s.TextColor(tokInkMuted), s.SingleLine(true), s.Ellipsis("…"))
					})
				})
			}
		})
	})
	ui.Column().Style(styleCard, s.Grow(1), s.MinWidth(0), s.Gap(12), s.Width(0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(replayKindText(lang, cur.ActionKind)).Style(styleMutedCaption, s.Grow(1))
			text, tone := c.ReplayVerified, toneOK
			if !cur.Verified {
				text, tone = c.ReplayUnverified, toneWarn
			}
			renderStatusPill(func() string { return text }, func() statusTone { return tone })
		})
		ui.Text(cur.Summary).Style(s.FontSize(18), s.FontWeight(s.Semibold), s.LineHeight(1.4), s.TextColor(tokInkPrimary))
		ui.Spacer()
		meta := fmt.Sprintf("%.0f ms", cur.LatencyMS)
		if !cur.Verified && strings.TrimSpace(cur.Outcome) != "" {
			meta = replayOutcomeText(lang, cur.Outcome) + " · " + meta
		}
		ui.Text(meta).Style(styleMutedCaption)
	})
}
