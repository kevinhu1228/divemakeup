package ui

import (
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Baseline typography constants for readable UI text across platforms.
const (
	// MinBodyFontSize is the minimum acceptable body font size for readability.
	MinBodyFontSize float32 = 13
	// CaptionFontSize is the baseline font size for muted captions and status pills
	// across theme.go and v0.7.0 surfaces; legacy dense panels migrate incrementally
	// (and styleKeycap intentionally remains 12 as the micro-keycap exception).
	CaptionFontSize float32 = 13
)

// RadiusSpec defines platform-adaptive corner radii (in DIPs) for native OS visual fidelity.
type RadiusSpec struct {
	Window  float32
	Bar     float32
	Card    float32
	Pill    float32
	Button  float32
	Segment float32
	Input   float32
}

// RadiusSpecForOS returns platform-appropriate corner radii for macOS, Windows, or Linux/other.
func RadiusSpecForOS(goos string) RadiusSpec {
	switch goos {
	case "darwin":
		return RadiusSpec{
			Window:  24,
			Bar:     22,
			Card:    16,
			Pill:    999,
			Button:  999,
			Segment: 10,
			Input:   12,
		}
	case "windows":
		return RadiusSpec{
			Window:  8,
			Bar:     12,
			Card:    8,
			Pill:    6,
			Button:  6,
			Segment: 6,
			Input:   6,
		}
	default:
		return RadiusSpec{
			Window:  14,
			Bar:     16,
			Card:    12,
			Pill:    999,
			Button:  8,
			Segment: 8,
			Input:   10,
		}
	}
}

// ActiveRadiusSpec returns the RadiusSpec matching the running OS.
func ActiveRadiusSpec() RadiusSpec {
	return RadiusSpecForOS(runtime.GOOS)
}

// PlatformBarRadius returns the active platform's floating bar corner radius.
func PlatformBarRadius() float32 { return ActiveRadiusSpec().Bar }

// PlatformCardRadius returns the active platform's card container corner radius.
func PlatformCardRadius() float32 { return ActiveRadiusSpec().Card }

// PlatformButtonRadius returns the active platform's button corner radius.
func PlatformButtonRadius() float32 { return ActiveRadiusSpec().Button }

// PlatformWindowRadius returns the active platform's window corner radius.
func PlatformWindowRadius() float32 { return ActiveRadiusSpec().Window }

// PlatformVibrancyForOS returns the honest native MyGo Vibrancy backdrop supported on goos.
// On Windows, frameless transparent popover/capsule windows use VibrancyNone because MyGo's
// VibrancyAcrylic path disables plainTransparentFrame() and causes flat gray DWM slabs and
// ghosting on DisableFocus windows. On Linux (no OS compositor vibrancy backdrop), it returns
// mygo.VibrancyNone so callers fall back cleanly to Glacier Ceramic surfaces / plugins/glass shaders.
func PlatformVibrancyForOS(goos string, popover bool) mygo.Vibrancy {
	switch goos {
	case "darwin":
		if popover {
			return mygo.VibrancyPopover
		}
		return mygo.VibrancyGlass
	case "windows":
		if popover {
			return mygo.VibrancyNone
		}
		return mygo.VibrancyMica
	default:
		return mygo.VibrancyNone
	}
}

// PlatformFloatingCornerRadius returns the native window corner radius for frameless
// transparent floating capsule/sheet windows. Windows and Linux return 0 so Windows stays
// on the pure-alpha WS_POPUP path instead of WS_CAPTION + DWMWCP_ROUND.
func PlatformFloatingCornerRadius(goos string) int {
	if goos == "darwin" {
		return int(RadiusSpecForOS(goos).Bar)
	}
	return 0
}

// ThemeMode selects the Glacier Ceramic surface polarity.
type ThemeMode string

const (
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
	ThemeSystem ThemeMode = "system"
)

// NormalizeThemeMode maps persisted or CLI strings to light, dark, or system (the Wayfinding default:
// the app follows the desk it sits on).
func NormalizeThemeMode(raw string) ThemeMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "dark":
		return ThemeDark
	case "light":
		return ThemeLight
	default:
		return ThemeSystem
	}
}

