package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
)

// SelfCheckStatus represents the traffic-light readiness of one diagnostic row.
type SelfCheckStatus string

const (
	SelfCheckOK      SelfCheckStatus = "ok"
	SelfCheckWarn    SelfCheckStatus = "warn"
	SelfCheckNeutral SelfCheckStatus = "neutral"
)

// SelfCheckRow holds one localized, read-only computer readiness indicator.
type SelfCheckRow struct {
	ID     string          `json:"id"`
	Label  string          `json:"label"`
	Status SelfCheckStatus `json:"status"`
	Detail string          `json:"detail"`
}

// SelfCheckReport is the 5-row green-light computer readiness snapshot ("Check my computer").
// 100% Gate 2d compliant — zero permissionflow.Accessibility or InputMonitoring calls.
type SelfCheckReport struct {
	TimestampUTC string         `json:"timestamp_utc"`
	Rows         []SelfCheckRow `json:"rows"`
	AllOK        bool           `json:"all_ok"`
}

// SelfCheckCaptureProbeResult carries sanitized frame dimensions and latency from a 1-frame read-only probe.
type SelfCheckCaptureProbeResult struct {
	WidthPx       int
	HeightPx      int
	LatencyMS     float64
	NonBlackRatio float64
	HasBlackCheck bool
}

// SelfCheckDeps injects live read-only probes so RunSelfCheck5 works identically in production and unit tests.
type SelfCheckDeps struct {
	Lang                Language
	Perms               control.PermissionSnapshot
	CaptureProbe        func(ctx context.Context) (SelfCheckCaptureProbeResult, error)
	DisplaysFn          func(ctx context.Context) ([]domain.DisplayInfo, error)
	ActiveWindowFn      func(ctx context.Context) (domain.WindowIdentity, error)
	CursorPointFn       func() (domain.Point, bool)
	ExecModeActive      bool
	MonitorHealthy      bool
	LockdownModeEnabled bool
	VoiceEnabled        bool
	STTReady            bool
	NativeAudioMode     bool
}

