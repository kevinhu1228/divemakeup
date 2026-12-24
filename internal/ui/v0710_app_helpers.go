package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	mygoadapter "github.com/web-casa/divemakeup/internal/adapters/mygo"
	"github.com/web-casa/divemakeup/internal/buildflags"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/media/speech"
	"github.com/web-casa/divemakeup/internal/platform/observe"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/telemetry"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

func newPortalTokenStore() *observe.PortalTokenStore {
	if runtime.GOOS != "linux" {
		return nil
	}
	tokPath, err := config.DefaultPortalRestoreTokenPath()
	if err != nil || tokPath == "" {
		return nil
	}
	return &observe.PortalTokenStore{
		Load: func() (string, error) {
			return config.LoadPortalRestoreToken(tokPath)
		},
		Save: func(token string) error {
			return config.SavePortalRestoreToken(tokPath, token)
		},
		Clear: func() error {
			return config.RemovePortalRestoreToken(tokPath)
		},
	}
}

func (a *DesktopApp) currentLockedAppLabel() string {
	if a == nil {
		return ""
	}
	if v, ok := a.lockedAppLabel.Load().(string); ok {
		return v
	}
	return ""
}

func resolveSiblingLauncherExe() string {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return ""
	}
	name := "dive-launcher"
	if runtime.GOOS == "windows" {
		name = "dive-launcher.exe"
	}
	cand := filepath.Join(filepath.Dir(exe), name)
	if st, err := os.Stat(cand); err == nil && !st.IsDir() {
		return cand
	}
	return ""
}

func (a *DesktopApp) setMCPLauncherPath(path string) {
	if a == nil {
		return
	}
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || a.Settings == nil {
		return
	}
	if a.Dispatcher == nil {
		a.Settings.MCPLauncherPath = trimmed
		if a.Settings.MCPLauncherPathSig != nil {
			a.Settings.MCPLauncherPathSig.Set(trimmed)
		}
		return
	}
	a.Dispatcher.Post(WindowRoleSettings, func() {
		if a.Settings == nil {
			return
		}
		a.Settings.MCPLauncherPath = trimmed
		if a.Settings.MCPLauncherPathSig != nil && a.Settings.MCPLauncherPathSig.Peek() != trimmed {
			a.Settings.MCPLauncherPathSig.Set(trimmed)
		}
	})
}

type execTaskCostSnapshot struct {
	nanoUSD      int64
	tokens       int64
	pricedReqs   int64
	unpricedReqs int64
}

func (a *DesktopApp) foldExecTaskCost(st uiclient.ExecTaskStatus) bool {
	if a == nil {
		return false
	}
	jobID := strings.TrimSpace(st.JobID)
	if jobID == "" {
		return false
	}
	if st.CostNanoUSD <= 0 && st.CostTokens <= 0 && st.CostPricedReqs <= 0 && st.CostUnpricedReqs <= 0 {
		return false
	}
	a.execTaskCostMu.Lock()
	if a.execTaskCostByJob == nil {
		a.execTaskCostByJob = make(map[string]execTaskCostSnapshot)
	}
	prev, exists := a.execTaskCostByJob[jobID]
	var dNano, dTok, dPriced, dUnpriced int64
	if st.CostNanoUSD > prev.nanoUSD {
		dNano = st.CostNanoUSD - prev.nanoUSD
		prev.nanoUSD = st.CostNanoUSD
	}
	if st.CostTokens > prev.tokens {
		dTok = st.CostTokens - prev.tokens
		prev.tokens = st.CostTokens
	}
	if st.CostPricedReqs > prev.pricedReqs {
		dPriced = st.CostPricedReqs - prev.pricedReqs
		prev.pricedReqs = st.CostPricedReqs
	}
	if st.CostUnpricedReqs > prev.unpricedReqs {
		dUnpriced = st.CostUnpricedReqs - prev.unpricedReqs
		prev.unpricedReqs = st.CostUnpricedReqs
	}
	if !exists && len(a.execTaskCostByJob) >= 64 {
		clear(a.execTaskCostByJob)
	}
	a.execTaskCostByJob[jobID] = prev
	a.execTaskCostMu.Unlock()
	if dNano == 0 && dTok == 0 && dPriced == 0 && dUnpriced == 0 {
		return false
	}
	telemetry.DefaultSessionCostTracker().RecordRawSnapshotDelta(dNano, dTok, dPriced, dUnpriced)
	a.refreshSessionCostUI()
	return true
}

func (a *DesktopApp) refreshSessionCostUI() {
	if a == nil {
		return
	}
	if a.Dispatcher != nil && a.Settings != nil {
		costCompact := a.sessionCostCompact(a.currentLangSnapshot())
		a.Dispatcher.Post(WindowRoleSettings, func() {
			if a.Settings != nil && a.Settings.SessionCostText != nil {
				a.Settings.SessionCostText.Set(costCompact)
			}
		})
	}
	a.triggerTrayRefresh()
}

func clampIslandSizeToWorkArea(w, h int, wa domain.Rect) (int, int) {
	if w <= 0 {
		w = islandSheetCompactWidth
	}
	if h <= 0 {
		h = islandSheetBarHeight + islandSheetPadV
	}
	if !wa.Valid() {
		return w, h
	}
	const outerMargin = 16
	maxW := int(wa.Width) - outerMargin
	maxH := int(wa.Height) - outerMargin
	if maxW >= 240 && w > maxW {
		w = maxW
	}
	if maxH >= 160 && h > maxH {
		h = maxH
	}
	return w, h
}