// GlacierLightTheme returns the Nordic Sculpted Ceramic light theme: matte Danish limestone ground,
// pearl-white ceramic surfaces, crisp slate ink, and gallery Klein Cobalt interactive accent.
func GlacierLightTheme() *ui.Theme {
	t := ui.LightTheme()
	t.Dark = false
	t.Background = s.Hex("#ECEAE4")
	t.Surface = s.Hex("#F8F7F4")
	t.SurfaceHover = s.Hex("#E7E4DC")
	t.SurfacePressed = s.Hex("#DDD9CF")
	t.Border = s.Hex("#D3CFC6")
	t.BorderStrong = s.Hex("#B5B0A5")
	t.Text = s.Hex("#141821")
	t.TextMuted = s.Hex("#565E6E")
	t.Accent = s.Hex("#1B5CFF")
	t.AccentHover = s.Hex("#144BE0")
	t.AccentPressed = s.Hex("#103EC0")
	t.AccentText = s.Hex("#FFFFFF")
	t.InactiveAccent = s.Hex("#8B919E")
	t.Danger = s.Hex("#B42318")
	t.Warning = s.Hex("#8A4B00")
	t.Success = s.Hex("#0F6B3E")
	t.Selection = s.RGBA(27, 92, 255, 0.22)
	t.Focus = s.Hex("#1B5CFF")
	t.FocusRingWidth = 2
	t.FocusRingOffset = 2
	t.Scrollbar = s.RGBA(20, 24, 33, 0.26)
	t.ScrollbarWidth = 6
	t.Radius = 12
	t.FontSize = 14
	return t
}

// GlacierDarkTheme returns the Obsidian Sculpted Ceramic dark theme: matte obsidian ground,
// sculpted dark slate ceramic surfaces, cool porcelain ink, and luminous Klein Cobalt accent.
func GlacierDarkTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Dark = true
	t.Background = s.Hex("#12151C")
	t.Surface = s.Hex("#1B202B")
	t.SurfaceHover = s.Hex("#232A38")
	t.SurfacePressed = s.Hex("#2B3345")
	t.Border = s.Hex("#2E3646")
	t.BorderStrong = s.Hex("#434E63")
	t.Text = s.Hex("#F2F4F8")
	t.TextMuted = s.Hex("#9AA4B6")
	t.Accent = s.Hex("#2563EB")
	t.AccentHover = s.Hex("#1D4ED8")
	t.AccentPressed = s.Hex("#1E40AF")
	t.AccentText = s.Hex("#FFFFFF")
	t.InactiveAccent = s.Hex("#6C7689")
	t.Danger = s.Hex("#FF8A80")
	t.Warning = s.Hex("#FFC14D")
	t.Success = s.Hex("#5BD69A")
	t.Selection = s.RGBA(59, 130, 246, 0.28)
	t.Focus = s.Hex("#5C96FF")
	t.FocusRingWidth = 2
	t.FocusRingOffset = 1
	t.Scrollbar = s.RGBA(242, 244, 248, 0.24)
	t.ScrollbarWidth = 6
	t.Radius = 12
	t.FontSize = 14
	return t
}

// applyGlacierTheme installs the selected theme onto ctx, preserving a fully transparent root
// background for floating windows (LiveBar / QuickInput) when transparent==true.
func applyGlacierTheme(ctx *ui.Context, mode ThemeMode, transparent bool) {
	if ctx == nil {
		return
	}
	light := GlacierLightTheme()
	dark := GlacierDarkTheme()
	if transparent {
		light.Background = s.Transparent
		dark.Background = s.Transparent
	}
	switch mode {
	case ThemeDark:
		ctx.SetTheme(dark)
	case ThemeLight:
		ctx.SetTheme(light)
	default:
		ctx.SetThemes(light, dark)
	}
}

