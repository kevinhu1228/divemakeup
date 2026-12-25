package ui

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/buildflags"
)

const (
	islandSheetCompactWidth   = 368
	islandSheetExecBadgeWidth = 436
	islandSheetExpandedWidth  = 368
	islandSheetTaskPanelWidth = 460
	islandSheetBarHeight      = 44
	islandSheetPadV           = 12
	islandSheetPermStripH     = 136
	islandSheetNoAICardH      = 140
	islandSheetReplyMinH      = 128
	islandSheetReplyMaxH      = 340
	islandSheetOuterGap       = 6
	islandSheetReplyChromeH   = islandSheetBarHeight + islandSheetPadV + islandSheetOuterGap
	islandSheetReplyMaxDrawH  = islandSheetReplyMaxH - islandSheetReplyChromeH
)

// TaskPanelRecentItem represents one recent user instruction surfaced in the expanded Task Panel.
type TaskPanelRecentItem struct {
	ID        string
	Prompt    string
	TimeLabel string
	CanUndo   bool
}

// IslandSheetMode selects the active drawer panel beneath the pixel-flush IslandSheet prompt bar.
type IslandSheetMode int

const (
	IslandModePrompt IslandSheetMode = iota
	IslandModeReply
	IslandModeSettings
)

type replyParagraphItem struct {
	Index int
	Text  string
}

type islandSizePair struct {
	w, h int
}