func (a *DesktopApp) applyWindowLockState(enabled bool, appLabel string) {
	if a == nil {
		return
	}
	cleanLabel := strings.TrimSpace(appLabel)
	if !enabled {
		cleanLabel = ""
	}
	a.windowLockEnabled.Store(enabled)
	a.lockedAppLabel.Store(cleanLabel)
	if a.Dispatcher == nil {
		return
	}
	if a.LiveBar != nil {
		a.Dispatcher.Post(WindowRoleLiveBar, func() {
			if a.LiveBar == nil {
				return
			}
			if a.LiveBar.SingleWin != nil {
				a.LiveBar.SingleWin.Set(enabled)
			}
			if a.LiveBar.LockedAppLabel != nil {
				a.LiveBar.LockedAppLabel.Set(cleanLabel)
			}
		})
	}
	if a.QuickInput != nil && a.QuickInput.QuickSettings != nil {
		a.Dispatcher.Post(WindowRoleQuickInput, func() {
			if a.QuickInput == nil || a.QuickInput.QuickSettings == nil {
				return
			}
			qs := a.QuickInput.QuickSettings
			if qs.WindowLockEnabled != nil {
				qs.WindowLockEnabled.Set(enabled)
			}
			if qs.LockedAppLabel != nil {
				qs.LockedAppLabel.Set(cleanLabel)
			}
		})
	}
}

func (a *DesktopApp) toggleWindowLockWithFeedback(enabled bool) bool {
	if a == nil {
		return false
	}
	lang := a.currentLangSnapshot()
	if buildflags.DisableControlledExecution {
		a.postWindowLockHint(v0710Label(lang, "win_lock_requires_exec"))
		return false
	}
	a.ipcMu.Lock()
	lc := a.launcherClient
	a.ipcMu.Unlock()
	if lc == nil || !a.isExecModeActive() {
		a.applyWindowLockState(false, "")
		a.postWindowLockHint(v0710Label(lang, "win_lock_requires_exec"))
		return false
	}
	go func(client *uiclient.LauncherClient, want bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		st, err := client.SetWindowLock(ctx, want)
		cancel()
		curLang := a.currentLangSnapshot()
		if err != nil {
			if a.Logger != nil {
				a.Logger.Warn("set window lock failed", "enabled", want, "err", err)
			}
			a.applyWindowLockState(a.windowLockEnabled.Load(), a.currentLockedAppLabel())
			a.postWindowLockHint(v0710Label(curLang, "win_lock_requires_exec"))
			return
		}
		a.applyWindowLockState(st.WindowLockEnabled, st.LockedAppLabel)
		if st.WindowLockEnabled {
			a.postWindowLockHint(v0710Label(curLang, "win_lock_hint_on"))
		} else {
			a.postWindowLockHint(v0710Label(curLang, "win_lock_hint_off"))
		}
	}(lc, enabled)
	return true
}

func (a *DesktopApp) postWindowLockHint(msg string) {
	if a == nil || a.Dispatcher == nil || strings.TrimSpace(msg) == "" {
		return
	}
	if a.QuickInput != nil {
		a.Dispatcher.Post(WindowRoleQuickInput, func() {
			if a.QuickInput != nil && a.QuickInput.StatusHint != nil {
				a.QuickInput.StatusHint.Set(msg)
			}
		})
	}
	if a.LiveBar != nil {
		a.Dispatcher.Post(WindowRoleLiveBar, func() {
			if a.LiveBar != nil {
				a.LiveBar.SetTranscript(msg)
			}
		})
	}
}

func (a *DesktopApp) applyLauncherLocalSTT(st uiclient.LauncherState) LocalSTTSnapshot {
	a.setMCPLauncherPath(st.LauncherExePath)
	snap := LocalSTTSnapshot{
		Supported:         !buildflags.IsStoreBuild(),
		LauncherConnected: true,
	}
	if st.LocalSTT == nil {
		if a != nil && a.Core != nil {
			a.Core.SetLocalSTTRuntime("", "", nil)
		}
		return snap
	}
	ls := st.LocalSTT
	snap.Supported = ls.Supported
	snap.RuntimeInstalled = ls.RuntimeInstalled
	snap.ModelInstalled = ls.ModelInstalled
	snap.Running = ls.Running
	snap.LoopbackBaseURL = strings.TrimSpace(ls.LoopbackBaseURL)
	snap.ActiveModelID = strings.TrimSpace(ls.ActiveModelID)
	snap.LicenseSummary = strings.TrimSpace(ls.LicenseSummary)
	snap.DownloadingID = strings.TrimSpace(ls.DownloadingID)
	snap.DownloadPercent = ls.DownloadPercent
	snap.DownloadStatus = strings.TrimSpace(ls.DownloadStatus)
	snap.ErrorCode = strings.TrimSpace(ls.ErrorText)

	// Store ephemeral loopback URL + BearerToken strictly in SessionCore memory.
	// NEVER persist BearerToken to config files, ui.Signal, or logs.
	if a != nil && a.Core != nil {
		if ls.Running && snap.LoopbackBaseURL != "" {
			var tok []byte
			if ls.BearerToken != "" {
				tok = []byte(ls.BearerToken)
			}
			a.Core.SetLocalSTTRuntime(snap.LoopbackBaseURL, snap.ActiveModelID, tok)
			clear(tok)
		} else {
			a.Core.SetLocalSTTRuntime("", "", nil)
		}
	}

	if a != nil && a.Dispatcher != nil && a.Settings != nil && a.Settings.LocalSTT != nil {
		snapCopy := snap
		a.Dispatcher.Post(WindowRoleSettings, func() {
			if a.Settings != nil && a.Settings.LocalSTT != nil {
				a.Settings.LocalSTT.ApplySnapshot(snapCopy)
			}
		})
	}
	return snap
}