// Nordic Sculpted Ceramic semantic tokens: matte stone/obsidian ceramic shells with subtle brushed-silver
// rim light and gallery Klein Cobalt (#1B5CFF / #2563EB) reserved for interactive focus & live execution.
var (
	tokCanvas         = s.LightDark(s.Hex("#ECEAE4"), s.Hex("#12151C"))
	tokSidebar        = s.LightDark(s.Hex("#E6E3DC"), s.Hex("#0E1117"))
	tokSurface        = s.LightDark(s.Hex("#F8F7F4"), s.Hex("#1B202B"))
	tokSurfaceSubtle  = s.LightDark(s.Hex("#EFECE6"), s.Hex("#222836"))
	tokSurfaceHover   = s.LightDark(s.Hex("#E7E4DC"), s.Hex("#283040"))
	tokBorder         = s.LightDark(s.Hex("#D3CFC6"), s.Hex("#2E3646"))
	tokBorderDivider  = s.LightDark(s.Hex("#DFDCD4"), s.Hex("#252C3A"))
	tokInkPrimary     = s.LightDark(s.Hex("#141821"), s.Hex("#F2F4F8"))
	tokInkSecondary   = s.LightDark(s.Hex("#3F4654"), s.Hex("#C4CBD8"))
	tokInkMuted       = s.LightDark(s.Hex("#565E6E"), s.Hex("#9AA4B6"))
	tokAccent         = s.LightDark(s.Hex("#1B5CFF"), s.Hex("#2563EB"))
	tokAccentStrong   = s.LightDark(s.Hex("#144BE0"), s.Hex("#1D4ED8"))
	tokAccentSoft     = s.LightDark(s.Hex("#E4ECFF"), s.RGBA(59, 130, 246, 0.20))
	tokAccentInk      = s.LightDark(s.Hex("#1243C4"), s.Hex("#93BBFF"))
	tokOnPrimary      = s.Hex("#FFFFFF")
	tokSignal         = s.LightDark(s.Hex("#1B5CFF"), s.Hex("#2563EB"))
	tokSignalInk      = s.Hex("#FFFFFF")
	tokCeramicRim     = s.LightDark(s.RGBA(255, 255, 255, 0.92), s.RGBA(255, 255, 255, 0.09))
	tokStatusOKBg     = s.LightDark(s.Hex("#E6F4EC"), s.RGBA(91, 214, 154, 0.16))
	tokStatusOKFg     = s.LightDark(s.Hex("#0F6B3E"), s.Hex("#5BD69A"))
	tokStatusWarnBg   = s.LightDark(s.Hex("#FFF3DF"), s.RGBA(255, 193, 77, 0.16))
	tokStatusWarnFg   = s.LightDark(s.Hex("#8A4B00"), s.Hex("#FFC14D"))
	tokStatusDangerBg = s.LightDark(s.Hex("#FDECEA"), s.RGBA(255, 138, 128, 0.16))
	tokStatusDangerFg = s.LightDark(s.Hex("#B42318"), s.Hex("#FF8A80"))
	tokGlassSurface   = s.LightDark(s.RGBA(248, 247, 244, 0.97), s.RGBA(27, 32, 43, 0.96))
	tokGlassTint      = s.LightDark(s.RGBA(248, 247, 244, 0.93), s.RGBA(27, 32, 43, 0.93))
	tokGlassRim       = s.LightDark(s.RGBA(255, 255, 255, 0.94), s.RGBA(255, 255, 255, 0.08))
	tokGlassOuterRim  = s.LightDark(s.RGBA(20, 24, 33, 0.11), s.RGBA(255, 255, 255, 0.10))
)

// Package-level gradients (created once per MyGo ui.Gradient identity recommendation).
var (
	gradPrimaryPill = &ui.LinearGradient{
		From:  s.Hex("#1B5CFF"),
		To:    s.Hex("#144BE0"),
		Angle: 180,
		Oklab: true,
	}
	gradPrimaryPillHover = &ui.LinearGradient{
		From:  s.Hex("#1B5CFF"),
		To:    s.Hex("#144BE0"),
		Angle: 180,
		Oklab: true,
	}
	gradMonitorSelected = &ui.LinearGradient{
		From:  s.Hex("#E6EEFF"),
		To:    s.Hex("#CCDDFC"),
		Angle: 155,
		Oklab: true,
	}
	gradMonitorNeutral = &ui.LinearGradient{
		From:  s.Hex("#F1EFEA"),
		To:    s.Hex("#E3E0D8"),
		Angle: 155,
		Oklab: true,
	}
)

// Motion tokens: one calm 160ms ease-out for state feedback, and a gentle page entrance (fade + 6px rise)
// used when the Control Center switches tabs or Onboarding advances. Pose motion is dropped automatically
// by MyGo when the OS asks for reduced motion; opacity still cross-fades in place.
var (
	motionState = ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Shadow:    true,
		Pose:      true,
	})
	motionPageEnter = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.EaseOut},
			Opacity:   true,
			Pose:      true,
		}),
		s.Enter(s.Opacity(0), s.Y(6)),
	)
)

