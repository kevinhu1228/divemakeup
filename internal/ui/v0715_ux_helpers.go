package ui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"

	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/platform/observe"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

const (
	// HoverAnchorTTL bounds the 15-second window for "hover over X" -> "click it".
	HoverAnchorTTL = 15 * time.Second
	// HoverCursorDriftMaxPx fails closed if the user manually moved the cursor > 8 px after hover.
	HoverCursorDriftMaxPx = 8.0
)

// shouldAutoPromptScreenPermission prevents repeated macOS Screen Recording prompt popups
// once RequestM1Permission has already been called and returned Denied in this session,
// while preserving the initial request on fresh installs where preflight reports "denied"
// before the app has ever been registered in System Settings.
func shouldAutoPromptScreenPermission(status string, alreadyDeniedThisSession bool) bool {
	if alreadyDeniedThisSession {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(status), "granted") &&
		!strings.EqualFold(strings.TrimSpace(status), "not_required")
}

// adjustOverlayBoundsForOS insets full-monitor overlay height by 1px on Windows so Windows 11 DWM
// never triggers mixed-DPI Multiplane Overlay (MPO) black-screen promotion.
func adjustOverlayBoundsForOS(goos string, bounds mygo.Rectangle) mygo.Rectangle {
	if strings.EqualFold(strings.TrimSpace(goos), "windows") && bounds.Height > 100 {
		bounds.Height -= 1
	}
	return bounds
}

func normalizeStandalonePhrase(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimRight(s, "。．.!！…")
	s = strings.TrimLeft(s, "/")
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(s)
}

// IsStandaloneUndoCommand matches exact standalone undo utterances across all 8 locales (0 LLM calls).
func IsStandaloneUndoCommand(raw string) bool {
	return control.IsUndoUtterance(raw)
}

// FormatUndoResultMessage formats a sanitized uiclient.UndoResult in the user's active locale.
func FormatUndoResultMessage(lang Language, res uiclient.UndoResult, err error) string {
	if err != nil {
		return v0715Label(lang, "undo_failed")
	}
	switch strings.ToLower(strings.TrimSpace(res.Status)) {
	case "undone":
		summary := sanitizeSurfaceField(res.UndoneSummary, 64)
		if summary == "" {
			return v0715Label(lang, "undo_done_generic")
		}
		return fmt.Sprintf(v0715Label(lang, "undo_done_fmt"), summary)
	case "empty":
		return v0715Label(lang, "undo_empty")
	case "irreversible", "epoch_mismatch":
		return v0715Label(lang, "undo_irreversible")
	default:
		return v0715Label(lang, "undo_failed")
	}
}

// IsBareConfirmationQuestion detects short interrogative confirmation questions (with or without '?'/'？')
// so a paused clarification stays paused instead of auto-dispatching execution (P1-6).
func IsBareConfirmationQuestion(raw string) bool {
	return control.IsInterrogativeConfirmation(raw)
}

// SpatialHint disambiguates multiple matching AX elements during "hover over X" commands.
type SpatialHint uint8

const (
	SpatialNone SpatialHint = iota
	SpatialLeft
	SpatialRight
	SpatialTop
	SpatialBottom
)

// hoverAnchor stores the last verified hover target for up to 15s ("click it").
type hoverAnchor struct {
	point           domain.Point
	cursorAfterMove domain.Point
	windowID        string
	windowPID       int
	label           string
	recordedAt      time.Time
}

// ParseHoverCommand parses pure hover phrases with optional left/right/top/bottom spatial qualifiers,
// delegating to control.MatchHoverUtterance so compound multi-step commands are never swallowed locally.
func ParseHoverCommand(raw string) (targetLabel string, spatial SpatialHint, ok bool) {
	name, sp, matched := control.MatchHoverUtterance(raw)
	if !matched {
		return "", SpatialNone, false
	}
	switch sp {
	case control.UtteranceSpatialLeft:
		return name, SpatialLeft, true
	case control.UtteranceSpatialRight:
		return name, SpatialRight, true
	case control.UtteranceSpatialTop:
		return name, SpatialTop, true
	case control.UtteranceSpatialBottom:
		return name, SpatialBottom, true
	default:
		return name, SpatialNone, true
	}
}