func (a *DesktopApp) sessionCostCompact(lang Language) string {
	unknownLbl := v0710Label(lang, "cost_unknown")
	return telemetry.DefaultSessionCostTracker().FormatCompact(unknownLbl)
}

func (a *DesktopApp) runSelfCheckAsync() {
	if a == nil {
		return
	}
	if !a.selfCheckRunning.CompareAndSwap(false, true) {
		return
	}
	setRunning := func(running bool) {
		if a.Dispatcher == nil {
			return
		}
		if a.Settings != nil {
			a.Dispatcher.Post(WindowRoleSettings, func() {
				if a.Settings != nil && a.Settings.SelfCheckRunning != nil {
					a.Settings.SelfCheckRunning.Set(running)
				}
			})
		}
		if a.QuickInput != nil && a.QuickInput.QuickSettings != nil {
			a.Dispatcher.Post(WindowRoleQuickInput, func() {
				if a.QuickInput != nil && a.QuickInput.QuickSettings != nil && a.QuickInput.QuickSettings.SelfCheckRunning != nil {
					a.QuickInput.QuickSettings.SelfCheckRunning.Set(running)
				}
			})
		}
	}
	setRunning(true)

	go func() {
		defer func() {
			a.selfCheckRunning.Store(false)
			setRunning(false)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		lang := a.currentLangSnapshot()
		perms := control.PermissionSnapshot{
			ScreenRecording: string(mygoadapter.PermissionUnknown),
			Microphone:      string(mygoadapter.PermissionUnknown),
		}
		if p, err := mygoadapter.CheckAllM1Permissions(); err == nil {
			perms = control.PermissionSnapshot{
				ScreenRecording: string(p.ScreenRecording),
				Microphone:      string(p.Microphone),
			}
		}
		cfg := config.DefaultConfig()
		if a.Core != nil {
			cfg = a.Core.Config()
		}

		nativeAudio := (cfg.Provider.Active == config.ProviderQwen ||
			cfg.Provider.Active == config.ProviderGemini ||
			cfg.Provider.Active == config.ProviderOpenAI ||
			cfg.Provider.Active == config.ProviderDoubao) &&
			cfg.Speech.EffectiveSTTProvider() != config.SpeechSTTLocalSenseVoice
		sttReady := cfg.Speech.CanTranscribeAudio()
		if cfg.Speech.EffectiveSTTProvider() == config.SpeechSTTLocalSenseVoice {
			sttReady = a.Core != nil && a.Core.LocalSTTRuntimeURL() != ""
		}

		deps := SelfCheckDeps{
			Lang:                lang,
			Perms:               perms,
			ExecModeActive:      a.isExecModeActive(),
			MonitorHealthy:      a.brokerMonitorHealthy.Load(),
			LockdownModeEnabled: a.brokerLockdownMode.Load(),
			VoiceEnabled:        cfg.Audio.MicEnabled,
			STTReady:            sttReady,
			NativeAudioMode:     nativeAudio,
			CursorPointFn: func() (domain.Point, bool) {
				if a.opts.SmokeExit {
					return domain.Point{}, false
				}
				pt := mygo.Screen.CursorScreenPoint()
				return domain.Point{X: float64(pt.X), Y: float64(pt.Y)}, true
			},
			DisplaysFn: func(dCtx context.Context) ([]domain.DisplayInfo, error) {
				if a.Core != nil && a.Core.observer != nil {
					if lister, ok := a.Core.observer.(interface {
						Displays(context.Context) ([]domain.DisplayInfo, error)
					}); ok {
						return lister.Displays(dCtx)
					}
				}
				obs := observe.New(observe.Options{PortalTokenStore: newPortalTokenStore()})
				defer obs.Close()
				return obs.Displays(dCtx)
			},
			ActiveWindowFn: func(wCtx context.Context) (domain.WindowIdentity, error) {
				if a.Core == nil {
					return domain.WindowIdentity{}, observe.ErrAXUnsupported
				}
				return a.Core.QueryActiveWindowIdentity(wCtx)
			},
		}

		if perms.ScreenGranted() && !a.opts.SmokeExit && a.Core != nil && a.Core.observer != nil {
			deps.CaptureProbe = func(pCtx context.Context) (SelfCheckCaptureProbeResult, error) {
				req := ports.CaptureRequest{
					SessionID:            "self-check",
					Epoch:                a.Epochs.Current(),
					ShareMode:            cfg.Share.DefaultShareMode,
					AuthorizedDisplayIDs: append([]string(nil), cfg.Share.AuthorizedDisplayIDs...),
					MaxLongEdgePx:        640,
					MaxEncodedBytes:      cfg.Privacy.MaxJPEGBytes,
				}
				if req.ShareMode == domain.ShareDisabled {
					req.ShareMode = domain.ShareFollowActive
				} else if req.ShareMode == domain.SharePinnedDisplay && len(req.AuthorizedDisplayIDs) == 0 {
					if resolved := a.resolveDefaultPinnedDisplayID(pCtx); resolved != "" {
						req.AuthorizedDisplayIDs = []string{resolved}
					}
				}
				t0 := time.Now()
				capCtx := pCtx
				var cancelCap context.CancelFunc
				if runtime.GOOS == "linux" {
					capCtx, cancelCap = context.WithTimeout(context.Background(), 50*time.Second)
					defer cancelCap()
				}
				out, err := a.Core.observer.CaptureDetailed(capCtx, req)
				if err != nil {
					return SelfCheckCaptureProbeResult{}, err
				}
				lat := float64(time.Since(t0).Microseconds()) / 1000.0
				w, h := 0, 0
				nonBlackRatio := 0.0
				hasBlackCheck := false
				if len(out.Snapshot.EncodedJPEG) > 0 {
					if ic, _, dErr := image.DecodeConfig(bytes.NewReader(out.Snapshot.EncodedJPEG)); dErr == nil {
						w, h = ic.Width, ic.Height
						nonBlackRatio = observe.JPEGNonBlackRatio(out.Snapshot.EncodedJPEG)
						hasBlackCheck = true
					}
				}
				if w <= 0 || h <= 0 {
					w = int(out.Snapshot.Layout.EncodedSize.Width)
					h = int(out.Snapshot.Layout.EncodedSize.Height)
				}
				return SelfCheckCaptureProbeResult{
					WidthPx:       w,
					HeightPx:      h,
					LatencyMS:     lat,
					NonBlackRatio: nonBlackRatio,
					HasBlackCheck: hasBlackCheck,
				}, nil
			}
		}

		rep := RunSelfCheck5(ctx, deps)
		repCopy := rep
		if a.Dispatcher != nil {
			if a.Settings != nil {
				a.Dispatcher.Post(WindowRoleSettings, func() {
					if a.Settings != nil && a.Settings.SelfCheckReport != nil {
						a.Settings.SelfCheckReport.Set(&repCopy)
					}
				})
			}
			if a.QuickInput != nil && a.QuickInput.QuickSettings != nil {
				a.Dispatcher.Post(WindowRoleQuickInput, func() {
					if a.QuickInput != nil && a.QuickInput.QuickSettings != nil && a.QuickInput.QuickSettings.SelfCheckReport != nil {
						a.QuickInput.QuickSettings.SelfCheckReport.Set(&repCopy)
					}
				})
			}
		}
	}()
}

const (
	retryDraftPending       int32 = 0
	retryDraftUIClaimed     int32 = 1
	retryDraftCallerAborted int32 = 2
)

func cleanupClaimedRetryDraft(disp *UIDispatcher, st *SettingsState, draftCh <-chan settingsRetryDraft) {
	d := <-draftCh
	zeroStagedKeys(d.stagedKeys)
	if !d.hasDraft || d.validationErr != "" {
		return
	}
	if disp != nil && st != nil {
		disp.Post(WindowRoleSettings, func() {
			if st.saveGen.Load() == d.saveGen && st.Saving != nil {
				st.Saving.Set(false)
			}
		})
	}
}

// retryLiveSessionWithDraftSync runs off the UI main thread (e.g. inside sessionActionWorker).
// When the Control Center Settings window is open and has unsaved session-affecting edits or key
// drafts, it validates, stages, commits config + keys using the exact same transactional order as
// Save Changes, updates Settings UI state, and only then invokes StartLiveSession.
func (a *DesktopApp) retryLiveSessionWithDraftSync(ctx context.Context, focusSettings func()) error {
	if a == nil || a.Core == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.settingsVisible.Load() && a.Settings != nil {
		savedCfg := a.Core.Config()
		var draft settingsRetryDraft
		if a.Dispatcher == nil {
			if focusSettings != nil {
				focusSettings()
			}
			return ErrReauthInProgress
		}
		var state atomic.Int32
		draftCh := make(chan settingsRetryDraft, 1)
		a.Dispatcher.Post(WindowRoleSettings, func() {
			if !state.CompareAndSwap(retryDraftPending, retryDraftUIClaimed) {
				return
			}
			draftCh <- collectSettingsDraftForRetry(a.Settings, savedCfg)
		})
		timer := time.NewTimer(2 * time.Second)
		select {
		case draft = <-draftCh:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			if state.CompareAndSwap(retryDraftPending, retryDraftCallerAborted) {
				if focusSettings != nil {
					focusSettings()
				}
				return ctx.Err()
			}
			go cleanupClaimedRetryDraft(a.Dispatcher, a.Settings, draftCh)
			if focusSettings != nil {
				focusSettings()
			}
			return ctx.Err()
		case <-timer.C:
			if state.CompareAndSwap(retryDraftPending, retryDraftCallerAborted) {
				if focusSettings != nil {
					focusSettings()
				}
				return ErrReauthInProgress
			}
			go cleanupClaimedRetryDraft(a.Dispatcher, a.Settings, draftCh)
			if focusSettings != nil {
				focusSettings()
			}
			return ErrReauthInProgress
		}
		if draft.hasDraft {
			if draft.validationErr != "" {
				if focusSettings != nil {
					focusSettings()
				}
				return config.ErrInvalidConfig
			}
			defer zeroStagedKeys(draft.stagedKeys)
			if err := ctx.Err(); err != nil {
				a.Dispatcher.Post(WindowRoleSettings, func() {
					if a.Settings != nil && a.Settings.saveGen.Load() == draft.saveGen && a.Settings.Saving != nil {
						a.Settings.Saving.Set(false)
					}
				})
				if focusSettings != nil {
					focusSettings()
				}
				return err
			}
			clearedHosts := make(map[config.SecretKey]string, len(draft.staleHosts))
			var saveErr error
			if a.Settings.OnClearKey != nil {
				for _, sk := range hostBoundSecretSlotOrder {
					newOrigin, ok := draft.staleHosts[sk]
					if !ok {
						continue
					}
					if err := a.Settings.OnClearKey(sk); err != nil {
						saveErr = err
						break
					}
					clearedHosts[sk] = newOrigin
				}
			} else {
				for sk, newOrigin := range draft.staleHosts {
					clearedHosts[sk] = newOrigin
				}
			}
			cfgCommitted := false
			if saveErr == nil {
				if a.Settings.OnSaveConfig != nil {
					saveErr = a.Settings.OnSaveConfig(draft.cfg)
				} else {
					_, _, saveErr = a.Core.SaveConfig(draft.cfg)
				}
				cfgCommitted = saveErr == nil
			}
			savedKeys := make([]savedKeyCommit, 0, len(draft.stagedKeys))
			if saveErr == nil {
				for _, entry := range draft.stagedKeys {
					var kErr error
					if a.Settings.OnSaveKey != nil {
						kErr = a.Settings.OnSaveKey(entry.Key, entry.Raw)
					} else {
						kErr = a.Core.SaveAPIKey(entry.Key, entry.Raw)
					}
					if kErr != nil {
						saveErr = kErr
						break
					}
					savedKeys = append(savedKeys, savedKeyCommit{Key: entry.Key, Digest: entry.Digest})
				}
			}
			draftCopy := draft
			draftCopy.stagedKeys = nil
			uiDone := make(chan struct{})
			a.Dispatcher.Post(WindowRoleSettings, func() {
				defer close(uiDone)
				applySettingsRetryCommitUI(a.Settings, draftCopy, clearedHosts, savedKeys, cfgCommitted, saveErr)
			})
			uiTimer := time.NewTimer(2 * time.Second)
			select {
			case <-uiDone:
				uiTimer.Stop()
			case <-ctx.Done():
				uiTimer.Stop()
				if saveErr != nil {
					if focusSettings != nil {
						focusSettings()
					}
					return saveErr
				}
				return ctx.Err()
			case <-uiTimer.C:
				if saveErr != nil {
					if focusSettings != nil {
						focusSettings()
					}
					return saveErr
				}
				return ErrReauthInProgress
			}
			if saveErr != nil {
				if focusSettings != nil {
					focusSettings()
				}
				return saveErr
			}
		}
	}
	return a.Core.StartLiveSession(ctx)
}

func (a *DesktopApp) refreshMicDevicesAsync() {
	if a == nil || a.opts.SmokeExit || a.Settings == nil {
		return
	}
	go func() {
		mics, err := mygoadapter.ListMicrophones(nil)
		if err != nil {
			if a.Logger != nil {
				a.Logger.Warn("enumerate microphones failed", "err", err)
			}
			return
		}
		choices := make([]MicDeviceChoice, 0, len(mics))
		for _, m := range mics {
			if config.IsForbiddenAudioDeviceID(m.ID) {
				continue
			}
			choices = append(choices, MicDeviceChoice{ID: m.ID, Name: m.Name})
		}
		if a.Dispatcher != nil {
			a.Dispatcher.Post(WindowRoleSettings, func() {
				if a.Settings != nil && a.Settings.MicDevices != nil {
					cp := choices
					a.Settings.MicDevices.Set(&cp)
				}
			})
		}
	}()
}

func (a *DesktopApp) runMicTestAsync() {
	if a == nil || a.opts.SmokeExit {
		return
	}
	if !a.micTestRunning.CompareAndSwap(false, true) {
		return
	}
	postState := func(running bool, level float32, status, tone string, updateMsg bool) {
		if a.Dispatcher == nil {
			return
		}
		if a.Settings != nil {
			a.Dispatcher.Post(WindowRoleSettings, func() {
				if a.Settings == nil {
					return
				}
				if a.Settings.MicTestRunning != nil {
					a.Settings.MicTestRunning.Set(running)
				}
				if a.Settings.MicTestLevel != nil {
					a.Settings.MicTestLevel.Set(level)
				}
				if updateMsg {
					if a.Settings.MicTestStatus != nil {
						a.Settings.MicTestStatus.Set(status)
					}
					if a.Settings.MicTestTone != nil {
						a.Settings.MicTestTone.Set(tone)
					}
				}
			})
		}
		if a.QuickInput != nil && a.QuickInput.QuickSettings != nil {
			a.Dispatcher.Post(WindowRoleQuickInput, func() {
				if a.QuickInput == nil || a.QuickInput.QuickSettings == nil {
					return
				}
				qs := a.QuickInput.QuickSettings
				if qs.MicTestRunning != nil {
					qs.MicTestRunning.Set(running)
				}
				if qs.MicTestLevel != nil {
					qs.MicTestLevel.Set(level)
				}
				if updateMsg {
					if qs.MicTestStatus != nil {
						qs.MicTestStatus.Set(status)
					}
					if qs.MicTestTone != nil {
						qs.MicTestTone.Set(tone)
					}
				}
			})
		}
	}
	devID := ""
	if a.Core != nil {
		devID = strings.TrimSpace(a.Core.Config().Audio.MicDeviceID)
	}
	if a.Settings != nil && a.Settings.MicDeviceID != nil {
		if d := strings.TrimSpace(a.Settings.MicDeviceID.Peek()); d != "" {
			devID = d
		}
	}
	if config.IsForbiddenAudioDeviceID(devID) {
		devID = ""
	}
	postState(true, 0, "", "", true)

	go func(targetID string) {
		defer a.micTestRunning.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), mygoadapter.DefaultMicProbeDuration+2*time.Second)
		defer cancel()
		var lastPost atomic.Int64
		onLevel := func(rms float64) {
			nowNs := time.Now().UnixNano()
			prev := lastPost.Load()
			if nowNs-prev < int64(60*time.Millisecond) {
				return
			}
			if lastPost.CompareAndSwap(prev, nowNs) {
				postState(true, float32(rms), "", "", false)
			}
		}
		res, err := mygoadapter.ProbeMicrophoneLocal(ctx, targetID, mygoadapter.DefaultMicProbeDuration, nil, onLevel)
		if err != nil && targetID != "" && !config.IsForbiddenAudioDeviceID(targetID) {
			// Fallback to OS default microphone if the saved USB/Bluetooth mic was unplugged.
			res, err = mygoadapter.ProbeMicrophoneLocal(ctx, "", mygoadapter.DefaultMicProbeDuration, nil, onLevel)
		}
		lang := a.currentLangSnapshot()
		if err != nil {
			postState(false, 0, v0715Label(lang, "mic_test_failed"), "err", true)
			return
		}
		switch {
		case res.Silent:
			postState(false, float32(res.PeakRMS), v0715Label(lang, "mic_test_silent"), "warn", true)
		case res.LowVolume:
			postState(false, float32(res.PeakRMS), v0715Label(lang, "mic_test_low_volume"), "warn", true)
		default:
			postState(false, float32(res.PeakRMS), v0715Label(lang, "mic_test_ok"), "ok", true)
		}
	}(devID)
}