// Shared shadow elevation tokens: sculpted ceramic cards carry a subtle top-edge cold-silver bevel
// light and soft tactile elevation; floating surfaces stay tight to keep transparent corners zero-alpha.
var (
	shadowCard = s.BoxShadow{
		X: 0, Y: 2, Blur: 6, Spread: -1,
		Color: s.LightDark(s.RGBA(20, 24, 33, 0.07), s.RGBA(0, 0, 0, 0.30)),
	}
	shadowCeramicRim = s.BoxShadow{
		X: 0, Y: 1, Blur: 0, Spread: 0,
		Color: tokCeramicRim,
		Inset: true,
	}
	shadowFloating = s.BoxShadow{
		X: 0, Y: 10, Blur: 22, Spread: -6,
		Color: s.LightDark(s.RGBA(20, 24, 33, 0.16), s.RGBA(0, 0, 0, 0.36)),
	}
	shadowCobaltGlow = s.BoxShadow{
		X: 0, Y: 0, Blur: 14, Spread: 1,
		Color: s.LightDark(s.RGBA(27, 92, 255, 0.26), s.RGBA(79, 139, 255, 0.34)),
	}
	shadowGlassRim = s.BoxShadow{
		X: 0, Y: 1, Blur: 0, Spread: 0,
		Color: tokGlassRim,
		Inset: true,
	}
	shadowPrimaryBtn = s.BoxShadow{
		X: 0, Y: 2, Blur: 8, Spread: -1,
		Color: s.LightDark(s.RGBA(27, 92, 255, 0.28), s.RGBA(0, 0, 0, 0.45)),
	}
	shadowSelected = s.BoxShadow{
		X: 0, Y: 6, Blur: 18, Spread: -6,
		Color: s.LightDark(s.RGBA(27, 92, 255, 0.18), s.RGBA(0, 0, 0, 0.48)),
	}
)

// Shared typography & structural styles. Four tiers only:
// Display 26 (page titles) · Title 16 (section & card titles) · Body 14 · Caption 13 (pills; keycaps 12).
var (
	stylePageTitle = s.Of(
		s.FontSize(26),
		s.FontWeight(s.Semibold),
		s.TextColor(tokInkPrimary),
		s.LetterSpacing(-0.6),
	)
	styleSectionTitle = s.Of(
		s.FontSize(16),
		s.FontWeight(s.Semibold),
		s.TextColor(tokInkPrimary),
		s.LetterSpacing(-0.2),
		s.Padding(s.Pad(10, 2, 0, 2)),
	)
	styleBodyLabel = s.Of(
		s.FontSize(14),
		s.FontWeight(s.Medium),
		s.TextColor(tokInkPrimary),
	)
	styleBodySub = s.Of(
		s.FontSize(14),
		s.TextColor(tokInkSecondary),
	)
	styleMutedCaption = s.Of(
		s.FontSize(CaptionFontSize),
		s.TextColor(tokInkMuted),
	)
	styleCard = s.Of(
		s.Width(s.Fill),
		s.Padding(s.Pad(20, 22)),
		s.Gap(16),
		s.Background(tokSurface),
		s.Radius(16),
		s.BorderWidth(1),
		s.BorderColor(tokBorder),
		s.Shadow(shadowCard, shadowCeramicRim),
	)
	styleHairline = s.Of(
		s.Width(s.Fill),
		s.Height(1),
		s.Background(tokBorderDivider),
	)
	stylePrimaryPillBtn = s.Of(
		s.Padding(s.Pad(9, 20)),
		s.Gap(7),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Radius(999),
		s.Background(tokAccent),
		s.TextColor(tokOnPrimary),
		s.FontSize(14),
		s.FontWeight(s.Semibold),
		s.Shadow(shadowPrimaryBtn),
		s.Cursor(s.CursorPointer),
		motionState,
		s.Hover(s.Background(tokAccentStrong)),
		s.Pressed(s.Scale(0.97)),
	)
	styleGhostPillBtn = s.Of(
		s.Padding(s.Pad(8, 16)),
		s.Gap(7),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Radius(999),
		s.Background(tokSurface),
		s.BorderWidth(1),
		s.BorderColor(tokBorder),
		s.TextColor(tokInkPrimary),
		s.FontSize(14),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		motionState,
		s.Hover(s.Background(tokSurfaceHover), s.BorderColor(s.LightDark(s.Hex("#B9B6AD"), s.Hex("#4A4F57")))),
		s.Pressed(s.Scale(0.97)),
	)
	styleDangerPillBtn = s.Of(
		s.Padding(s.Pad(8, 16)),
		s.Gap(7),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Radius(999),
		s.Background(tokStatusDangerBg),
		s.BorderWidth(1),
		s.BorderColor(s.LightDark(s.Hex("#FECACA"), s.RGBA(248, 113, 113, 0.35))),
		s.TextColor(tokStatusDangerFg),
		s.FontSize(14),
		s.FontWeight(s.Semibold),
		s.Cursor(s.CursorPointer),
		motionState,
		s.Hover(s.BorderColor(tokStatusDangerFg)),
		s.Pressed(s.Scale(0.97)),
	)
	styleTextLinkBtn = s.Of(
		s.Padding(s.Pad(7, 10)),
		s.Radius(8),
		s.Background(s.Transparent),
		s.TextColor(tokInkMuted),
		s.FontSize(14),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		motionState,
		s.Hover(s.TextColor(tokInkPrimary), s.Background(tokSurfaceHover)),
	)
	styleIconCircleBtn = s.Of(
		s.Width(36),
		s.Height(36),
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.LightDark(s.RGBA(255, 255, 255, 0.80), s.RGBA(30, 33, 37, 0.80))),
		s.BorderWidth(1),
		s.BorderColor(s.LightDark(s.RGBA(20, 20, 20, 0.10), s.RGBA(255, 255, 255, 0.10))),
		s.TextColor(tokInkSecondary),
		s.Cursor(s.CursorPointer),
		motionState,
		s.Hover(s.Background(tokSurface), s.TextColor(tokInkPrimary)),
		s.Pressed(s.Scale(0.94)),
	)
	styleKeycap = s.Of(
		s.Padding(s.Pad(4, 9)),
		s.Radius(7),
		s.Background(tokSurface),
		s.BorderWidth(1, 1, 2, 1),
		s.BorderColor(tokBorder),
		s.TextColor(tokInkSecondary),
		s.FontSize(12),
		s.FontWeight(s.Medium),
	)
)