// ParseClickItCommand recognizes pure 15s-hover confirmation phrases ("click it", "点它", etc.).
func ParseClickItCommand(raw string) (mode string, ok bool) {
	m, matched := control.MatchDeferredClickItUtterance(raw)
	if !matched {
		return "", false
	}
	if m == "single" {
		return "left", true
	}
	return m, true
}

const hoverSpatialMinSeparationPx = 8.0

// SelectHoverTarget resolves the uniquely matching non-sensitive AX element center point, applying
// left/right/top/bottom spatial disambiguation across multiple matches and failing closed on ambiguity.
func SelectHoverTarget(elements []observe.UIElement, query string, spatial SpatialHint) (observe.UIElement, domain.Point, bool) {
	el, pt, _, ok := SelectHoverTargetDetailed(elements, query, spatial)
	return el, pt, ok
}

// SelectHoverTargetDetailed resolves the uniquely matching non-sensitive AX element center point,
// reporting ambiguous=true when multiple candidates match without a decisive spatial hint.
func SelectHoverTargetDetailed(elements []observe.UIElement, query string, spatial SpatialHint) (el observe.UIElement, pt domain.Point, ambiguous bool, ok bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || len(elements) == 0 {
		return observe.UIElement{}, domain.Point{}, false, false
	}
	type cand struct {
		el     observe.UIElement
		center domain.Point
		score  int // 2 = exact, 1 = contains
	}
	var cands []cand
	for _, el := range elements {
		if el.Sensitive || !el.Bounds.Valid() || el.Bounds.Width <= 0 || el.Bounds.Height <= 0 {
			continue
		}
		if observe.IsSensitiveAXContext(el.Role, el.Name) || observe.IsSensitiveAXContext(el.Role, el.ParentTitle) {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(el.Name))
		if name == "" {
			continue
		}
		score := 0
		if name == q {
			score = 2
		} else if strings.Contains(name, q) {
			score = 1
		}
		if score == 0 {
			continue
		}
		cx := el.Bounds.X + el.Bounds.Width/2
		cy := el.Bounds.Y + el.Bounds.Height/2
		if math.IsNaN(cx) || math.IsInf(cx, 0) || math.IsNaN(cy) || math.IsInf(cy, 0) {
			continue
		}
		cands = append(cands, cand{el: el, center: domain.Point{X: cx, Y: cy}, score: score})
	}
	if len(cands) == 0 {
		return observe.UIElement{}, domain.Point{}, false, false
	}
	bestScore := 0
	for _, c := range cands {
		if c.score > bestScore {
			bestScore = c.score
		}
	}
	filtered := cands[:0]
	for _, c := range cands {
		if c.score == bestScore {
			filtered = append(filtered, c)
		}
	}
	if len(filtered) == 1 {
		return filtered[0].el, filtered[0].center, false, true
	}
	if spatial == SpatialNone {
		return observe.UIElement{}, domain.Point{}, true, false
	}
	axisScore := func(p domain.Point) float64 {
		switch spatial {
		case SpatialLeft:
			return -p.X
		case SpatialRight:
			return p.X
		case SpatialTop:
			return -p.Y
		case SpatialBottom:
			return p.Y
		default:
			return 0
		}
	}
	bestIdx := 0
	bestAxis := axisScore(filtered[0].center)
	secondAxis := -math.MaxFloat64
	for i := 1; i < len(filtered); i++ {
		sc := axisScore(filtered[i].center)
		if sc > bestAxis {
			secondAxis = bestAxis
			bestAxis = sc
			bestIdx = i
		} else if sc > secondAxis {
			secondAxis = sc
		}
	}
	if bestAxis-secondAxis < hoverSpatialMinSeparationPx {
		return observe.UIElement{}, domain.Point{}, true, false
	}
	return filtered[bestIdx].el, filtered[bestIdx].center, false, true
}

