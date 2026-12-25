package ui

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/media"
	"github.com/web-casa/divemakeup/internal/telemetry"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

func newV092OvernightUITestApp(t *testing.T, lang Language, timeout time.Duration) (*DesktopApp, *LiveBarState, *QuickInputState, func()) {
	t.Helper()
	disp := NewUIDispatcher()
	langSig := mygoui.NewSignal(lang)
	lb := NewCompactLiveBarStateWithLang(langSig, 1)
	lb.OnContext = func(ctx *mygoui.Context) {
		disp.RegisterContext(WindowRoleLiveBar, ctx)
	}
	qi := NewQuickInputStateWithLang(langSig)
	qi.OnContext = func(ctx *mygoui.Context) {
		disp.RegisterContext(WindowRoleQuickInput, ctx)
	}
	ttLB := mygoui.NewTester(func() { RenderLiveBar(lb) }, liveBarCompactWidth, liveBarCompactHeight)
	ttQI := mygoui.NewTester(func() { RenderQuickInput(qi) }, 368, 560)
	t.Cleanup(func() {
		ttLB.Close()
		ttQI.Close()
		disp.Close()
	})
	pump := func() {
		ttLB.Frame()
		ttQI.Frame()
	}
	pump()
	app := &DesktopApp{
		LiveBar:               lb,
		QuickInput:            qi,
		Dispatcher:            disp,
		Epochs:                domain.NewEpochController(),
		voiceReplyWaitTimeout: timeout,
		slowConn: telemetry.NewSlowConnectionDetector(telemetry.SlowConnectionConfig{
			SlowThreshold:     20 * time.Millisecond,
			NormalThreshold:   5 * time.Millisecond,
			InFlightThreshold: 10 * time.Millisecond,
			EnterCount:        1,
			ExitCount:         1,
		}),
	}
	app.lastLang.Store(lang)
	return app, lb, qi, pump
}