// glacierGlassMaterial returns Dive Makeup's GPU Liquid Glass material with subtle interactive rim lighting.
func glacierGlassMaterial(interactive bool) glass.Glass {
	return glass.Glass{
		Style:       glass.Regular,
		Tint:        tokGlassTint,
		Interactive: interactive,
	}
}

// glacierIslandMaterial returns the Liquid Glass material for floating island shells (LiveBar / QuickInput).
// Prominent islands use the slightly denser ceramic surface tint with interactive hover/press rim lighting;
// secondary islands delegate to the standard calm glacierGlassMaterial.
func glacierIslandMaterial(prominent bool) glass.Glass {
	if !prominent {
		return glacierGlassMaterial(false)
	}
	return glass.Glass{
		Style:       glass.Regular,
		Tint:        tokGlassSurface,
		Interactive: true,
	}
}

// skylightIslandMaterial returns the calm Wayfinding surface glass used by the compact floating island.
func skylightIslandMaterial() glass.Glass {
	return glass.Glass{Style: glass.Regular, Tint: tokGlassSurface, Interactive: true}
}

// pictogramTone selects the monochrome Wayfinding pictogram square style.
type pictogramTone uint8

const (
	pictogramDark pictogramTone = iota
	pictogramSignal
	pictogramNeutral
)

// renderPictogramTile draws a crisp flat Terminal Wayfinding pictogram square.
func renderPictogramTile(svg *ui.SVG, size float32, tone pictogramTone) {
	if svg == nil {
		return
	}
	bg := s.LightDark(s.Hex("#141414"), s.Hex("#2B2F35"))
	fg := s.LightDark(s.Hex("#FFFFFF"), s.Hex("#F2F2EE"))
	rad := float32(8)
	if size <= 24 {
		rad = 6
	}
	switch tone {
	case pictogramSignal:
		bg = tokSignal
		fg = tokSignalInk
	case pictogramNeutral:
		bg = tokSurfaceSubtle
		fg = tokInkPrimary
	}
	iconSz := size * 0.56
	if iconSz < 12 {
		iconSz = 12
	}
	ui.Box().Style(
		s.Width(size),
		s.Height(size),
		s.Radius(rad),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(bg),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(iconSz), s.Height(iconSz), s.TextColor(fg))
	})
}