func (a *DesktopApp) runVisionProbeAsync() {
	if a == nil || a.Core == nil {
		return
	}
	if !a.visionProbeRunning.CompareAndSwap(false, true) {
		return
	}
	postVision := func(running bool, status, tone string) {
		if a.Dispatcher == nil {
			return
		}
		if a.Settings != nil && a.Settings.SelfCheckExtra != nil {
			a.Dispatcher.Post(WindowRoleSettings, func() {
				if a.Settings == nil || a.Settings.SelfCheckExtra == nil {
					return
				}
				ex := a.Settings.SelfCheckExtra
				if ex.VisionRunning != nil {
					ex.VisionRunning.Set(running)
				}
				if ex.VisionStatus != nil {
					ex.VisionStatus.Set(status)
				}
				if ex.VisionTone != nil {
					ex.VisionTone.Set(tone)
				}
			})
		}
		if a.QuickInput != nil && a.QuickInput.QuickSettings != nil && a.QuickInput.QuickSettings.SelfCheckExtra != nil {
			a.Dispatcher.Post(WindowRoleQuickInput, func() {
				if a.QuickInput == nil || a.QuickInput.QuickSettings == nil || a.QuickInput.QuickSettings.SelfCheckExtra == nil {
					return
				}
				ex := a.QuickInput.QuickSettings.SelfCheckExtra
				if ex.VisionRunning != nil {
					ex.VisionRunning.Set(running)
				}
				if ex.VisionStatus != nil {
					ex.VisionStatus.Set(status)
				}
				if ex.VisionTone != nil {
					ex.VisionTone.Set(tone)
				}
			})
		}
	}
	postVision(true, "", "")
	go func() {
		defer a.visionProbeRunning.Store(false)
		cfg := a.Core.Config()
		res := a.Core.RunSyntheticVisionProbe(context.Background(), cfg, nil)
		lang := a.currentLangSnapshot()
		switch res.Outcome {
		case VisionProbeOK:
			postVision(false, fmt.Sprintf(v0715Label(lang, "selfcheck_vision_ok_fmt"), res.LatencyMS), "ok")
		case VisionProbeTextOnlyUnsupported:
			postVision(false, v0715Label(lang, "selfcheck_vision_text_only"), "warn")
		case VisionProbeUnconfigured:
			postVision(false, v0715Label(lang, "selfcheck_vision_unconfigured"), "warn")
		default:
			postVision(false, v0715Label(lang, "selfcheck_vision_failed"), "err")
		}
	}()
}