func sanitizeSurfaceField(raw string, maxRunes int) string {
	var b strings.Builder
	b.Grow(min(len(raw), maxRunes))
	n := 0
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if n >= maxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func surfaceIntegrityTierLabel(lang Language, lvl domain.IntegrityLevel) string {
	switch lvl {
	case domain.IntegrityLow:
		return v0710Label(lang, "selfcheck_tier_low")
	case domain.IntegrityMedium:
		return v0710Label(lang, "selfcheck_tier_standard")
	case domain.IntegrityHigh, domain.IntegritySystem:
		return v0710Label(lang, "selfcheck_tier_elevated")
	default:
		return v0710Label(lang, "selfcheck_tier_unknown")
	}
}

// RunSelfCheck5 executes the 5-row pure read-only computer readiness self-check.
func RunSelfCheck5(ctx context.Context, deps SelfCheckDeps) SelfCheckReport {
	if ctx == nil {
		ctx = context.Background()
	}
	lang := deps.Lang
	if lang == "" {
		lang = LangEN
	}

	rows := make([]SelfCheckRow, 0, 5)

	// 1. Screen Capture
	capRow := SelfCheckRow{
		ID:    "capture",
		Label: v0710Label(lang, "selfcheck_row_capture"),
	}
	if !deps.Perms.ScreenGranted() {
		capRow.Status = SelfCheckWarn
		capRow.Detail = v0710Label(lang, "selfcheck_capture_no_perm")
	} else if deps.CaptureProbe != nil {
		t0 := time.Now()
		res, err := deps.CaptureProbe(ctx)
		if err != nil || res.WidthPx <= 0 || res.HeightPx <= 0 {
			capRow.Status = SelfCheckWarn
			capRow.Detail = v0710Label(lang, "selfcheck_capture_err")
		} else if res.HasBlackCheck && res.NonBlackRatio <= 0.001 {
			capRow.Status = SelfCheckWarn
			capRow.Detail = v091Label(lang, "selfcheck_capture_black_frame")
		} else {
			lat := res.LatencyMS
			if lat <= 0 {
				lat = float64(time.Since(t0).Microseconds()) / 1000.0
			}
			capRow.Status = SelfCheckOK
			capRow.Detail = fmt.Sprintf(v0710Label(lang, "selfcheck_capture_ok_fmt"), res.WidthPx, res.HeightPx, lat)
		}
	} else {
		capRow.Status = SelfCheckOK
		capRow.Detail = v0710Label(lang, "selfcheck_capture_perm_ok")
	}
	rows = append(rows, capRow)

	// 2. Display Topology
	dispRow := SelfCheckRow{
		ID:    "displays",
		Label: v0710Label(lang, "selfcheck_row_displays"),
	}
	if deps.DisplaysFn != nil {
		if displays, err := deps.DisplaysFn(ctx); err == nil && len(displays) > 0 {
			primary := displays[0]
			for _, d := range displays {
				if d.IsPrimary {
					primary = d
					break
				}
			}
			scale := primary.ScaleFactor
			if scale <= 0 {
				scale = 1.0
			}
			w := int(primary.LogicalBounds.Width)
			h := int(primary.LogicalBounds.Height)
			if w <= 0 || h <= 0 {
				w = int(primary.PhysicalBounds.Width)
				h = int(primary.PhysicalBounds.Height)
			}
			dispRow.Status = SelfCheckOK
			dispRow.Detail = fmt.Sprintf(v0710Label(lang, "selfcheck_displays_ok_fmt"), len(displays), w, h, scale)
		} else {
			dispRow.Status = SelfCheckWarn
			dispRow.Detail = v0710Label(lang, "selfcheck_displays_none")
		}
	} else {
		dispRow.Status = SelfCheckWarn
		dispRow.Detail = v0710Label(lang, "selfcheck_displays_none")
	}
	rows = append(rows, dispRow)

	// 3. Window Focus & Accessibility (strictly read-only metadata probe; zero AX permission calls)
	winRow := SelfCheckRow{
		ID:    "window",
		Label: v0710Label(lang, "selfcheck_row_window"),
	}
	if deps.ActiveWindowFn != nil {
		if win, err := deps.ActiveWindowFn(ctx); err == nil && (strings.TrimSpace(win.AppID) != "" || win.PID > 0 || strings.TrimSpace(win.Title) != "") {
			// NEVER surface raw window Title; expose only sanitized AppID (or pid fallback) + integrity tier.
			appLabel := sanitizeSurfaceField(win.AppID, 24)
			if appLabel == "" && win.PID > 0 {
				appLabel = fmt.Sprintf("pid:%d", win.PID)
			}
			tier := surfaceIntegrityTierLabel(lang, win.Integrity)
			if appLabel != "" {
				winRow.Detail = fmt.Sprintf(v0710Label(lang, "selfcheck_window_ok_fmt"), appLabel+" ("+tier+")")
			} else {
				winRow.Detail = fmt.Sprintf(v0710Label(lang, "selfcheck_window_ok_fmt"), tier)
			}
			winRow.Status = SelfCheckOK
			if win.IsSecureInput {
				winRow.Detail += " · " + v0711Label(lang, "selfcheck_secure_input_suffix")
				winRow.Status = SelfCheckWarn
			}
		} else if !deps.ExecModeActive {
			winRow.Status = SelfCheckNeutral
			winRow.Detail = v0710Label(lang, "selfcheck_window_readonly")
		} else {
			winRow.Status = SelfCheckWarn
			winRow.Detail = v0710Label(lang, "selfcheck_window_unavailable")
		}
	} else {
		winRow.Status = SelfCheckNeutral
		if deps.ExecModeActive {
			winRow.Status = SelfCheckOK
			winRow.Detail = v0710Label(lang, "selfcheck_window_exec_ready")
		} else {
			winRow.Detail = v0710Label(lang, "selfcheck_window_readonly")
		}
	}
	if deps.LockdownModeEnabled {
		suffix := v0711Label(lang, "selfcheck_lockdown_suffix")
		if strings.TrimSpace(winRow.Detail) != "" {
			winRow.Detail += " · " + suffix
		} else {
			winRow.Detail = suffix
		}
		if deps.ExecModeActive {
			winRow.Status = SelfCheckWarn
		}
	}
	rows = append(rows, winRow)

	// 4. Pointer/Keyboard & Takeover Monitor
	inputRow := SelfCheckRow{
		ID:    "input",
		Label: v0710Label(lang, "selfcheck_row_input"),
	}
	var curPt domain.Point
	hasCur := false
	if deps.CursorPointFn != nil {
		curPt, hasCur = deps.CursorPointFn()
	}
	switch {
	case deps.ExecModeActive && deps.MonitorHealthy:
		inputRow.Status = SelfCheckOK
		inputRow.Detail = fmt.Sprintf(v0710Label(lang, "selfcheck_input_exec_ok_fmt"), curPt.X, curPt.Y)
	case deps.ExecModeActive && !deps.MonitorHealthy:
		inputRow.Status = SelfCheckWarn
		inputRow.Detail = fmt.Sprintf(v0710Label(lang, "selfcheck_input_exec_warn_fmt"), curPt.X, curPt.Y)
	case hasCur:
		inputRow.Status = SelfCheckNeutral
		inputRow.Detail = fmt.Sprintf(v0710Label(lang, "selfcheck_input_readonly_fmt"), curPt.X, curPt.Y)
	default:
		inputRow.Status = SelfCheckNeutral
		inputRow.Detail = v0710Label(lang, "selfcheck_input_readonly")
	}
	rows = append(rows, inputRow)

	// 5. Microphone & Speech
	micRow := SelfCheckRow{
		ID:    "mic",
		Label: v0710Label(lang, "selfcheck_row_mic"),
	}
	switch {
	case !deps.VoiceEnabled:
		micRow.Status = SelfCheckNeutral
		micRow.Detail = v0710Label(lang, "selfcheck_mic_text_only")
	case deps.Perms.MicGranted() && (deps.STTReady || deps.NativeAudioMode):
		micRow.Status = SelfCheckOK
		micRow.Detail = v0710Label(lang, "selfcheck_mic_ready")
	case deps.Perms.MicGranted():
		micRow.Status = SelfCheckWarn
		micRow.Detail = v0710Label(lang, "selfcheck_mic_stt_unconfigured")
	default:
		micRow.Status = SelfCheckWarn
		micRow.Detail = v0710Label(lang, "selfcheck_mic_no_perm")
	}
	rows = append(rows, micRow)

	allOK := true
	for _, r := range rows {
		if r.Status == SelfCheckWarn {
			allOK = false
			break
		}
	}
	return SelfCheckReport{
		TimestampUTC: time.Now().UTC().Format(time.RFC3339),
		Rows:         rows,
		AllOK:        allOK,
	}
}

func selfCheckDotColor(st SelfCheckStatus) s.Color {
	switch st {
	case SelfCheckOK:
		return tokStatusOKFg
	case SelfCheckWarn:
		return tokStatusWarnFg
	default:
		return tokInkMuted
	}
}

func selfCheckStatusLabel(lang Language, st SelfCheckStatus) string {
	switch st {
	case SelfCheckOK:
		return v0710Label(lang, "selfcheck_status_ok")
	case SelfCheckWarn:
		return v0710Label(lang, "selfcheck_status_warn")
	default:
		return v0710Label(lang, "selfcheck_status_neutral")
	}
}

// SelfCheckExtra wires the 3 opt-in actions inside the 4-in-1 "Check my computer" card.
// Running "Check my computer" itself still executes ONLY the 5 local zero-network, zero-cost checks.
type SelfCheckExtra struct {
	VisionRunning      *ui.Signal[bool]
	VisionStatus       *ui.Signal[string]
	VisionTone         *ui.Signal[string] // "ok" | "warn" | "err" | ""
	CopyStatus         *ui.Signal[string]
	CopyError          *ui.Signal[bool]
	PracticeOpen       *ui.Signal[bool]
	PracticeArmed      *ui.Signal[bool]
	PracticeStatus     *ui.Signal[string]
	PracticeGesture    *practiceApprovalArmGesture
	OnTestVision       func()
	OnBuildSummary     func() string
	OnCopySummary      func(summary string) error
	OnPracticeApproval func()
}

func renderSelfCheckCard(lang Language, reportSig *ui.Signal[*SelfCheckReport], runningSig *ui.Signal[bool], rad RadiusSpec, compact bool, onRun func()) {
	renderSelfCheckCardWithActions(nil, lang, reportSig, runningSig, rad, compact, onRun, nil)
}

func renderSelfCheckCardWithActions(ctx *ui.Context, lang Language, reportSig *ui.Signal[*SelfCheckReport], runningSig *ui.Signal[bool], rad RadiusSpec, compact bool, onRun func(), extra *SelfCheckExtra) {
	pad := s.Pad(12, 16)
	rowPad := s.Pad(6, 8)
	gap := float32(6)
	titleSize := float32(14)
	labelSize := float32(13)
	detailSize := float32(12)
	if compact {
		pad = s.Pad(8, 10)
		rowPad = s.Pad(3, 6)
		gap = 3
		titleSize = 12.5
		labelSize = 12
		detailSize = 11.5
	}
	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(pad),
		s.Gap(gap),
		s.Radius(rad.Input),
		s.Background(tokSurface),
		s.BorderWidth(1),
		s.BorderColor(tokBorder),
	).Children(func() {
		ui.Dynamic(func() {
			running := runningSig != nil && runningSig.Get()
			btnLbl := v0710Label(lang, "selfcheck_btn")
			if running {
				btnLbl = v0710Label(lang, "selfcheck_checking")
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(v0710Label(lang, "selfcheck_title")).Style(s.FontSize(titleSize), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary), s.Grow(1))
				ui.Row().Style(styleGhostPillBtn, s.Padding(s.Pad(3, 9)), s.Radius(rad.Button), s.NoShrink(true)).Label(btnLbl).Disabled(running).OnClick(func() {
					if onRun != nil && !running {
						onRun()
					}
				}).Children(func() {
					ui.Text(btnLbl).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
				})
			})

			var rep *SelfCheckReport
			if reportSig != nil {
				rep = reportSig.Get()
			}
			if rep != nil && len(rep.Rows) > 0 {
				for _, row := range rep.Rows {
					r := row
					dotCol := selfCheckDotColor(r.Status)
					ui.Row().Style(
						s.Width(s.Fill),
						s.Padding(rowPad),
						s.Gap(6),
						s.Align(s.Center),
						s.Radius(6),
						s.Background(tokSurfaceSubtle),
					).Children(func() {
						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(999), s.NoShrink(true), s.Background(dotCol))
						ui.Text(r.Label).Style(s.FontSize(labelSize), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
						ui.Spacer()
						ui.Text(r.Detail).Style(s.FontSize(detailSize), s.TextColor(tokInkSecondary), s.MaxLines(1))
						if !compact {
							ui.Text(selfCheckStatusLabel(lang, r.Status)).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(dotCol), s.NoWrap(true))
						}
					})
				}
			}

			if extra == nil {
				return
			}
			// 3 opt-in actions: Test Vision, Copy Summary, Practice Approval.
			visionRunning := extra.VisionRunning != nil && extra.VisionRunning.Get()
			visionLbl := v0715Label(lang, "selfcheck_vision_btn")
			if visionRunning {
				visionLbl = v0715Label(lang, "selfcheck_vision_testing")
			}
			copyLbl := v0715Label(lang, "selfcheck_copy_summary_btn")
			practiceLbl := v0715Label(lang, "selfcheck_practice_approval_btn")

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				if extra.OnTestVision != nil {
					ui.Row().Style(styleGhostPillBtn, s.Padding(s.Pad(3, 9)), s.Radius(rad.Button), s.NoShrink(true)).Label(visionLbl).Disabled(visionRunning).OnClick(func() {
						if !visionRunning {
							extra.OnTestVision()
						}
					}).Children(func() {
						ui.Text(visionLbl).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
					})
				}
				if extra.OnBuildSummary != nil || extra.OnCopySummary != nil {
					ui.Row().Style(styleGhostPillBtn, s.Padding(s.Pad(3, 9)), s.Radius(rad.Button), s.NoShrink(true)).Label(copyLbl).OnClick(func() {
						summary := ""
						if extra.OnBuildSummary != nil {
							summary = extra.OnBuildSummary()
						} else {
							summary = FormatSanitizedSelfCheckSummary(SanitizedSupportReport{AppVersion: AppVersion}, rep)
						}
						if extra.OnCopySummary != nil {
							if err := extra.OnCopySummary(summary); err != nil {
								if extra.CopyError != nil {
									extra.CopyError.Set(true)
								}
								if extra.CopyStatus != nil {
									extra.CopyStatus.Set(v0715Label(lang, "selfcheck_copy_summary_failed"))
								}
								return
							}
							if extra.CopyError != nil {
								extra.CopyError.Set(false)
							}
							if extra.CopyStatus != nil {
								extra.CopyStatus.Set(v0715Label(lang, "selfcheck_copied_summary"))
							}
							return
						}
						if ctx == nil {
							if extra.CopyError != nil {
								extra.CopyError.Set(true)
							}
							if extra.CopyStatus != nil {
								extra.CopyStatus.Set(v0715Label(lang, "selfcheck_copy_summary_failed"))
							}
							return
						}
						// Strictly write-only ui.Context clipboard API (Gate 2d compliant).
						ctx.WriteClipboardThen(summary, func(err error) {
							if err != nil {
								if extra.CopyError != nil {
									extra.CopyError.Set(true)
								}
								if extra.CopyStatus != nil {
									extra.CopyStatus.Set(v0715Label(lang, "selfcheck_copy_summary_failed"))
								}
								return
							}
							if extra.CopyError != nil {
								extra.CopyError.Set(false)
							}
							if extra.CopyStatus != nil {
								extra.CopyStatus.Set(v0715Label(lang, "selfcheck_copied_summary"))
							}
						})
					}).Children(func() {
						ui.Text(copyLbl).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
					})
				}
				if extra.PracticeOpen != nil || extra.OnPracticeApproval != nil {
					ui.Row().Style(styleGhostPillBtn, s.Padding(s.Pad(3, 9)), s.Radius(rad.Button), s.NoShrink(true)).Label(practiceLbl).OnClick(func() {
						if extra.PracticeStatus != nil {
							extra.PracticeStatus.Set("")
						}
						if extra.PracticeGesture != nil {
							extra.PracticeGesture.markShown(time.Now())
						}
						if extra.PracticeArmed != nil {
							extra.PracticeArmed.Set(false)
						}
						if extra.PracticeOpen != nil {
							extra.PracticeOpen.Set(true)
						}
						if extra.OnPracticeApproval != nil {
							extra.OnPracticeApproval()
						}
						if extra.PracticeArmed != nil {
							go func() {
								time.Sleep(defaultPracticeApprovalArmDelay)
								if ctx != nil {
									ctx.Post(func() {
										if extra.PracticeOpen != nil && extra.PracticeOpen.Peek() {
											extra.PracticeArmed.Set(true)
										}
									})
								}
							}()
						}
					}).Children(func() {
						ui.Text(practiceLbl).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
					})
				}
			})

			// Status line(s) for Vision / Copy Summary / Practice completion.
			if extra.VisionStatus != nil {
				if vStatus := strings.TrimSpace(extra.VisionStatus.Get()); vStatus != "" {
					col := tokInkSecondary
					if extra.VisionTone != nil {
						switch extra.VisionTone.Get() {
						case "ok":
							col = tokStatusOKFg
						case "warn":
							col = tokStatusWarnFg
						case "err":
							col = tokStatusDangerFg
						}
					}
					ui.Text(vStatus).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(col))
				}
			}
			if extra.CopyStatus != nil {
				if cStatus := strings.TrimSpace(extra.CopyStatus.Get()); cStatus != "" {
					col := tokStatusOKFg
					if extra.CopyError != nil && extra.CopyError.Get() {
						col = tokStatusDangerFg
					}
					ui.Text(cStatus).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(col))
				}
			}
			if extra.PracticeStatus != nil {
				if pStatus := strings.TrimSpace(extra.PracticeStatus.Get()); pStatus != "" {
					ui.Text(pStatus).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(tokStatusOKFg))
				}
			}

			// Inline zero-write [PRACTICE] 350ms-armed primary-pointer press-and-release card.
			if extra.PracticeOpen != nil && extra.PracticeOpen.Get() {
				armed := extra.PracticeArmed != nil && extra.PracticeArmed.Get()
				if !armed && extra.PracticeGesture != nil && extra.PracticeGesture.isArmed(time.Now()) {
					armed = true
				}
				confirmLbl := v0715Label(lang, "selfcheck_practice_arming")
				confirmStyle := styleGhostPillBtn
				confirmTextCol := tokInkMuted
				if armed {
					confirmLbl = v0715Label(lang, "selfcheck_practice_confirm")
					confirmStyle = stylePrimaryPillBtn
					confirmTextCol = s.Hex("#FFFFFF")
				}
				cancelLbl := copyFor(lang).Cancel
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(s.Pad(8, 10)),
					s.Gap(6),
					s.Radius(rad.Input),
					s.Background(tokStatusWarnBg),
					s.BorderWidth(1),
					s.BorderColor(s.LightDark(s.Hex("#FDE68A"), s.RGBA(245, 158, 11, 0.38))),
				).Children(func() {
					ui.Text(v0715Label(lang, "selfcheck_practice_title")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(tokStatusWarnFg))
					ui.Text(v0715Label(lang, "selfcheck_practice_desc")).Style(s.FontSize(11.5), s.TextColor(tokInkSecondary))
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
						ui.Row().Style(styleGhostPillBtn, s.Padding(s.Pad(3, 10)), s.Radius(rad.Button)).Label(cancelLbl).OnClick(func() {
							if extra.PracticeGesture != nil {
								extra.PracticeGesture.cancel()
							}
							if extra.PracticeArmed != nil {
								extra.PracticeArmed.Set(false)
							}
							extra.PracticeOpen.Set(false)
						}).Children(func() {
							ui.Text(cancelLbl).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
						})
						// Fresh armed primary-pointer press-and-release ONLY (Enter/Space intentionally blocked).
						ui.Row().Style(confirmStyle, s.Padding(s.Pad(3, 10)), s.Radius(rad.Button)).Label(confirmLbl).OnKey(func(k ui.KeyEvent) bool {
							if k.Key == ui.KeyEnter || k.Key == ui.KeySpace {
								if extra.PracticeGesture != nil {
									extra.PracticeGesture.cancel()
								}
								return true
							}
							return false
						}).OnKeyUp(func(k ui.KeyEvent) bool {
							if k.Key == ui.KeyEnter || k.Key == ui.KeySpace {
								if extra.PracticeGesture != nil {
									extra.PracticeGesture.cancel()
								}
								return true
							}
							return false
						}).OnFocus(func(focused bool) {
							if !focused && extra.PracticeGesture != nil {
								extra.PracticeGesture.cancel()
							}
						}).OnPointer(func(ev ui.PointerEvent) {
							if extra.PracticeGesture == nil {
								return
							}
							now := time.Now()
							switch ev.Kind {
							case ui.PointerPress:
								if ev.Button == 0 {
									extra.PracticeGesture.pressPrimary(now)
								} else {
									extra.PracticeGesture.cancel()
								}
							case ui.PointerRelease:
								if ev.Button == 0 && extra.PracticeGesture.releasePrimary(now) && extra.PracticeGesture.consumeConfirmed(now) {
									if extra.PracticeArmed != nil {
										extra.PracticeArmed.Set(false)
									}
									extra.PracticeOpen.Set(false)
									if extra.PracticeStatus != nil {
										extra.PracticeStatus.Set(v0715Label(lang, "selfcheck_practice_done"))
									}
								} else {
									extra.PracticeGesture.cancel()
								}
							case ui.PointerCancel:
								extra.PracticeGesture.cancel()
							}
						}).Children(func() {
							ui.Text(confirmLbl).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(confirmTextCol), s.NoWrap(true))
						})
					})
				})
			}
		})
	})
}