// statusTone identifies semantic status pill coloring (always paired with text + dot, never color-only).
type statusTone int

const (
	toneNeutral statusTone = iota
	toneOK
	toneWarn
	toneDanger
	toneAccent
)

// renderStatusPill paints a crisp rounded pill with a 6px dot and localized text.
func renderStatusPill(textFn func() string, toneFn func() statusTone) {
	ui.Row().Style(
		s.Padding(s.Pad(3, 10)),
		s.Gap(6),
		s.Align(s.Center),
		s.Radius(999),
		s.Background(func() s.Color {
			switch toneFn() {
			case toneOK:
				return tokStatusOKBg
			case toneWarn:
				return tokStatusWarnBg
			case toneDanger:
				return tokStatusDangerBg
			case toneAccent:
				return tokAccentSoft
			default:
				return tokSurfaceSubtle
			}
		}),
	).Children(func() {
		ui.Box().Style(
			s.Width(6),
			s.Height(6),
			s.Radius(3),
			s.Background(func() s.Color {
				switch toneFn() {
				case toneOK:
					return tokStatusOKFg
				case toneWarn:
					return tokStatusWarnFg
				case toneDanger:
					return tokStatusDangerFg
				case toneAccent:
					return tokAccent
				default:
					return tokInkMuted
				}
			}),
		)
		ui.Text(textFn).Style(
			s.FontSize(CaptionFontSize),
			s.FontWeight(s.Medium),
			s.NoWrap(true),
			s.TextColor(func() s.Color {
				switch toneFn() {
				case toneOK:
					return tokStatusOKFg
				case toneWarn:
					return tokStatusWarnFg
				case toneDanger:
					return tokStatusDangerFg
				case toneAccent:
					return tokAccentInk
				default:
					return tokInkSecondary
				}
			}),
		)
	})
}

// renderIconTile draws a soft 36x36 tinted icon badge for Settings & Onboarding rows.
func renderIconTile(svg *ui.SVG, bg, fg s.Color) {
	ui.Box().Style(
		s.Width(40),
		s.Height(40),
		s.Radius(12),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(bg),
		s.TextColor(fg),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(20), s.Height(20), s.TextColor(fg))
	})
}

// renderGlacierDivider inserts a crisp 1px subtle separator inside cards.
func renderGlacierDivider() {
	ui.Box().Style(styleHairline)
}

// renderCheckCircle draws a solid cobalt 20px circle with crisp white check mark on selected cards.
func renderCheckCircle(visible bool) {
	if !visible {
		return
	}
	ui.Box().Label("selected-check").AccessHidden(true).Style(
		s.Width(22),
		s.Height(22),
		s.Radius(11),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(tokAccent),
		s.TextColor(tokOnPrimary),
	).Children(func() {
		ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(tokOnPrimary))
	})
}

// renderFluentTile draws a sculpted Nordic ceramic icon tile with brushed silver rim.
func renderFluentTile(name string) {
	ui.Box().Style(
		s.Width(38), s.Height(38), s.Radius(11), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(tokSurfaceSubtle),
		s.BorderWidth(1),
		s.BorderColor(tokBorder),
		s.Shadow(shadowCeramicRim),
	).Children(func() {
		renderNavIconTinted(name, 19, tokAccentInk)
	})
}

// renderFluentTileCompact draws a compact 32x32 sculpted ceramic icon tile for dense 4-row permission cards.
func renderFluentTileCompact(name string) {
	ui.Box().Style(
		s.Width(32), s.Height(32), s.Radius(9), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(tokSurfaceSubtle),
		s.BorderWidth(1),
		s.BorderColor(tokBorder),
		s.Shadow(shadowCeramicRim),
	).Children(func() {
		renderNavIconTinted(name, 16, tokAccentInk)
	})
}

// bindReduceMotion applies the in-app Reduce Motion preference to the whole window (MyGo transitions,
// page entrances, scroll and list motion), on top of the desktop's own setting. Must run on the
// window's UI thread inside its View.
func bindReduceMotion(ctx *ui.Context, sig *ui.Signal[bool]) {
	if ctx == nil || sig == nil {
		return
	}
	apply := func(on bool) {
		if on {
			ctx.SetMotion(ui.MotionReduced)
		} else {
			ctx.SetMotion(ui.MotionSystem)
		}
	}
	apply(sig.Peek())
	ui.Watch(sig.Get, func(next, _ bool) { apply(next) })
}