func (a *DesktopApp) buildSelfCheckSummary() string {
	if a == nil {
		return FormatSanitizedSelfCheckSummary(SanitizedSupportReport{AppVersion: AppVersion}, nil)
	}
	cfg := config.DefaultConfig()
	if a.Core != nil {
		cfg = a.Core.Config()
	}
	perms := control.PermissionSnapshot{
		ScreenRecording: "unknown",
		Microphone:      "unknown",
	}
	if v, ok := a.lastPerms.Load().(control.PermissionSnapshot); ok {
		perms = v
	}
	dispCount := 0
	a.lastDisplaysMu.RLock()
	dispCount = len(a.lastDisplays)
	a.lastDisplaysMu.RUnlock()
	rep := BuildSanitizedSupportReport(cfg, perms, dispCount, nil, nil)
	if a.Core != nil {
		rep.SetLastSafetyPauseReason(a.Core.LastSafetyPauseReason())
	}
	var sc *SelfCheckReport
	if a.Settings != nil && a.Settings.SelfCheckReport != nil {
		sc = a.Settings.SelfCheckReport.Peek()
	}
	return FormatSanitizedSelfCheckSummary(rep, sc)
}

func (a *DesktopApp) startPracticeApprovalAsync() {
	if a == nil {
		return
	}
	a.ipcMu.Lock()
	lc := a.launcherClient
	a.ipcMu.Unlock()
	if lc == nil {
		return
	}
	go func(client *uiclient.LauncherClient) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := client.PracticeApproval(ctx); err != nil && a.Logger != nil {
			a.Logger.Debug("launcher practice approval skipped or failed", "err", err)
		}
	}(lc)
}