var iconIslandArrowUp = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><line x1="12" y1="19" x2="12" y2="5"/><polyline points="6 11 12 5 18 11"/></svg>`))

// QuickInputState holds reactive state for the Spotlight-style floating QuickInput / IslandSheet bar.
type QuickInputState struct {
	Lang                   *ui.Signal[Language]
	Theme                  *ui.Signal[ThemeMode]
	Draft                  *ui.Signal[string]
	ErrorText              *ui.Signal[string]
	Mode                   *ui.Signal[IslandSheetMode]
	Busy                   *ui.Signal[bool]
	Listening              *ui.Signal[bool]
	VoiceConnecting        *ui.Signal[bool]
	VoiceTranscribing      *ui.Signal[bool]
	MicRMS                 *ui.Signal[float32]
	StatusHint             *ui.Signal[string]
	ActionHintLabel        *ui.Signal[string]
	OnActionHint           func()
	HasRetryableVoice      *ui.Signal[bool]
	OnRetryLastVoice       func()
	AINotConnected         *ui.Signal[bool] // Real question asked while only the offline practice provider exists.
	OnConnectAI            func()
	OnOpenPractice         func()
	PlaceholderOverride    *ui.Signal[string]
	ReplyParagraphs        *ui.Signal[[]string]
	LastSubmittedText      *ui.Signal[string]
	ExecMode               *ui.Signal[bool]
	ApprovalTier           *ui.Signal[string]
	LauncherConnected      *ui.Signal[bool]
	ExecPermNeeded         *ui.Signal[string]
	ExecTaskActive         *ui.Signal[bool]
	ExecStepNumber         *ui.Signal[int]
	ExecCanResume          *ui.Signal[bool]
	ExecResumableTaskID    *ui.Signal[string]
	CompletedSteps         *ui.Signal[[]string]
	CurrentStepText        *ui.Signal[string]
	RecentTasks            *ui.Signal[[]TaskPanelRecentItem]
	VoiceEnabled           *ui.Signal[bool]
	ShowTaskPanelFooter    *ui.Signal[bool]
	QuickSettings          *QuickSettingsState
	EscCtrl                *TwoStageEscController
	OnSubmit               func(text string)
	OnReplayTask           func(prompt string)
	OnUndoLastTask         func()
	OnToggleVoice          func()
	OnOpenControlCenter    func()
	OnDraftNonEmpty        func()
	OnStop                 func()
	OnToggleMic            func()
	OnCancelMic            func()
	OnResumeExecTask       func(resumeTaskID string)
	OnQuickToggleExec      func()
	OnOpenExecPermSettings func(target string)
	OnRetryEnableExec      func()
	OnDismissExecPerm      func()
	OnLocalCommand         func(LocalCommandAction) bool
	OnDesiredSize          func(w, h int)
	OnClose                func()
	OnHideBar              func() // Optional: triggered only on EscActionHideBar so host keeps LiveBar hidden too.
	OnContext              func(ctx *ui.Context)
	focusInputFn           func()
	lastNonSettings        IslandSheetMode
}

// FocusInput explicitly restores keyboard element focus to the QuickInput text field on its UI thread.
func (st *QuickInputState) FocusInput() {
	if st != nil && st.focusInputFn != nil {
		st.focusInputFn()
	}
}

// NewQuickInputState initializes QuickInputState with its own language signal.
func NewQuickInputState(lang Language) *QuickInputState {
	return NewQuickInputStateWithLang(ui.NewSignal(lang))
}

// NewQuickInputStateWithLang creates QuickInputState sharing the application language Signal.
func NewQuickInputStateWithLang(langSig *ui.Signal[Language]) *QuickInputState {
	if langSig == nil {
		langSig = ui.NewSignal(LangZH)
	}
	return &QuickInputState{
		Lang:                langSig,
		Theme:               ui.NewSignal(ThemeLight),
		Draft:               ui.NewSignal(""),
		ErrorText:           ui.NewSignal(""),
		Mode:                ui.NewSignal(IslandModePrompt),
		Busy:                ui.NewSignal(false),
		Listening:           ui.NewSignal(false),
		VoiceConnecting:     ui.NewSignal(false),
		VoiceTranscribing:   ui.NewSignal(false),
		MicRMS:              ui.NewSignal(float32(0)),
		StatusHint:          ui.NewSignal(""),
		ActionHintLabel:     ui.NewSignal(""),
		HasRetryableVoice:   ui.NewSignal(false),
		AINotConnected:      ui.NewSignal(false),
		PlaceholderOverride: ui.NewSignal(""),
		ReplyParagraphs:     ui.NewSignalFunc[[]string](nil, slices.Equal),
		LastSubmittedText:   ui.NewSignal(""),
		ExecMode:            ui.NewSignal(false),
		ApprovalTier:        ui.NewSignal("relaxed_safe"),
		LauncherConnected:   ui.NewSignal(false),
		ExecPermNeeded:      ui.NewSignal(""),
		ExecTaskActive:      ui.NewSignal(false),
		ExecStepNumber:      ui.NewSignal(0),
		ExecCanResume:       ui.NewSignal(false),
		ExecResumableTaskID: ui.NewSignal(""),
		CompletedSteps:      ui.NewSignalFunc[[]string](nil, slices.Equal),
		CurrentStepText:     ui.NewSignal(""),
		RecentTasks:         ui.NewSignalFunc[[]TaskPanelRecentItem](nil, slices.Equal),
		VoiceEnabled:        ui.NewSignal(true),
		ShowTaskPanelFooter: ui.NewSignal(false),
		QuickSettings:       NewQuickSettingsStateWithLang(langSig),
		EscCtrl:             NewTwoStageEscController(nil),
		lastNonSettings:     IslandModePrompt,
	}
}

// SetExecProgress updates the honest live step route on the QuickInput UI thread (zero fake total steps).
func (st *QuickInputState) SetExecProgress(active bool, stepNum int, completed []string, current string) {
	if st == nil {
		return
	}
	if st.ExecTaskActive != nil {
		st.ExecTaskActive.Set(active)
	}
	if st.ExecStepNumber != nil {
		if stepNum < 0 {
			stepNum = 0
		}
		st.ExecStepNumber.Set(stepNum)
	}
	if st.CompletedSteps != nil {
		cp := append([]string(nil), completed...)
		st.CompletedSteps.Set(cp)
	}
	if st.CurrentStepText != nil {
		st.CurrentStepText.Set(strings.TrimSpace(current))
	}
}

// AddRecentTask prepends a user instruction to the Task Panel's recent tasks list (capped at 3).
func (st *QuickInputState) AddRecentTask(prompt, timeLabel string, canUndo bool) {
	if st == nil || st.RecentTasks == nil {
		return
	}
	clean := strings.TrimSpace(strings.ReplaceAll(prompt, "\n", " "))
	if clean == "" {
		return
	}
	cur := st.RecentTasks.Peek()
	next := make([]TaskPanelRecentItem, 0, 3)
	next = append(next, TaskPanelRecentItem{
		ID:        clean,
		Prompt:    clean,
		TimeLabel: strings.TrimSpace(timeLabel),
		CanUndo:   canUndo,
	})
	for _, it := range cur {
		if strings.EqualFold(strings.TrimSpace(it.Prompt), clean) {
			continue
		}
		next = append(next, it)
		if len(next) >= 3 {
			break
		}
	}
	st.RecentTasks.Set(next)
}

func splitReplyParagraphs(fullText string) []string {
	norm := strings.ReplaceAll(fullText, "\r\n", "\n")
	norm = strings.TrimSpace(norm)
	if norm == "" {
		return nil
	}
	rawParts := strings.Split(norm, "\n\n")
	out := make([]string, 0, len(rawParts))
	for _, part := range rawParts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// UpdateStreamingReply updates ReplyParagraphs from a streaming full reply string, preserving
// unchanged leading paragraph strings verbatim so keyed ui.For rendering keeps earlier paragraphs
// stable during scroll and text selection. It never yanks the user out of IslandModeSettings.
func (st *QuickInputState) UpdateStreamingReply(fullText string) {
	if st == nil || st.ReplyParagraphs == nil {
		return
	}
	next := splitReplyParagraphs(fullText)
	existing := st.ReplyParagraphs.Peek()
	if !slices.Equal(existing, next) {
		var merged []string
		if len(next) > 0 {
			merged = make([]string, len(next))
			for i, p := range next {
				if i < len(existing) && existing[i] == p {
					merged[i] = existing[i]
				} else {
					merged[i] = p
				}
			}
		}
		st.ReplyParagraphs.Set(merged)
	}
	if len(next) > 0 && st.Mode != nil && st.Mode.Peek() == IslandModePrompt {
		st.lastNonSettings = IslandModeReply
		st.Mode.Set(IslandModeReply)
	} else if len(next) == 0 && st.Mode != nil && st.Mode.Peek() == IslandModeReply {
		st.lastNonSettings = IslandModePrompt
		st.Mode.Set(IslandModePrompt)
	}
}

func isWideCJKOrFullwidth(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hangul, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		(r >= 0x3000 && r <= 0x303F) ||
		(r >= 0xFF00 && r <= 0xFFEF)
}

func estimateIslandReplyDrawerHeight(paras []string) int {
	const (
		drawerPadH   = 22 // 10px top + 10px bottom + 2px border
		safetyPadH   = 8  // Avoid spurious scrollbar from minor glyph width variance
		lineHeightPx = 20
		paraGapPx    = 8
		latinUnits   = 44.0 // ~44 Latin chars or ~22 CJK runes per line at 14px
	)
	minDrawerH := islandSheetReplyMinH - islandSheetReplyChromeH
	maxDrawerH := islandSheetReplyMaxDrawH
	if len(paras) == 0 {
		return minDrawerH
	}
	totalLines := 0
	for _, p := range paras {
		for _, seg := range strings.Split(p, "\n") {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				totalLines++
				continue
			}
			units := 0.0
			for _, r := range seg {
				if isWideCJKOrFullwidth(r) {
					units += 2.0
				} else {
					units += 1.0
				}
			}
			lines := int(math.Ceil(units / latinUnits))
			if lines < 1 {
				lines = 1
			}
			totalLines += lines
		}
	}
	gapH := (len(paras) - 1) * paraGapPx
	drawerH := drawerPadH + safetyPadH + totalLines*lineHeightPx + gapH
	if drawerH < minDrawerH {
		return minDrawerH
	}
	if drawerH > maxDrawerH {
		return maxDrawerH
	}
	return drawerH
}

// DesiredSize computes the tight non-clipping IslandSheet size anchored top-center flush with LiveBar.
// Reads signals reactively so ui.Watch tracks mode, reply, hint, error, and settings page changes.
func (st *QuickInputState) DesiredSize() (int, int) {
	return st.desiredSize(true)
}

// DesiredSizePeek computes the same tight IslandSheet size using Peek() so non-reactive
// window-sizing callers never emit untracked-signal diagnostics.
func (st *QuickInputState) DesiredSizePeek() (int, int) {
	return st.desiredSize(false)
}

func (st *QuickInputState) showExecModeBadge(reactive bool) bool {
	if buildflags.DisableControlledExecution || st == nil || st.LauncherConnected == nil {
		return false
	}
	if reactive {
		return st.LauncherConnected.Get()
	}
	return st.LauncherConnected.Peek()
}

func (st *QuickInputState) hasExecPermNeeded(reactive bool) bool {
	if buildflags.DisableControlledExecution || st == nil || st.ExecPermNeeded == nil {
		return false
	}
	if reactive {
		return strings.TrimSpace(st.ExecPermNeeded.Get()) != ""
	}
	return strings.TrimSpace(st.ExecPermNeeded.Peek()) != ""
}

func (st *QuickInputState) desiredSize(reactive bool) (int, int) {
	if st == nil {
		return islandSheetCompactWidth, islandSheetBarHeight + islandSheetPadV
	}
	mode := IslandModePrompt
	if st.Mode != nil {
		if reactive {
			mode = st.Mode.Get()
		} else {
			mode = st.Mode.Peek()
		}
	}
	var paras []string
	if st.ReplyParagraphs != nil {
		if reactive {
			paras = st.ReplyParagraphs.Get()
		} else {
			paras = st.ReplyParagraphs.Peek()
		}
	}
	hasReply := len(paras) > 0
	hasHint := false
	if st.StatusHint != nil {
		if reactive {
			hasHint = strings.TrimSpace(st.StatusHint.Get()) != ""
		} else {
			hasHint = strings.TrimSpace(st.StatusHint.Peek()) != ""
		}
	}
	hasActionHint := false
	if st.ActionHintLabel != nil {
		if reactive {
			hasActionHint = strings.TrimSpace(st.ActionHintLabel.Get()) != ""
		} else {
			hasActionHint = strings.TrimSpace(st.ActionHintLabel.Peek()) != ""
		}
	}
	hasErr := false
	if st.ErrorText != nil {
		if reactive {
			hasErr = strings.TrimSpace(st.ErrorText.Get()) != ""
		} else {
			hasErr = strings.TrimSpace(st.ErrorText.Peek()) != ""
		}
	}
	noAI := false
	if st.AINotConnected != nil {
		if reactive {
			noAI = st.AINotConnected.Get()
		} else {
			noAI = st.AINotConnected.Peek()
		}
	}
	showBadge := st.showExecModeBadge(reactive)
	hasPermNeeded := st.hasExecPermNeeded(reactive)
	showTopPermStrip := hasPermNeeded && mode != IslandModeSettings
	showNoAICard := noAI && mode != IslandModeSettings

	execActive := false
	if st.ExecTaskActive != nil {
		if reactive {
			execActive = st.ExecTaskActive.Get()
		} else {
			execActive = st.ExecTaskActive.Peek()
		}
	}
	var completedSteps []string
	if st.CompletedSteps != nil {
		if reactive {
			completedSteps = st.CompletedSteps.Get()
		} else {
			completedSteps = st.CompletedSteps.Peek()
		}
	}
	currentStep := ""
	if st.CurrentStepText != nil {
		if reactive {
			currentStep = strings.TrimSpace(st.CurrentStepText.Get())
		} else {
			currentStep = strings.TrimSpace(st.CurrentStepText.Peek())
		}
	}
	var recentTasks []TaskPanelRecentItem
	if st.RecentTasks != nil {
		if reactive {
			recentTasks = st.RecentTasks.Get()
		} else {
			recentTasks = st.RecentTasks.Peek()
		}
	}
	showFooter := false
	if st.ShowTaskPanelFooter != nil {
		if reactive {
			showFooter = st.ShowTaskPanelFooter.Get()
		} else {
			showFooter = st.ShowTaskPanelFooter.Peek()
		}
	}
	hasTaskRoute := execActive || len(completedSteps) > 0 || currentStep != ""
	hasRecent := len(recentTasks) > 0
	showTaskPanelDrawer := mode != IslandModeSettings && (hasTaskRoute || hasRecent || showFooter)

	w := islandSheetCompactWidth
	if showBadge {
		w = islandSheetExecBadgeWidth
	}
	if showTaskPanelDrawer && w < islandSheetTaskPanelWidth {
		w = islandSheetTaskPanelWidth
	}
	h := islandSheetBarHeight + islandSheetPadV

	switch mode {
	case IslandModeSettings:
		if w < islandSheetExpandedWidth {
			w = islandSheetExpandedWidth
		}
		qsPage := QSRoot
		showExecPermRows := runtime.GOOS == "darwin"
		qsHasPermNeeded := false
		qsConfirmingFullAuto := false
		if st.QuickSettings != nil {
			showExecPermRows = st.QuickSettings.ShowExecPermRows
			if st.QuickSettings.Page != nil {
				if reactive {
					qsPage = st.QuickSettings.Page.Get()
				} else {
					qsPage = st.QuickSettings.Page.Peek()
				}
			}
			if !buildflags.DisableControlledExecution && st.QuickSettings.ExecPermNeeded != nil {
				var raw string
				if reactive {
					raw = st.QuickSettings.ExecPermNeeded.Get()
				} else {
					raw = st.QuickSettings.ExecPermNeeded.Peek()
				}
				qsHasPermNeeded = strings.TrimSpace(raw) != ""
			}
			if !buildflags.DisableControlledExecution && st.QuickSettings.ConfirmingFullAuto != nil {
				if reactive {
					qsConfirmingFullAuto = st.QuickSettings.ConfirmingFullAuto.Get()
				} else {
					qsConfirmingFullAuto = st.QuickSettings.ConfirmingFullAuto.Peek()
				}
			}
		}
		h += islandSheetOuterGap + QuickSettingsDesiredHeightWithConfirm(qsPage, buildflags.DisableControlledExecution, showExecPermRows, qsHasPermNeeded, qsConfirmingFullAuto)
	case IslandModeReply:
		if w < islandSheetExpandedWidth {
			w = islandSheetExpandedWidth
		}
		if !hasTaskRoute {
			h += islandSheetOuterGap + estimateIslandReplyDrawerHeight(paras)
		}
	default:
		if hasReply && w < islandSheetExpandedWidth {
			w = islandSheetExpandedWidth
		}
	}
	if showTaskPanelDrawer {
		// Exact section + divider + gap budget matching RenderQuickInput's Task Panel column (s.Gap(10), Pad(10,12)).
		panelH := 22 // 10px top + 10px bottom + 2px border
		sections := 0
		if hasTaskRoute {
			shownCompleted := len(completedSteps)
			if shownCompleted > 4 {
				shownCompleted = 4
			}
			routeH := 24 // header row ("正在进行" + step pill)
			if shownCompleted > 0 {
				routeH += shownCompleted * 28 // row height + 6px gap
			}
			if execActive || currentStep != "" {
				routeH += 6 + 56 // gap + active step card (up to 2 lines)
			}
			panelH += routeH
			sections++
		}
		if hasRecent {
			shownRecent := len(recentTasks)
			if shownRecent > 3 {
				shownRecent = 3
			}
			if sections > 0 {
				panelH += 10 + 1 + 10 // divider + surrounding column gaps
			}
			panelH += 22 + shownRecent*40 // section title + recent rows + row gaps
			sections++
		} else if showFooter && !hasTaskRoute && mode != IslandModeReply {
			if sections > 0 {
				panelH += 10
			}
			panelH += 26
			sections++
		}
		if showFooter || hasTaskRoute || hasRecent {
			if sections > 0 {
				panelH += 10 + 1 + 10 // bottom divider + surrounding column gaps
			}
			panelH += 36 // compact bottom safety + voice + all-settings row
		}
		h += islandSheetOuterGap + panelH
	}
	if showTopPermStrip {
		h += islandSheetOuterGap + islandSheetPermStripH
	}
	if hasHint || hasActionHint {
		h += islandSheetOuterGap + 38
		if hasHint && hasActionHint {
			h += 30
		}
	}
	if hasErr {
		h += islandSheetOuterGap + 34
	}
	if showNoAICard {
		h += islandSheetOuterGap + islandSheetNoAICardH
	}
	return w, h
}

// QuickInputWindowOptions configures the frameless Spotlight-style Liquid Glass QuickInput / IslandSheet bar.
// Note: Panel is false and DisableFocus is false so macOS/Windows delivers physical keyboard typing,
// CJK IME composition, Cmd/Ctrl+V, and Return directly into QuickInput when summoned over another app;
// OnSubmit yields focus immediately back to the target window (via non-focusable LiveBar) before acting.
// Callers MUST apply applyNormalWindowProtection(win, hideFromShare, false) immediately after creation.
func QuickInputWindowOptions(state *QuickInputState) mygo.WindowOptions {
	lang := LangZH
	if state != nil && state.Lang != nil {
		lang = state.Lang.Get()
	}
	title := copyFor(lang).InputTitle
	w, h := 540, 108
	if state != nil && (state.OnToggleMic != nil || (state.Mode != nil && state.Mode.Peek() != IslandModePrompt)) {
		w, h = state.DesiredSizePeek()
	}
	return mygo.WindowOptions{
		Title:          title,
		Width:          w,
		Height:         h,
		UseContentSize: true,
		Frameless:      true,
		Transparent:    true,
		DisableShadow:  true,
		AlwaysOnTop:    true,
		Panel:          false,
		SkipTaskbar:    true,
		Hidden:         true,
		DisableResize:  true,
		Vibrancy:       mygo.VibrancyNone,
		CornerRadius:   0,
		Content:        ui.View(func() { RenderQuickInput(state) }),
	}
}

// IslandSheetWindowOptions configures the compact, pixel-flush focusable IslandSheet window.
func IslandSheetWindowOptions(state *QuickInputState) mygo.WindowOptions {
	opts := QuickInputWindowOptions(state)
	if state != nil {
		w, h := state.DesiredSizePeek()
		opts.Width = w
		opts.Height = h
	}
	return opts
}

var (
	quickInputOuter = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(s.Pad(6, 8)),
		s.Gap(6),
		s.Background(s.Transparent),
	)
	quickInputGlassBar = s.Of(
		s.Width(s.Fill),
		s.Height(islandSheetBarHeight),
		s.Padding(s.Pad(0, 6, 0, 12)),
		s.Gap(8),
		s.Align(s.Center),
		s.Background(tokGlassSurface),
		s.BorderWidth(1),
		s.BorderColor(tokGlassOuterRim),
		s.Shadow(shadowFloating, shadowGlassRim),
	)
	quickInputFieldStyle = s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Padding(s.Pad(4, 4)),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.FontSize(14),
		s.TextColor(tokInkPrimary),
		s.PlaceholderColor(tokInkMuted),
	)
	quickInputDrawerShell = s.Of(
		s.Width(s.Fill),
		s.Background(tokGlassSurface),
		s.BorderWidth(1),
		s.BorderColor(tokGlassOuterRim),
		s.Shadow(shadowFloating, shadowGlassRim),
	)
	quickInputErrPill = s.Of(
		s.Padding(s.Pad(5, 12)),
		s.Radius(10),
		s.Background(tokStatusDangerBg),
		s.BorderWidth(1),
		s.BorderColor(s.LightDark(s.Hex("#FECACA"), s.RGBA(248, 113, 113, 0.35))),
		s.FontSize(CaptionFontSize),
		s.FontWeight(s.Medium),
		s.TextColor(tokStatusDangerFg),
	)
)

// RenderQuickInput builds the luminous pixel-flush Liquid Glass IslandSheet (prompt bar,
// streaming reply drawer with stable keyed paragraphs, and inline 8-row Quick Settings drawer).
func RenderQuickInput(state *QuickInputState) {
	ctx := ui.Current()
	mode := ThemeLight
	if state.Theme != nil {
		mode = state.Theme.Peek()
	}
	applyGlacierTheme(ctx, mode, true)
	if state.Theme != nil {
		ui.Watch(func() ThemeMode { return state.Theme.Get() }, func(next, _ ThemeMode) {
			applyGlacierTheme(ctx, next, true)
		})
	}
	if state.OnContext != nil {
		state.OnContext(ctx)
	}

	ui.Watch(func() islandSizePair {
		w, h := state.DesiredSize()
		return islandSizePair{w: w, h: h}
	}, func(next, _ islandSizePair) {
		if state.OnDesiredSize != nil {
			state.OnDesiredSize(next.w, next.h)
		}
	})

	// Typing in the unified bar immediately yields active voice listening and pending timers with zero extra clicks.
	ui.Watch(func() string {
		if state.Draft == nil {
			return ""
		}
		return state.Draft.Get()
	}, func(next, prev string) {
		if strings.TrimSpace(next) != "" && next != prev {
			if state.OnDraftNonEmpty != nil {
				state.OnDraftNonEmpty()
			}
			listeningNow := state.Listening != nil && state.Listening.Peek()
			connectingNow := state.VoiceConnecting != nil && state.VoiceConnecting.Peek()
			if listeningNow || connectingNow {
				if state.Listening != nil {
					state.Listening.Set(false)
				}
				if state.VoiceConnecting != nil {
					state.VoiceConnecting.Set(false)
				}
				if state.OnCancelMic != nil {
					state.OnCancelMic()
				}
			}
		}
	})

	rad := ActiveRadiusSpec()
	barRadius := PlatformBarRadius()

	submit := func() {
		raw := strings.TrimSpace(state.Draft.Get())
		if raw == "" {
			return
		}
		if state.ErrorText != nil {
			state.ErrorText.Set("")
		}
		if state.AINotConnected != nil {
			state.AINotConnected.Set(false)
		}
		// 0ms deterministic M1-safe local command check before touching any cloud AI path.
		if cmd, ok := MatchLocalCommand(raw); ok && state.OnLocalCommand != nil {
			if state.OnLocalCommand(cmd) {
				state.Draft.Set("")
				if state.LastSubmittedText != nil {
					state.LastSubmittedText.Set("")
				}
				if state.StatusHint != nil && cmd != LocalCmdShowNumbers {
					state.StatusHint.Set(LocalCommandConfirmation(cmd, state.Lang.Get()))
				}
				return
			}
			// Always consume matched local commands locally so rejected commands (e.g. "切换屏幕")
			// are NEVER forwarded as raw prompts to the cloud AI.
			hasErr := state.ErrorText != nil && strings.TrimSpace(state.ErrorText.Peek()) != ""
			hasHint := state.StatusHint != nil && strings.TrimSpace(state.StatusHint.Peek()) != ""
			if hasErr && state.StatusHint != nil {
				state.StatusHint.Set("")
			} else if !hasErr && !hasHint && state.StatusHint != nil {
				lang := LangZH
				if state.Lang != nil {
					lang = state.Lang.Get()
				}
				state.StatusHint.Set(v078For(lang).LocalCommandUnavailableHint)
			}
			if state.LastSubmittedText != nil {
				state.LastSubmittedText.Set("")
			}
			state.Draft.Set("")
			return
		}
		if state.StatusHint != nil {
			state.StatusHint.Set("")
		}
		if state.ActionHintLabel != nil {
			state.ActionHintLabel.Set("")
		}
		if state.PlaceholderOverride != nil {
			state.PlaceholderOverride.Set("")
		}
		if state.LastSubmittedText != nil {
			state.LastSubmittedText.Set(raw)
		}
		state.Draft.Set("")
		if state.OnSubmit != nil {
			state.OnSubmit(raw)
		}
	}
	closeWin := func() {
		if state.StatusHint != nil {
			state.StatusHint.Set("")
		}
		if state.ActionHintLabel != nil {
			state.ActionHintLabel.Set("")
		}
		if state.ErrorText != nil {
			state.ErrorText.Set("")
		}
		if state.AINotConnected != nil {
			state.AINotConnected.Set(false)
		}
		if state.OnClose != nil {
			state.OnClose()
		}
	}
	handleEscape := func() {
		busy := state.Busy != nil && state.Busy.Get()
		listening := (state.Listening != nil && state.Listening.Peek()) || (state.VoiceConnecting != nil && state.VoiceConnecting.Peek())
		if listening && !busy {
			if state.Listening != nil {
				state.Listening.Set(false)
			}
			if state.VoiceConnecting != nil {
				state.VoiceConnecting.Set(false)
			}
			if state.OnCancelMic != nil {
				state.OnCancelMic()
			}
			if state.MicRMS != nil {
				state.MicRMS.Set(0)
			}
			return
		}
		drawerOpen := state.Mode != nil && state.Mode.Get() != IslandModePrompt
		if state.EscCtrl == nil {
			closeWin()
			return
		}
		switch state.EscCtrl.HandleEsc(busy, drawerOpen) {
		case EscActionEmergencyStop:
			if state.LastSubmittedText != nil {
				state.LastSubmittedText.Set("")
			}
			if state.OnStop != nil {
				state.OnStop()
			}
			if state.StatusHint != nil {
				state.StatusHint.Set(v070For(state.Lang.Get()).IslandEscStoppedHint)
			}
		case EscActionCloseDrawer:
			if state.QuickSettings != nil && state.QuickSettings.ConfirmingFullAuto != nil && state.QuickSettings.ConfirmingFullAuto.Peek() {
				state.QuickSettings.ConfirmingFullAuto.Set(false)
				state.QuickSettings.fullAutoGesture.reset()
				return
			}
			if state.Mode != nil {
				state.Mode.Set(IslandModePrompt)
			}
		case EscActionHideBar:
			if state.StatusHint != nil {
				state.StatusHint.Set("")
			}
			if state.OnHideBar != nil {
				if state.ErrorText != nil {
					state.ErrorText.Set("")
				}
				state.OnHideBar()
				return
			}
			closeWin()
		}
	}
	toggleSettings := func() {
		if state.Mode == nil {
			return
		}
		cur := state.Mode.Get()
		if cur == IslandModeSettings {
			next := state.lastNonSettings
			if next == IslandModeSettings {
				next = IslandModePrompt
			}
			if next == IslandModePrompt && state.ReplyParagraphs != nil && len(state.ReplyParagraphs.Peek()) > 0 {
				next = IslandModeReply
			}
			state.Mode.Set(next)
			return
		}
		state.lastNonSettings = cur
		if state.AINotConnected != nil {
			state.AINotConnected.Set(false)
		}
		if state.QuickSettings != nil && state.QuickSettings.Page != nil {
			state.QuickSettings.Page.Set(QSRoot)
		}
		state.Mode.Set(IslandModeSettings)
	}

	isBusyFn := func() bool {
		return state.Busy != nil && state.Busy.Get()
	}
	isVoiceConnectingFn := func() bool {
		return state.VoiceConnecting != nil && state.VoiceConnecting.Get()
	}
	isVoiceTranscribingFn := func() bool {
		return state.VoiceTranscribing != nil && state.VoiceTranscribing.Get()
	}
	isListeningFn := func() bool {
		return (state.Listening != nil && state.Listening.Get()) || isVoiceConnectingFn()
	}
	hasDraftFn := func() bool {
		return strings.TrimSpace(state.Draft.Get()) != ""
	}
	actionSlotLabelFn := func() string {
		c := copyFor(state.Lang.Get())
		switch {
		case isBusyFn():
			return c.Stop
		case hasDraftFn():
			return c.Submit
		case isListeningFn():
			return c.Stop
		case state.OnToggleMic != nil:
			return c.PTTIdle
		default:
			return c.Submit
		}
	}
	actionSlotClick := func() {
		switch {
		case isBusyFn():
			if state.LastSubmittedText != nil {
				state.LastSubmittedText.Set("")
			}
			if state.OnStop != nil {
				state.OnStop()
			}
		case hasDraftFn():
			submit()
		case isVoiceConnectingFn() && state.OnCancelMic != nil:
			state.OnCancelMic()
			if state.VoiceConnecting != nil {
				state.VoiceConnecting.Set(false)
			}
		case isListeningFn() && state.OnToggleMic != nil:
			state.OnToggleMic()
		case state.OnToggleMic != nil:
			state.OnToggleMic()
		default:
			submit()
		}
	}
	placeholderFn := func() string {
		if state.PlaceholderOverride != nil {
			if override := strings.TrimSpace(state.PlaceholderOverride.Get()); override != "" {
				return override
			}
		}
		lang := state.Lang.Get()
		if isVoiceConnectingFn() {
			return v0711Label(lang, "voice_preparing")
		}
		if isVoiceTranscribingFn() {
			return v0711Label(lang, "voice_transcribing")
		}
		if state.ReplyParagraphs != nil && len(state.ReplyParagraphs.Get()) > 0 {
			return v070For(lang).IslandFollowUpPH
		}
		if state.ExecMode != nil && state.ExecMode.Get() {
			return v078For(lang).QuickInputExecPlaceholder
		}
		return copyFor(lang).InputHint
	}
	gearLabelFn := func() string {
		return v070For(state.Lang.Get()).IslandGearLabel
	}
	replyItemsFn := func() []replyParagraphItem {
		if state.ReplyParagraphs == nil {
			return nil
		}
		paras := state.ReplyParagraphs.Get()
		if len(paras) == 0 {
			return nil
		}
		out := make([]replyParagraphItem, len(paras))
		for i, p := range paras {
			out[i] = replyParagraphItem{Index: i, Text: p}
		}
		return out
	}

	// Register window-wide Escape and prompt/reply-mode Enter handling so two-stage Esc and Return submission
	// work reliably on non-activating Panel windows even after clicking icons, entering reply mode, or reopening the sheet.
	promptEnterSubmit := func() {
		if state.Mode == nil || state.Mode.Peek() != IslandModeSettings {
			submit()
		}
	}
	ui.Shortcut(0, ui.KeyEscape, handleEscape)
	ui.Shortcut(0, ui.KeyEnter, promptEnterSubmit)
	ui.Shortcut(ui.Cmd, ui.KeyEnter, promptEnterSubmit)
	ui.Shortcut(ui.Ctrl, ui.KeyEnter, promptEnterSubmit)

	ui.Column().Style(quickInputOuter).Children(func() {
		// Top bar: persistent across mode changes so Draft and CJK IME state stay untouched.
		ui.Row().Style(quickInputGlassBar, s.Radius(barRadius)).Material(glacierIslandMaterial(true)).Children(func() {
			ui.Icon(iconSparkles).Style(s.Width(16), s.Height(16), s.TextColor(tokAccentInk), s.NoShrink(true))
			ui.Show(func() bool {
				if !state.showExecModeBadge(true) {
					return false
				}
				// Avoid duplicating the Safety Mode badge when the unified Task Panel footer is showing it below.
				if state.Mode != nil && state.Mode.Get() == IslandModeSettings {
					return true
				}
				showFooter := state.ShowTaskPanelFooter != nil && state.ShowTaskPanelFooter.Get()
				hasRoute := (state.ExecTaskActive != nil && state.ExecTaskActive.Get()) ||
					(state.CompletedSteps != nil && len(state.CompletedSteps.Get()) > 0) ||
					(state.CurrentStepText != nil && strings.TrimSpace(state.CurrentStepText.Get()) != "")
				hasRecent := state.RecentTasks != nil && len(state.RecentTasks.Get()) > 0
				return !(showFooter || hasRoute || hasRecent)
			}, func() {
				renderExecModePillBadge(state.Lang, state.ExecMode, state.ApprovalTier, state.OnQuickToggleExec)
			})
			ui.Show(func() bool {
				return state.Listening != nil && state.Listening.Get() && !isVoiceConnectingFn()
			}, func() {
				RenderVoiceWaveWithRMS(
					func() bool { return state.Listening != nil && state.Listening.Get() && !isVoiceConnectingFn() },
					func() float32 {
						if state.MicRMS == nil {
							return 0
						}
						return state.MicRMS.Get()
					},
					nil,
				)
			})
			promptIn := ui.TextInput(state.Draft).Placeholder(placeholderFn).OnSubmit(promptEnterSubmit).Style(quickInputFieldStyle).AutoFocus()
			state.focusInputFn = func() {
				promptIn.Focus()
			}

			// Inline Quick Settings gear button.
			ui.Box().Style(
				s.Width(28),
				s.Height(28),
				s.Radius(999),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Background(func() s.Color {
					if state.Mode != nil && state.Mode.Get() == IslandModeSettings {
						return tokAccentSoft
					}
					return s.Transparent
				}),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(tokSurfaceHover)),
			).Label(gearLabelFn).OnClick(toggleSettings).Children(func() {
				ui.Icon(qsGearIconSVG).Style(
					s.Width(15),
					s.Height(15),
					s.TextColor(func() s.Color {
						if state.Mode != nil && state.Mode.Get() == IslandModeSettings {
							return tokAccentInk
						}
						return tokInkSecondary
					}),
				)
			})

			// Fixed right-hand 32×32 action slot (Terminal Wayfinding palette):
			// Busy -> Black Stop square; non-empty Draft -> Signal Yellow Send ↑;
			// Listening -> Signal Yellow Stop; Idle -> Monochrome Mic circle.
			var actionEl ui.Element
			actionEl = ui.Box().Style(
				s.Width(32),
				s.Height(32),
				s.Radius(func() float32 {
					if isBusyFn() {
						return 8
					}
					return 999
				}),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Shadow(shadowPrimaryBtn),
				s.Cursor(s.CursorPointer),
				s.Pressed(s.Scale(0.95)),
			).Draw(func(p *ui.Painter, r ui.Rect) {
				if p == nil || r.Empty() {
					return
				}
				radCircle := r.H * 0.5
				busyPeek := state.Busy != nil && state.Busy.Peek()
				listenPeek := (state.Listening != nil && state.Listening.Peek()) || (state.VoiceConnecting != nil && state.VoiceConnecting.Peek())
				draftPeek := strings.TrimSpace(state.Draft.Peek()) != ""
				if busyPeek {
					p.Fill(r, tokSurfaceSubtle, 8)
					p.Border(r, tokBorder, 1, 8)
					return
				}
				if draftPeek || listenPeek {
					p.Fill(r, tokSignal, radCircle)
					return
				}
				p.Fill(r, tokAccent, radCircle)
			}).Label(actionSlotLabelFn).OnClick(actionSlotClick).Children(func() {
				ui.Dynamic(func() {
					switch {
					case isBusyFn():
						ui.Icon(iconStop).Style(s.Width(11), s.Height(11), s.TextColor(tokInkPrimary))
					case hasDraftFn():
						ui.Icon(iconIslandArrowUp).Style(s.Width(15), s.Height(15), s.TextColor(tokOnPrimary))
					case isListeningFn():
						ui.Icon(iconStop).Style(s.Width(11), s.Height(11), s.TextColor(tokOnPrimary))
					case state.OnToggleMic != nil:
						ui.Icon(iconMic).Style(s.Width(14), s.Height(14), s.TextColor(tokOnPrimary))
					default:
						ui.Icon(iconCornerEnter).Style(s.Width(14), s.Height(14), s.TextColor(tokOnPrimary))
					}
				})
			})
			ui.Watch(func() uint8 {
				switch {
				case isBusyFn():
					return 3
				case hasDraftFn():
					return 2
				case isListeningFn():
					return 1
				default:
					return 0
				}
			}, func(_, _ uint8) {
				actionEl.Repaint()
			})

			ui.Box().Style(
				s.Width(28),
				s.Height(28),
				s.Radius(999),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(tokSurfaceHover)),
				s.Pressed(s.Scale(0.95)),
			).Label(func() string {
				return copyFor(state.Lang.Get()).Cancel
			}).OnClick(closeWin).Children(func() {
				ui.Icon(iconX).Style(s.Width(13), s.Height(13), s.TextColor(tokInkSecondary))
			})
		})

		// Compact actionable macOS execution permission strip below prompt bar (hidden on MAS builds
		// and suppressed while IslandModeSettings is open because QSSafety renders it inside the drawer).
		ui.Dynamic(func() {
			if !state.hasExecPermNeeded(true) {
				return
			}
			if state.Mode != nil && state.Mode.Get() == IslandModeSettings {
				return
			}
			target := normalizeExecPermTarget(state.ExecPermNeeded.Get())
			lang := state.Lang.Get()
			ui.Column().Style(
				quickInputDrawerShell,
				s.Radius(rad.Card),
				s.Padding(s.Pad(8, 10)),
				s.Gap(6),
			).Material(glacierGlassMaterial(false)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Icon(iconShield).Style(s.Width(13), s.Height(13), s.TextColor(tokStatusWarnFg), s.NoShrink(true))
					ui.Text(execPermNeededDesc(lang, target)).Style(
						s.FontSize(CaptionFontSize),
						s.TextColor(tokInkPrimary),
						s.Grow(1),
						s.MinWidth(0),
						s.MaxLines(2),
					)
					ui.Box().Style(s.Width(22), s.Height(22), s.Radius(11), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(tokSurfaceHover))).Label(v076For(lang).PermNeededBannerTitle + " · " + copyFor(lang).Cancel).OnClick(func() {
						if state.OnDismissExecPerm != nil {
							state.OnDismissExecPerm()
							return
						}
						if state.ExecPermNeeded != nil {
							state.ExecPermNeeded.Set("")
						}
					}).Children(func() {
						ui.Icon(iconX).Style(s.Width(12), s.Height(12), s.TextColor(tokInkMuted))
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					renderExecPermButtons(lang, target, rad, true, state.OnOpenExecPermSettings, state.OnRetryEnableExec)
				})
			})
		})

		// Cohesive frosted status hint card (e.g. local command confirmation, two-stage Esc prompt,
		// task completion notice, or 1-click inline local voice fallback).
		ui.Dynamic(func() {
			var hint, actLbl string
			if state.StatusHint != nil {
				hint = strings.TrimSpace(state.StatusHint.Get())
			}
			if state.ActionHintLabel != nil {
				actLbl = strings.TrimSpace(state.ActionHintLabel.Get())
			}
			retryVoice := state.HasRetryableVoice != nil && state.HasRetryableVoice.Get()
			canResume := !buildflags.DisableControlledExecution &&
				state.ExecCanResume != nil && state.ExecCanResume.Get() &&
				state.ExecResumableTaskID != nil && strings.TrimSpace(state.ExecResumableTaskID.Get()) != "" &&
				(state.ExecTaskActive == nil || !state.ExecTaskActive.Get())
			if hint == "" && actLbl == "" && !retryVoice && !canResume {
				return
			}
			ui.Row().Style(
				quickInputDrawerShell,
				s.Radius(rad.Card),
				s.Padding(s.Pad(8, 10)),
				s.Gap(8),
				s.Align(s.Center),
				s.Wrap(true),
			).Material(glacierGlassMaterial(false)).Children(func() {
				if hint != "" {
					ui.Text(hint).Style(
						s.FontSize(CaptionFontSize),
						s.FontWeight(s.Medium),
						s.TextColor(tokInkPrimary),
						s.Grow(1),
						s.MinWidth(0),
					)
				}
				if canResume {
					rid := strings.TrimSpace(state.ExecResumableTaskID.Get())
					resumeLbl := v092Label(state.Lang.Get(), "resume_continue_btn")
					ui.Row().Style(stylePrimaryPillBtn, s.Padding(s.Pad(5, 10)), s.NoShrink(true)).Label(resumeLbl).OnClick(func() {
						if state.OnResumeExecTask != nil {
							state.OnResumeExecTask(rid)
						}
					}).Children(func() {
						ui.Text(resumeLbl).Style(s.FontSize(CaptionFontSize), s.FontWeight(s.Semibold), s.TextColor(tokOnPrimary), s.NoWrap(true))
					})
				}
				if retryVoice {
					retryLbl := v0715Label(state.Lang.Get(), "voice_retry_last_btn")
					ui.Row().Style(styleGhostPillBtn, s.Padding(s.Pad(5, 10)), s.NoShrink(true)).Label(retryLbl).OnClick(func() {
						if state.OnRetryLastVoice != nil {
							state.OnRetryLastVoice()
						}
					}).Children(func() {
						ui.Text(retryLbl).Style(s.FontSize(CaptionFontSize), s.FontWeight(s.Semibold), s.TextColor(tokAccentInk), s.NoWrap(true))
					})
				}
				if actLbl != "" {
					ui.Row().Style(stylePrimaryPillBtn, s.Padding(s.Pad(5, 10)), s.NoShrink(true)).Label(actLbl).OnClick(func() {
						if state.OnActionHint != nil {
							state.OnActionHint()
						}
					}).Children(func() {
						ui.Text(actLbl).Style(s.FontSize(CaptionFontSize), s.FontWeight(s.Semibold), s.TextColor(tokOnPrimary), s.NoWrap(true))
					})
				}
			})
		})

		// "No AI connected" card with the two ways forward, instead of a canned practice reply.
		// Suppressed while IslandModeSettings drawer is open so drawers never double-stack.
		ui.Dynamic(func() {
			if state.Mode != nil && state.Mode.Get() == IslandModeSettings {
				return
			}
			if state.AINotConnected != nil && state.AINotConnected.Get() {
				renderAINotConnectedCard(state, rad)
			}
		})

		// Inline error feedback pill.
		ui.Dynamic(func() {
			if state.ErrorText == nil {
				return
			}
			if msg := strings.TrimSpace(state.ErrorText.Get()); msg != "" {
				ui.Row().Style(s.Width(s.Fill), s.Padding(s.Pad(0, 4))).Children(func() {
					ui.Text(msg).Style(quickInputErrPill)
				})
			}
		})

		// Expandable drawer below prompt bar (Unified Wayfinding Task Panel, Reply, OR Quick Settings).
		ui.Dynamic(func() {
			if state.Mode == nil {
				return
			}
			curMode := state.Mode.Get()
			if curMode == IslandModeSettings {
				if state.QuickSettings == nil {
					return
				}
				ui.Column().Style(
					quickInputDrawerShell,
					s.Radius(rad.Card),
					s.Padding(s.Pad(6, 4)),
					s.Grow(1),
					s.MinHeight(0),
					s.Overflow(s.Clip),
				).Material(glacierGlassMaterial(false)).Children(func() {
					RenderQuickSettingsWithContext(ctx, state.QuickSettings)
				})
				return
			}

			// Unified Wayfinding Task Panel state (read before Reply drawer so active execution route
			// takes clean ownership without duplicating step text in a stacked Reply drawer).
			execActive := state.ExecTaskActive != nil && state.ExecTaskActive.Get()
			var completed []string
			if state.CompletedSteps != nil {
				completed = state.CompletedSteps.Get()
			}
			curStep := ""
			if state.CurrentStepText != nil {
				curStep = strings.TrimSpace(state.CurrentStepText.Get())
			}
			stepNum := 0
			if state.ExecStepNumber != nil {
				stepNum = state.ExecStepNumber.Get()
			}
			if stepNum <= 0 && (execActive || curStep != "") {
				stepNum = len(completed) + 1
			}
			var recents []TaskPanelRecentItem
			if state.RecentTasks != nil {
				recents = state.RecentTasks.Get()
			}
			showFooter := state.ShowTaskPanelFooter != nil && state.ShowTaskPanelFooter.Get()
			hasRoute := execActive || len(completed) > 0 || curStep != ""
			hasRecent := len(recents) > 0

			// Streaming text reply drawer (only when IslandModeReply has paragraphs and no active step route).
			if curMode == IslandModeReply && !hasRoute {
				ui.Column().Style(
					quickInputDrawerShell,
					s.Radius(rad.Card),
					s.Padding(s.Pad(10, 12)),
					s.MaxHeight(islandSheetReplyMaxDrawH),
				).Material(glacierGlassMaterial(false)).Children(func() {
					ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(islandSheetReplyMaxDrawH-22)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
							ui.For(replyItemsFn, func(it replyParagraphItem) int {
								return it.Index
							}, func(it replyParagraphItem) {
								ui.Text(it.Text).Style(
									s.Width(s.Fill),
									s.FontSize(14),
									s.TextColor(tokInkPrimary),
								)
							})
						})
					})
				})
			}

			if !hasRoute && !hasRecent && !showFooter {
				return
			}

			lang := state.Lang.Get()
			ui.Column().Style(
				quickInputDrawerShell,
				s.Radius(rad.Card),
				s.Padding(s.Pad(10, 12)),
				s.Gap(10),
			).Material(glacierGlassMaterial(false)).Children(func() {
				// 1. Honest Live Step Route ("正在进行") — only completed steps + current active step.
				if hasRoute {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
							ui.Text(v090Label(lang, "tp_in_progress")).Style(
								s.FontSize(12),
								s.FontWeight(s.Semibold),
								s.TextColor(tokInkMuted),
								s.LetterSpacing(0.3),
							)
							ui.Spacer()
							if stepNum > 0 {
								ui.Row().Style(
									s.Padding(s.Pad(2, 9)),
									s.Radius(999),
									s.Background(tokAccentSoft),
									s.BorderWidth(1),
									s.BorderColor(s.LightDark(s.Hex("#B8CEFF"), s.RGBA(96, 165, 250, 0.35))),
								).Children(func() {
									ui.Text(fmt.Sprintf(v090Label(lang, "island_step_fmt"), stepNum)).Style(
										s.FontSize(11.5),
										s.FontWeight(s.Semibold),
										s.TextColor(tokAccentInk),
										s.NoWrap(true),
									)
								})
							}
						})

						// Completed steps (capped to last 4 so the panel stays tight and scannable).
						startIdx := 0
						if len(completed) > 4 {
							startIdx = len(completed) - 4
						}
						for _, stepText := range completed[startIdx:] {
							stTxt := stepText
							ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(s.Pad(2, 4))).Children(func() {
								ui.Box().Style(
									s.Width(18), s.Height(18), s.Radius(5), s.NoShrink(true),
									s.Align(s.Center), s.Justify(s.Center),
									s.Background(tokSurfaceSubtle),
									s.BorderWidth(1),
									s.BorderColor(tokBorder),
								).Children(func() {
									ui.Icon(iconCheck).Style(s.Width(10), s.Height(10), s.TextColor(tokInkMuted))
								})
								ui.Text(stTxt).Style(
									s.FontSize(CaptionFontSize),
									s.TextColor(tokInkMuted),
									s.Grow(1),
									s.MinWidth(0),
									s.SingleLine(true),
									s.Ellipsis("…"),
								)
							})
						}

						// Active step highlighted with Nordic Ceramic sculpted left Klein Cobalt bar.
						if execActive || curStep != "" {
							activeLabel := curStep
							if activeLabel == "" {
								activeLabel = v090Label(lang, "tp_working")
							}
							ui.Row().Style(
								s.Width(s.Fill),
								s.Padding(s.Pad(8, 10, 8, 8)),
								s.Gap(9),
								s.Align(s.Center),
								s.Radius(12),
								s.Background(tokAccentSoft),
								s.BorderWidth(1),
								s.BorderColor(s.LightDark(s.Hex("#B8CEFF"), s.RGBA(96, 165, 250, 0.38))),
								s.Shadow(shadowCeramicRim),
							).Children(func() {
								ui.Box().Style(
									s.Width(4), s.Height(24), s.Radius(2), s.NoShrink(true),
									s.Background(tokSignal),
								)
								ui.Box().Style(
									s.Width(22), s.Height(22), s.Radius(11), s.NoShrink(true),
									s.Align(s.Center), s.Justify(s.Center),
									s.Background(tokSignal),
								).Children(func() {
									ui.Text(fmt.Sprintf("%d", max(stepNum, 1))).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(tokSignalInk), s.NoWrap(true))
								})
								ui.Text(activeLabel).Style(
									s.FontSize(13.5),
									s.FontWeight(s.Semibold),
									s.TextColor(tokInkPrimary),
									s.Grow(1),
									s.MinWidth(0),
									s.MaxLines(2),
									s.Ellipsis("…"),
								)
								if state.OnStop != nil {
									stopLbl := v090Label(lang, "island_stop_btn")
									ui.Row().Style(
										styleGhostPillBtn,
										s.Padding(s.Pad(4, 10)),
										s.Radius(999),
										s.NoShrink(true),
									).Label(stopLbl).OnClick(func() {
										if state.OnStop != nil {
											state.OnStop()
										}
									}).Children(func() {
										ui.Text(stopLbl).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary), s.NoWrap(true))
									})
								}
							})
						}
					})
				}

				// 2. Recent Tasks ("最近任务") with Replay & Undo pills.
				if hasRecent {
					if hasRoute {
						renderGlacierDivider()
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.Text(v090Label(lang, "tp_recent_tasks")).Style(
							s.FontSize(12),
							s.FontWeight(s.Semibold),
							s.TextColor(tokInkMuted),
							s.LetterSpacing(0.3),
						)
						limit := len(recents)
						if limit > 3 {
							limit = 3
						}
						replayLbl := v090Label(lang, "tp_replay")
						undoLbl := v090Label(lang, "tp_undo")
						for i := 0; i < limit; i++ {
							item := recents[i]
							ui.Row().Style(
								s.Width(s.Fill),
								s.Padding(s.Pad(5, 6)),
								s.Gap(8),
								s.Align(s.Center),
								s.Radius(8),
								s.Hover(s.Background(tokSurfaceHover)),
							).Children(func() {
								ui.Box().Style(
									s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
									s.Background(tokInkMuted),
								)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
									ui.Text(item.Prompt).Style(
										s.FontSize(CaptionFontSize),
										s.FontWeight(s.Medium),
										s.TextColor(tokInkPrimary),
										s.SingleLine(true),
										s.Ellipsis("…"),
									)
								})
								if item.TimeLabel != "" {
									ui.Text(item.TimeLabel).Style(s.FontSize(11.5), s.TextColor(tokInkMuted), s.NoWrap(true), s.NoShrink(true))
								}
								ui.Row().Style(
									styleGhostPillBtn,
									s.Padding(s.Pad(3, 9)),
									s.Radius(6),
									s.NoShrink(true),
								).Label(replayLbl + " · " + item.Prompt).OnClick(func() {
									if state.OnReplayTask != nil {
										state.OnReplayTask(item.Prompt)
									} else if state.OnSubmit != nil {
										state.OnSubmit(item.Prompt)
									}
								}).Children(func() {
									ui.Text(replayLbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
								})
								canShowUndo := i == 0 && item.CanUndo && state.OnUndoLastTask != nil && (state.ExecMode == nil || state.ExecMode.Get())
								if canShowUndo {
									ui.Row().Style(
										styleGhostPillBtn,
										s.Padding(s.Pad(3, 9)),
										s.Radius(6),
										s.NoShrink(true),
									).Label(undoLbl + " · " + item.Prompt).OnClick(func() {
										if state.OnUndoLastTask != nil {
											state.OnUndoLastTask()
										}
									}).Children(func() {
										ui.Text(undoLbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
									})
								}
							})
						}
					})
				} else if showFooter && !hasRoute && curMode != IslandModeReply {
					ui.Text(v090Label(lang, "tp_empty_recent")).Style(
						s.FontSize(CaptionFontSize),
						s.TextColor(tokInkMuted),
					)
				}

				// 3. Bottom Compact Bar: Safety Mode + Voice Toggle + All Settings.
				renderGlacierDivider()
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					if state.showExecModeBadge(true) {
						renderExecModePillBadge(state.Lang, state.ExecMode, state.ApprovalTier, func() {
							if state.OnQuickToggleExec != nil {
								state.OnQuickToggleExec()
								return
							}
							toggleSettings()
						})
					}
					ui.Dynamic(func() {
						voiceOn := state.VoiceEnabled == nil || state.VoiceEnabled.Get()
						voiceTxt := v090Label(lang, "tp_voice_on")
						if !voiceOn {
							voiceTxt = v090Label(lang, "tp_voice_off")
						}
						ui.Row().Style(
							s.Padding(s.Pad(4, 9)),
							s.Gap(5),
							s.Align(s.Center),
							s.Radius(999),
							s.Background(tokSurfaceSubtle),
							s.BorderWidth(1),
							s.BorderColor(tokBorder),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tokSurfaceHover)),
						).Label(voiceTxt).OnClick(func() {
							if state.OnToggleVoice != nil {
								state.OnToggleVoice()
							} else if state.VoiceEnabled != nil {
								state.VoiceEnabled.Set(!state.VoiceEnabled.Peek())
							}
						}).Children(func() {
							iconCol := tokInkMuted
							if voiceOn {
								iconCol = tokInkPrimary
							}
							ui.Icon(iconMic).Style(s.Width(12), s.Height(12), s.TextColor(iconCol))
							ui.Text(voiceTxt).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
						})
					})
					ui.Spacer()
					allSetLbl := v090Label(lang, "tp_all_settings")
					ui.Row().Style(
						styleTextLinkBtn,
						s.Padding(s.Pad(4, 8)),
						s.NoShrink(true),
					).Label(allSetLbl).OnClick(func() {
						if state.OnOpenControlCenter != nil {
							state.OnOpenControlCenter()
							return
						}
						toggleSettings()
					}).Children(func() {
						ui.Text(allSetLbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkMuted), s.NoWrap(true))
					})
				})
			})
		})
	})
}