func TestV092Overnight_VoiceReplyTimeoutRestoresDraftWithoutOverwrite(t *testing.T) {
	wantHint := v092Label(LangZH, "voice_reply_timeout_draft_restored")

	t.Run("restores_to_empty_draft_and_shows_hint", func(t *testing.T) {
		app, lb, qi, pump := newV092OvernightUITestApp(t, LangZH, 40*time.Millisecond)
		lb.VoiceTranscribing.Set(true)
		lb.SlowConnection.Set(true)
		pump()

		app.handleUserTranscript(1, "turn-timeout-1", "帮我把右上角导出按钮点开")
		pump()

		deadline := time.Now().Add(800 * time.Millisecond)
		for time.Now().Before(deadline) {
			pump()
			if qi.Draft.Get() != "" && !lb.AwaitingReply.Get() {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := qi.Draft.Get(); got != "帮我把右上角导出按钮点开" {
			t.Fatalf("expected restored draft, got %q", got)
		}
		if got := qi.StatusHint.Get(); got != wantHint {
			t.Fatalf("expected QuickInput.StatusHint %q, got %q", wantHint, got)
		}
		if got := lb.TranscriptText.Get(); got != wantHint {
			t.Fatalf("expected LiveBar.TranscriptText %q, got %q", wantHint, got)
		}
		if lb.AwaitingReply.Get() {
			t.Fatal("expected LiveBar.AwaitingReply=false after timeout")
		}
		if lb.SlowConnection.Get() {
			t.Fatal("expected LiveBar.SlowConnection=false after timeout")
		}
	})

	t.Run("does_not_overwrite_existing_manual_draft", func(t *testing.T) {
		app, lb, qi, pump := newV092OvernightUITestApp(t, LangZH, 40*time.Millisecond)
		qi.Draft.Set("我正在手动输入")
		lb.VoiceTranscribing.Set(true)
		pump()

		app.handleUserTranscript(1, "turn-timeout-2", "语音识别原话")
		deadline := time.Now().Add(800 * time.Millisecond)
		for time.Now().Before(deadline) {
			pump()
			if qi.StatusHint.Get() != "" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := qi.Draft.Get(); got != "我正在手动输入" {
			t.Fatalf("manual draft must NOT be overwritten, got %q", got)
		}
		if got := qi.StatusHint.Get(); got != wantHint {
			t.Fatalf("expected QuickInput.StatusHint %q, got %q", wantHint, got)
		}
	})

	t.Run("reply_cancels_timeout_and_does_not_restore_draft", func(t *testing.T) {
		app, lb, qi, pump := newV092OvernightUITestApp(t, LangZH, 50*time.Millisecond)
		lb.VoiceTranscribing.Set(true)
		pump()

		app.handleUserTranscript(1, "turn-timeout-3", "不会超时的提问")
		pump()
		// Simulate first reply delta/done path clearing voice reply wait.
		app.setVoiceTranscribing(false)
		time.Sleep(140 * time.Millisecond)
		pump()

		if got := qi.Draft.Get(); got != "" {
			t.Fatalf("expected empty draft after normal reply, got %q", got)
		}
		if got := qi.StatusHint.Get(); got != "" {
			t.Fatalf("expected empty StatusHint after normal reply, got %q", got)
		}
		if lb.TranscriptText.Get() == wantHint {
			t.Fatal("timeout transcript must not appear after normal reply")
		}
	})
}

func TestV092Overnight_HandsFreeSilenceAutoPausesWithoutStoppingSession(t *testing.T) {
	var clkMu sync.Mutex
	now := time.Now()
	mic := &fakeMic{}
	var pttEventsMu sync.Mutex
	var pttEvents []struct {
		active bool
		src    PTTSource
	}
	var autoPausedCount atomic.Int32

	dir := t.TempDir()
	cfgStore, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderMock
	cfg.Audio.MicEnabled = true
	cfg.Audio.HandsFreeEnabled = true
	cfg.Audio.OutputRoute = config.AudioRouteSpeaker
	sleepS := 60
	hardM := 10
	cfg.Budget.IdleSleepSeconds = &sleepS
	cfg.Budget.IdleTimeoutMinutes = &hardM
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	if err := cfgStore.Save(cfg); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	onbStore, err := config.NewOnboardingStore(filepath.Join(dir, "onboarding.json"))
	if err != nil {
		t.Fatalf("NewOnboardingStore: %v", err)
	}
	nowFn := func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return now
	}
	clk := media.NewPlaybackClock(1, 0, 180*time.Millisecond, nowFn)
	sm := control.NewStateMachine(1)
	core := NewSessionCore(SessionCoreOptions{
		ConfigStore:     cfgStore,
		OnboardingStore: onbStore,
		Secrets:         newFakeSecretStore(),
		Mic:             mic,
		State:           sm,
		PlaybackClock:   clk,
		Permissions:     fakePermInspector{snap: control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}},
		ProviderBuilder: func(policy config.SessionPolicy, secrets config.SecretReader, budget *control.SessionBudget) (realtime.Provider, error) {
			return &v051CapturePromptProvider{}, nil
		},
		NowFn: nowFn,
		Callbacks: SessionCoreCallbacks{
			OnPTTChanged: func(active bool, src PTTSource) {
				pttEventsMu.Lock()
				pttEvents = append(pttEvents, struct {
					active bool
					src    PTTSource
				}{active: active, src: src})
				pttEventsMu.Unlock()
			},
			OnHandsFreeAutoPaused: func() {
				autoPausedCount.Add(1)
			},
		},
	})
	if err := core.StartLiveSession(context.Background()); err != nil {
		t.Fatalf("StartLiveSession: %v", err)
	}
	t.Cleanup(func() { core.Close() })

	framesCh := make(chan tutor.AudioFrame, 8)
	if _, err := core.StartHandsFreeConsumer(context.Background(), framesCh); err != nil {
		t.Fatalf("StartHandsFreeConsumer: %v", err)
	}

	// 1. At +65s: Tier 1 soft sleep only (mic NOT aborted, auto-pause NOT fired).
	clkMu.Lock()
	now = now.Add(65 * time.Second)
	curNow := now
	clkMu.Unlock()
	slept, timedOut := core.CheckIdlePowerState(curNow)
	if !slept || timedOut || core.VoicePowerState() != media.VoiceSleeping {
		t.Fatalf("expected Tier 1 VoiceSleeping at +65s, got slept=%v timedOut=%v state=%v", slept, timedOut, core.VoicePowerState())
	}
	mic.mu.Lock()
	abortsAt65s := mic.aborts
	mic.mu.Unlock()
	if abortsAt65s != 0 || autoPausedCount.Load() != 0 {
		t.Fatalf("expected no mic abort / auto-pause at +65s, got aborts=%d paused=%d", abortsAt65s, autoPausedCount.Load())
	}

	// 2. At +5m05s: Hands-Free silence auto-pause releases lease, aborts mic, fires callbacks, keeps session alive!
	clkMu.Lock()
	now = now.Add(4 * time.Minute)
	curNow = now
	clkMu.Unlock()
	slept, timedOut = core.CheckIdlePowerState(curNow)
	if slept || timedOut {
		t.Fatalf("expected auto-pause without session timeout at +5m05s, got slept=%v timedOut=%v", slept, timedOut)
	}
	// Note: do NOT wait on core.hfLoopWg here because startIdlePowerWatcher stays running
	// while the session remains active!
	core.pttMu.Lock()
	leaseActive := core.pttLease.Active
	core.pttMu.Unlock()
	if leaseActive {
		t.Fatal("expected Hands-Free lease released after 5m silence")
	}
	mic.mu.Lock()
	abortsAt5m := mic.aborts
	mic.mu.Unlock()
	if abortsAt5m < 1 {
		t.Fatalf("expected mic.Abort() called at 5m silence, got aborts=%d", abortsAt5m)
	}
	if got := sm.Snapshot().Media; got != control.MediaMuted {
		t.Fatalf("expected MediaMuted after auto-pause, got %q", got)
	}
	if got := autoPausedCount.Load(); got != 1 {
		t.Fatalf("expected OnHandsFreeAutoPaused called once, got %d", got)
	}
	pttEventsMu.Lock()
	var sawHFOff bool
	for _, ev := range pttEvents {
		if !ev.active && ev.src == PTTSourceHandsFree {
			sawHFOff = true
		}
	}
	pttEventsMu.Unlock()
	if !sawHFOff {
		t.Fatalf("expected OnPTTChanged(false, PTTSourceHandsFree), got %+v", pttEvents)
	}
	core.opMu.Lock()
	eng := core.activeEngine
	core.opMu.Unlock()
	if eng == nil || eng.Phase() != control.SessionPhaseActive {
		t.Fatalf("expected session to stay active after Hands-Free auto-pause, got eng=%v", eng)
	}

	// 3. Subsequent tick at +5m10s must not re-fire OnHandsFreeAutoPaused.
	clkMu.Lock()
	now = now.Add(5 * time.Second)
	curNow = now
	clkMu.Unlock()
	core.CheckIdlePowerState(curNow)
	if got := autoPausedCount.Load(); got != 1 {
		t.Fatalf("expected OnHandsFreeAutoPaused not to repeat, got %d", got)
	}

	// 4. At +10m05s: Tier 2 hard timeout still terminates session cleanly.
	clkMu.Lock()
	now = now.Add(5 * time.Minute)
	curNow = now
	clkMu.Unlock()
	if _, timedOut = core.CheckIdlePowerState(curNow); !timedOut {
		t.Fatal("expected Tier 2 idle timeout at +10m05s")
	}
	core.hfLoopWg.Wait()
}

type resumeTrackingExecClient struct {
	*stubExecTaskClient
	resumeStarted   chan struct{}
	releaseResume   chan struct{}
	resumeCtxDone   atomic.Bool
	returnLateJobID string
	runStarted      chan struct{}
}

func (c *resumeTrackingExecClient) ResumeExecTask(ctx context.Context, resumeTaskID, followupPrompt, shareMode string, displayIDs []string, maxSteps int) (uiclient.ExecTaskStatus, error) {
	select {
	case <-c.resumeStarted:
	default:
		close(c.resumeStarted)
	}
	select {
	case <-ctx.Done():
		c.resumeCtxDone.Store(true)
		if c.returnLateJobID != "" {
			return uiclient.ExecTaskStatus{TaskID: "late-task", JobID: c.returnLateJobID, State: "running"}, nil
		}
		return uiclient.ExecTaskStatus{}, ctx.Err()
	case <-c.releaseResume:
		return uiclient.ExecTaskStatus{TaskID: resumeTaskID, JobID: "resumed-job", State: "running"}, nil
	}
}

func (c *resumeTrackingExecClient) RunExecTask(ctx context.Context, prompt, shareMode string, displayIDs []string, maxSteps int) (uiclient.ExecTaskStatus, error) {
	if c.runStarted != nil {
		select {
		case <-c.runStarted:
		default:
			close(c.runStarted)
		}
	}
	return c.stubExecTaskClient.RunExecTask(ctx, prompt, shareMode, displayIDs, maxSteps)
}

func TestV092Overnight_NewSpeechInterruptsPendingResume(t *testing.T) {
	shareCfg := config.ShareConfig{
		DefaultShareMode:     domain.ShareExplicitDisplays,
		AuthorizedDisplayIDs: []string{"display-1"},
	}

	t.Run("new_transcript_cancels_pending_resume_and_reaps_late_job", func(t *testing.T) {
		app, _, _, _ := newV075ExecTestApp(t, shareCfg)
		app.execModeActive.Store(true)
		client := &resumeTrackingExecClient{
			stubExecTaskClient: &stubExecTaskClient{},
			resumeStarted:      make(chan struct{}),
			releaseResume:      make(chan struct{}),
			returnLateJobID:    "late-resume-job",
			runStarted:         make(chan struct{}),
		}
		app.execTaskClientOverride = client

		resumeErrCh := make(chan error, 1)
		go func() {
			_, err := app.resumeControlledExecTask(context.Background(), "task-prev", "", nil, "")
			resumeErrCh <- err
		}()

		select {
		case <-client.resumeStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ResumeExecTask to start")
		}

		app.execTaskMu.Lock()
		isSubmitting := app.execTaskSubmitting
		isResume := app.execTaskIsResume
		app.execTaskMu.Unlock()
		if !isSubmitting || !isResume {
			t.Fatalf("expected submitting resume state, got submitting=%v isResume=%v", isSubmitting, isResume)
		}

		// Short backchannel must NOT cancel pending resume.
		app.handleUserTranscript(1, "t-bc", "嗯")
		if client.resumeCtxDone.Load() {
			t.Fatal("short backchannel must not cancel pending resume")
		}

		// New voice utterance immediately cancels the pending resume submission.
		app.handleUserTranscript(1, "t-new", "打开系统设置")

		select {
		case err := <-resumeErrCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected interrupted resume to return context.Canceled, got %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for interrupted resume goroutine to exit")
		}
		if !client.resumeCtxDone.Load() {
			t.Fatal("expected ResumeExecTask context to be cancelled immediately on new speech")
		}

		// Late job returned by ResumeExecTask must be cancelled asynchronously.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			client.mu.Lock()
			got := append([]string(nil), client.cancelJobs...)
			client.mu.Unlock()
			for _, id := range got {
				if id == "late-resume-job" {
					goto reaped
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("expected late-resume-job to be cancelled, cancelJobs=%v", client.cancelJobs)
	reaped:
		// A new task can immediately submit without hitting errExecTaskBusy.
		if _, err := app.submitControlledExecTask(context.Background(), "打开系统设置"); err != nil {
			t.Fatalf("expected new exec task to submit cleanly after resume interrupt, got %v", err)
		}
	})

	t.Run("explicit_ptt_commit_cancels_pending_resume", func(t *testing.T) {
		app, _, _, _ := newV075ExecTestApp(t, shareCfg)
		app.execModeActive.Store(true)
		client := &resumeTrackingExecClient{
			stubExecTaskClient: &stubExecTaskClient{},
			resumeStarted:      make(chan struct{}),
			releaseResume:      make(chan struct{}),
		}
		app.execTaskClientOverride = client

		resumeErrCh := make(chan error, 1)
		go func() {
			_, err := app.resumeControlledExecTask(context.Background(), "task-prev", "", nil, "")
			resumeErrCh <- err
		}()
		select {
		case <-client.resumeStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ResumeExecTask to start")
		}

		app.markExplicitPTTCommitFor("session-1", 1)

		select {
		case err := <-resumeErrCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled after explicit PTT commit, got %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for resume cancellation after explicit PTT commit")
		}
		if !client.resumeCtxDone.Load() {
			t.Fatal("expected ResumeExecTask context cancelled by explicit PTT commit")
		}
	})
}