func (a *DesktopApp) resetMacOSTCCAsync(target string, onDone func()) {
	if a == nil {
		return
	}
	cleanTarget := strings.ToLower(strings.TrimSpace(target))
	if cleanTarget != "accessibility" && cleanTarget != "screen_recording" {
		return
	}
	a.ipcMu.Lock()
	lc := a.launcherClient
	a.ipcMu.Unlock()
	postMsg := func(msg string) {
		if a.Dispatcher == nil || a.Settings == nil {
			return
		}
		a.Dispatcher.Post(WindowRoleSettings, func() {
			if a.Settings != nil && a.Settings.PermStatusMsg != nil {
				a.Settings.PermStatusMsg.Set(msg)
			}
		})
	}
	if lc == nil {
		postMsg(v0715Label(a.currentLangSnapshot(), "macos_tcc_reset_failed"))
		return
	}
	go func(client *uiclient.LauncherClient, tgt string) {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err := client.ResetMacOSTCCPermission(ctx, tgt)
		cancel()
		lang := a.currentLangSnapshot()
		if err != nil {
			if a.Logger != nil {
				a.Logger.Warn("reset macOS TCC permission failed", "target", tgt, "err", err)
			}
			postMsg(v0715Label(lang, "macos_tcc_reset_failed"))
			return
		}
		if tgt == "screen_recording" {
			a.screenPermDeniedNoAutoPrompt.Store(false)
		}
		postMsg(v0715Label(lang, "macos_tcc_reset_ok"))
		if onDone != nil {
			onDone()
		}
	}(lc, cleanTarget)
}