// VerifyHoverAnchor enforces all 3 fail-closed checks before dispatching "click it":
//  1. Recorded within <= 15 seconds.
//  2. Live cursor position is available and drift <= 8.0 px from cursorAfterMove.
//  3. Live active window identity (WindowID and PID) was queried and matches anchor.
func VerifyHoverAnchor(anchor hoverAnchor, now time.Time, hasLiveCursor bool, curPt domain.Point, curWin domain.WindowIdentity) bool {
	if anchor.recordedAt.IsZero() || !hasLiveCursor {
		return false
	}
	age := now.Sub(anchor.recordedAt)
	if age < 0 || age > HoverAnchorTTL {
		return false
	}
	dx := curPt.X - anchor.cursorAfterMove.X
	dy := curPt.Y - anchor.cursorAfterMove.Y
	if math.IsNaN(dx) || math.IsNaN(dy) || math.Hypot(dx, dy) > HoverCursorDriftMaxPx {
		return false
	}
	if anchor.windowID == "" && anchor.windowPID <= 0 {
		return false
	}
	if anchor.windowID != "" && curWin.WindowID != anchor.windowID {
		return false
	}
	if anchor.windowPID > 0 && curWin.PID != anchor.windowPID {
		return false
	}
	return true
}

func formatFastMoveGoal(pt domain.Point, label, windowID string) string {
	clean := sanitizeFastLabel(label)
	win := sanitizeFastLabel(windowID)
	if win != "" {
		return fmt.Sprintf("[DIVE_FAST_MOVE x=%d y=%d win=%q label=%q]", int(math.Round(pt.X)), int(math.Round(pt.Y)), win, clean)
	}
	return fmt.Sprintf("[DIVE_FAST_MOVE x=%d y=%d label=%q]", int(math.Round(pt.X)), int(math.Round(pt.Y)), clean)
}

func sanitizeFastLabel(raw string) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsControl(r) {
			continue
		}
		if r == '"' || r == '\\' {
			r = '\''
		}
		if n >= 48 {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// practiceApprovalArmGesture tracks the safe inline 350ms-armed primary-pointer press-and-release
// gesture for the Self-Check [PRACTICE] approval modal (zero real actions, Enter/Space blocked).
type practiceApprovalArmGesture struct {
	shownAt       time.Time
	armDelay      time.Duration
	pressed       bool
	releasedReady bool
	releasedAt    time.Time
}

const defaultPracticeApprovalArmDelay = 350 * time.Millisecond

func (g *practiceApprovalArmGesture) markShown(now time.Time) {
	if g == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	g.shownAt = now
	if g.armDelay <= 0 {
		g.armDelay = defaultPracticeApprovalArmDelay
	}
	g.pressed = false
	g.releasedReady = false
	g.releasedAt = time.Time{}
}

func (g *practiceApprovalArmGesture) isArmed(now time.Time) bool {
	if g == nil || g.shownAt.IsZero() {
		return false
	}
	delay := g.armDelay
	if delay <= 0 {
		delay = defaultPracticeApprovalArmDelay
	}
	return now.Sub(g.shownAt) >= delay
}

func (g *practiceApprovalArmGesture) pressPrimary(now time.Time) bool {
	if g == nil || !g.isArmed(now) {
		g.pressed = false
		return false
	}
	g.pressed = true
	g.releasedReady = false
	return true
}

func (g *practiceApprovalArmGesture) releasePrimary(now time.Time) bool {
	if g == nil || !g.pressed || !g.isArmed(now) {
		g.pressed = false
		g.releasedReady = false
		return false
	}
	g.pressed = false
	g.releasedReady = true
	g.releasedAt = now
	return true
}

func (g *practiceApprovalArmGesture) cancel() {
	if g == nil {
		return
	}
	g.pressed = false
	g.releasedReady = false
	g.releasedAt = time.Time{}
}

func (g *practiceApprovalArmGesture) consumeConfirmed(now time.Time) bool {
	if g == nil || !g.releasedReady {
		g.cancel()
		return false
	}
	elapsed := now.Sub(g.releasedAt)
	g.cancel()
	return elapsed >= 0 && elapsed <= 250*time.Millisecond
}