func (a *DesktopApp) setVoiceRetryUI(available bool) {
	if a == nil || a.Dispatcher == nil {
		return
	}
	if a.QuickInput != nil {
		a.Dispatcher.Post(WindowRoleQuickInput, func() {
			if a.QuickInput != nil && a.QuickInput.HasRetryableVoice != nil {
				a.QuickInput.HasRetryableVoice.Set(available)
			}
		})
	}
	if a.LiveBar != nil {
		a.Dispatcher.Post(WindowRoleLiveBar, func() {
			if a.LiveBar != nil && a.LiveBar.HasRetryableVoice != nil {
				a.LiveBar.HasRetryableVoice.Set(available)
			}
		})
	}
}

func (a *DesktopApp) retryLastVoiceTakeAsync() {
	if a == nil || a.Core == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, submitted, err := a.Core.RetryLastVoiceTake(ctx)
		if !submitted && err == nil {
			lang := a.currentLangSnapshot()
			a.postWindowLockHint(v0715Label(lang, "voice_retry_expired"))
			return
		}
		if err != nil && a.Logger != nil {
			a.Logger.Warn("retry last voice take failed", "err", err)
		}
	}()
}

func (a *DesktopApp) getLiveCursorPoint() (domain.Point, bool) {
	if a == nil {
		return domain.Point{}, false
	}
	a.cursorPointMu.RLock()
	fn := a.cursorPointFn
	a.cursorPointMu.RUnlock()
	if fn != nil {
		return fn()
	}
	if a.opts.SmokeExit {
		return domain.Point{}, false
	}
	pt := mygo.Screen.CursorScreenPoint()
	return domain.Point{X: float64(pt.X), Y: float64(pt.Y)}, true
}

func (a *DesktopApp) handleUndoCommandAsync() {
	if a == nil {
		return
	}
	lang := a.currentLangSnapshot()
	a.ipcMu.Lock()
	lc := a.launcherClient
	a.ipcMu.Unlock()
	if lc == nil {
		a.postWindowLockHint(v0715Label(lang, "undo_requires_exec"))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	res, err := lc.UndoLastAction(ctx)
	cancel()
	msg := FormatUndoResultMessage(a.currentLangSnapshot(), res, err)
	a.postWindowLockHint(msg)
}

func (a *DesktopApp) handleHoverCommandAsync(targetLabel string, spatial SpatialHint) {
	if a == nil || a.Core == nil {
		return
	}
	lang := a.currentLangSnapshot()
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	win, snap, err := a.Core.QueryActiveWindowElements(ctx)
	cancel()
	if err != nil {
		a.postWindowLockHint(fmt.Sprintf(v0715Label(lang, "hover_not_found_fmt"), targetLabel))
		return
	}
	el, center, ambiguous, ok := SelectHoverTargetDetailed(snap.Elements, targetLabel, spatial)
	if !ok {
		if ambiguous {
			a.postWindowLockHint(fmt.Sprintf(v0715Label(lang, "hover_ambiguous_fmt"), targetLabel))
		} else {
			a.postWindowLockHint(fmt.Sprintf(v0715Label(lang, "hover_not_found_fmt"), targetLabel))
		}
		return
	}
	goal := formatFastMoveGoal(center, el.Name, win.WindowID)
	_, err = a.submitControlledExecTaskWithOrigin(context.Background(), goal, nil, "")
	if err != nil {
		if a.Logger != nil {
			a.Logger.Warn("hover fast-move dispatch failed", "err", err)
		}
		return
	}
	expectedCursorPt := domain.Point{
		X: math.Round(center.X),
		Y: math.Round(center.Y),
	}
	a.hoverMu.Lock()
	a.hoverAnchor = hoverAnchor{
		point:           center,
		cursorAfterMove: expectedCursorPt,
		windowID:        win.WindowID,
		windowPID:       win.PID,
		label:           sanitizeFastLabel(el.Name),
		recordedAt:      time.Now(),
	}
	a.hoverMu.Unlock()
	a.postWindowLockHint(fmt.Sprintf(v0715Label(lang, "hover_done_fmt"), sanitizeFastLabel(el.Name)))
}

func (a *DesktopApp) peekClarifyInterrogativeGuard(userInput string) (blocked bool, hint string) {
	if a == nil || !IsBareConfirmationQuestion(userInput) {
		return false, ""
	}
	a.execClarifyMu.Lock()
	question := a.execClarifyQuestion
	askedAt := a.execClarifyAt
	a.execClarifyMu.Unlock()
	if question == "" {
		return false, ""
	}
	if !askedAt.IsZero() && time.Since(askedAt) > execClarifyExpiry {
		return false, ""
	}
	return true, v0715Label(a.currentLangSnapshot(), "clarify_question_kept_paused")
}

func (a *DesktopApp) ensureSTTCoalescer() *speech.SegmentCoalescer {
	a.sttCoalesceMu.Lock()
	defer a.sttCoalesceMu.Unlock()
	if a.sttCoalescer == nil {
		win := a.sttCoalesceWindow
		if win <= 0 {
			win = speech.DefaultCoalescePauseWindow
		}
		a.sttCoalescer = speech.NewSegmentCoalescer(speech.CoalescerConfig{
			MaxSegments: speech.DefaultCoalesceMaxSegments,
			PauseWindow: win,
		})
	}
	return a.sttCoalescer
}

func (a *DesktopApp) shouldUseLocalSTTCoalescer() bool {
	if a == nil {
		return false
	}
	if a.forceSTTCoalescer.Load() {
		return true
	}
	if a.Core == nil {
		return false
	}
	return a.Core.Config().Speech.EffectiveSTTProvider() == config.SpeechSTTLocalSenseVoice
}

func (a *DesktopApp) resetSTTCoalescer() {
	if a == nil {
		return
	}
	a.sttCoalesceMu.Lock()
	a.sttCoalesceGen++
	tm := a.sttCoalesceTimer
	a.sttCoalesceTimer = nil
	c := a.sttCoalescer
	a.sttCoalesceEpoch = 0
	a.sttCoalesceTurnID = ""
	a.sttCoalesceCancelGen = 0
	a.sttCoalesceMu.Unlock()
	if tm != nil {
		tm.Stop()
	}
	if c != nil {
		c.Reset()
	}
}

func (a *DesktopApp) setLocalSTTInFlight(inFlight bool) {
	if a == nil {
		return
	}
	if !a.shouldUseLocalSTTCoalescer() {
		return
	}
	c := a.ensureSTTCoalescer()
	if inFlight {
		c.BeginInFlight()
		return
	}
	c.EndInFlight()
}

func (a *DesktopApp) isCurrentSTTCoalesceGen(gen uint64) bool {
	if a == nil {
		return false
	}
	a.sttCoalesceMu.Lock()
	ok := a.sttCoalesceGen == gen
	a.sttCoalesceMu.Unlock()
	return ok
}

func (a *DesktopApp) queueCoalescedLocalSTTTranscript(
	ep uint64,
	turnID, text string,
	dispatchFn func(ep uint64, turnID, merged string, sttGen, cancelGen uint64),
) {
	c := a.ensureSTTCoalescer()
	now := time.Now()
	enqueuedCancelGen := a.currentExecVoiceCancelGen()

	a.sttCoalesceMu.Lock()
	prevTimer := a.sttCoalesceTimer
	if prevTimer != nil {
		prevTimer.Stop()
		a.sttCoalesceTimer = nil
	}
	prevEpoch := a.sttCoalesceEpoch
	prevTurnID := a.sttCoalesceTurnID
	prevCancelGen := a.sttCoalesceCancelGen
	if prevCancelGen == 0 {
		prevCancelGen = enqueuedCancelGen
	}

	ready, pending := c.Add(text, now, false)
	a.sttCoalesceGen++
	myGen := a.sttCoalesceGen

	readyEpoch := ep
	readyTurnID := turnID
	readyCancelGen := enqueuedCancelGen
	if ready != "" && pending > 0 && prevEpoch != 0 {
		// ready came from a prior buffered batch expiring when this new segment arrived;
		// preserve the prior batch's provenance while stamping the new buffered batch with (ep, turnID).
		readyEpoch = prevEpoch
		readyTurnID = prevTurnID
		readyCancelGen = prevCancelGen
	}

	if pending > 0 {
		a.sttCoalesceEpoch = ep
		a.sttCoalesceTurnID = turnID
		a.sttCoalesceCancelGen = enqueuedCancelGen
		win := c.PauseWindow()
		var scheduleFlush func()
		scheduleFlush = func() {
			a.sttCoalesceTimer = time.AfterFunc(win, func() {
				a.sttCoalesceMu.Lock()
				if a.sttCoalesceGen != myGen {
					a.sttCoalesceMu.Unlock()
					return
				}
				merged, flushed := c.FlushExpired(time.Now())
				if !flushed {
					if c.Pending() > 0 {
						scheduleFlush()
					} else {
						a.sttCoalesceTimer = nil
					}
					a.sttCoalesceMu.Unlock()
					return
				}
				a.sttCoalesceTimer = nil
				epOut := a.sttCoalesceEpoch
				tidOut := a.sttCoalesceTurnID
				cGenOut := a.sttCoalesceCancelGen
				a.sttCoalesceEpoch = 0
				a.sttCoalesceTurnID = ""
				a.sttCoalesceCancelGen = 0
				a.sttCoalesceMu.Unlock()
				if merged != "" && dispatchFn != nil && a.isCurrentSTTCoalesceGen(myGen) {
					dispatchFn(epOut, tidOut, merged, myGen, cGenOut)
				}
			})
		}
		scheduleFlush()
	} else {
		a.sttCoalesceEpoch = 0
		a.sttCoalesceTurnID = ""
		a.sttCoalesceCancelGen = 0
	}
	a.sttCoalesceMu.Unlock()
	if ready != "" && dispatchFn != nil && a.isCurrentSTTCoalesceGen(myGen) {
		dispatchFn(readyEpoch, readyTurnID, ready, myGen, readyCancelGen)
	}
}
