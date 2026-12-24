package ui

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"
	mygoadapter "github.com/web-casa/divemakeup/internal/adapters/mygo"
	"github.com/web-casa/divemakeup/internal/adapters/realtime/mock"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/media"
	"github.com/web-casa/divemakeup/internal/privacy"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

type fakeSpecTranscriber struct {
	mu       sync.Mutex
	calls    int
	aborted  int
	delay    time.Duration
	response string
	started  chan struct{}
}

func (f *fakeSpecTranscriber) Transcribe(ctx context.Context, _ []byte, _ int) (string, error) {
	f.mu.Lock()
	f.calls++
	delay := f.delay
	resp := f.response
	ch := f.started
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			f.mu.Lock()
			f.aborted++
			f.mu.Unlock()
			return "", ctx.Err()
		}
	}
	return resp, nil
}

type recordingResumeExecClient struct {
	stubExecTaskClient
	mu             sync.Mutex
	runPrompts     []string
	runCh          chan string
	resumeIDs      []string
	resumePrompts  []string
	resumeMaxSteps []int
	resumeCh       chan struct{}
}

func (r *recordingResumeExecClient) RunExecTask(_ context.Context, prompt, _ string, _ []string, maxSteps int) (uiclient.ExecTaskStatus, error) {
	r.mu.Lock()
	r.runPrompts = append(r.runPrompts, prompt)
	ch := r.runCh
	r.mu.Unlock()
	if ch != nil {
		select {
		case ch <- prompt:
		default:
		}
	}
	return uiclient.ExecTaskStatus{
		TaskID:    "task-fresh-1",
		JobID:     "job-fresh-1",
		State:     "running",
		Stage:     "planning",
		StepCount: 0,
		MaxSteps:  maxSteps,
	}, nil
}

func (r *recordingResumeExecClient) ResumeExecTask(_ context.Context, resumeTaskID, followupPrompt, _ string, _ []string, maxSteps int) (uiclient.ExecTaskStatus, error) {
	r.mu.Lock()
	r.resumeIDs = append(r.resumeIDs, resumeTaskID)
	r.resumePrompts = append(r.resumePrompts, followupPrompt)
	r.resumeMaxSteps = append(r.resumeMaxSteps, maxSteps)
	ch := r.resumeCh
	r.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return uiclient.ExecTaskStatus{
		TaskID:    resumeTaskID,
		JobID:     "job-resumed-1",
		State:     "running",
		Stage:     "planning",
		StepCount: 0,
		MaxSteps:  maxSteps,
	}, nil
}

func TestV092_SilenceVADPrestartResumeResetAnd640msLongTail(t *testing.T) {
	if SilenceVADPrestartTail != 120*time.Millisecond {
		t.Fatalf("SilenceVADPrestartTail = %v, want 120ms", SilenceVADPrestartTail)
	}
	if SilenceVADLongTail != 640*time.Millisecond {
		t.Fatalf("SilenceVADLongTail = %v, want 640ms", SilenceVADLongTail)
	}

	t0 := time.Now()
	var tr SilenceEndpointTracker
	tr.Start(t0)

	// Speak long enough (>1150ms) to enter long-utterance mode.
	for ms := 0; ms <= 1300; ms += 50 {
		if act := tr.Observe(0.04, t0.Add(time.Duration(ms)*time.Millisecond)); act != EndpointActionNone {
			t.Fatalf("unexpected action during speech at %dms: %v", ms, act)
		}
	}

	// Silence crosses 120ms -> emits EndpointActionPrestart exactly once.
	sil1 := t0.Add(1350 * time.Millisecond)
	if act := tr.Observe(0.002, sil1); act != EndpointActionNone {
		t.Fatalf("expected None at silence start, got %v", act)
	}
	if act := tr.Observe(0.002, sil1.Add(119*time.Millisecond)); act != EndpointActionNone {
		t.Fatalf("expected None at 119ms silence, got %v", act)
	}
	if act := tr.Observe(0.002, sil1.Add(120*time.Millisecond)); act != EndpointActionPrestart {
		t.Fatalf("expected EndpointActionPrestart at 120ms silence, got %v", act)
	}
	if act := tr.Observe(0.002, sil1.Add(220*time.Millisecond)); act != EndpointActionNone {
		t.Fatalf("expected duplicate Prestart suppressed at 220ms silence, got %v", act)
	}

	// Resuming speech resets prestart so a subsequent 120ms pause fires Prestart again.
	resumeAt := sil1.Add(260 * time.Millisecond)
	if act := tr.Observe(0.05, resumeAt); act != EndpointActionNone {
		t.Fatalf("expected None when resuming speech, got %v", act)
	}
	sil2 := resumeAt.Add(80 * time.Millisecond)
	if act := tr.Observe(0.002, sil2); act != EndpointActionNone {
		t.Fatalf("expected None at second silence start, got %v", act)
	}
	if act := tr.Observe(0.002, sil2.Add(120*time.Millisecond)); act != EndpointActionPrestart {
		t.Fatalf("expected EndpointActionPrestart after speech resume reset, got %v", act)
	}
	if act := tr.Observe(0.002, sil2.Add(639*time.Millisecond)); act != EndpointActionNone {
		t.Fatalf("expected None at 639ms silence (<640ms), got %v", act)
	}
	if act := tr.Observe(0.002, sil2.Add(640*time.Millisecond)); act != EndpointActionCommit {
		t.Fatalf("expected EndpointActionCommit at 640ms silence, got %v", act)
	}
}

func TestV092_PTTSkipsCoalescerWhileHandsFreePreservesCoalescer(t *testing.T) {
	app, disp, _, _ := newV075ExecTestApp(t, config.ShareConfig{
		DefaultShareMode:     domain.SharePinnedDisplay,
		AuthorizedDisplayIDs: []string{"disp-main"},
	})
	app.setExecMode(true, "")
	app.forceSTTCoalescer.Store(true)
	app.sttCoalesceWindow = 680 * time.Millisecond

	// Seed a standalone STT session policy so handleUserTranscript enters the coalescer gate.
	ep := app.Epochs.Current()
	cfg := app.Core.Config()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = "http://127.0.0.1:11434/v1"
	cfg.Provider.CustomModel = "qwen2.5-vl"
	cfg.Speech.STTEnabled = true
	cfg.Speech.STTProvider = config.SpeechSTTOpenAICompat
	cfg.Speech.STTBaseURL = "http://127.0.0.1:13305/v1"
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-v092-ptt",
		Epoch:           ep,
		PinnedDisplayID: "disp-main",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	app.Core.opMu.Lock()
	app.Core.cfg = cfg
	app.Core.activePolicy = &pol
	app.Core.activeTranscriptCap = realtime.UserTranscriptBatchFinal
	app.Core.opMu.Unlock()
	if !app.Core.IsStandaloneSTTSession() {
		t.Fatal("expected IsStandaloneSTTSession() == true for test policy")
	}

	var submitted []string
	var subMu sync.Mutex
	subCh := make(chan string, 4)
	stub := &stubExecTaskClient{
		runHook: func(_ context.Context, prompt, _ string, _ []string, _ int) (uiclient.ExecTaskStatus, error) {
			subMu.Lock()
			submitted = append(submitted, prompt)
			subMu.Unlock()
			select {
			case subCh <- prompt:
			default:
			}
			return uiclient.ExecTaskStatus{TaskID: "t-ptt", JobID: "job-ptt", State: "completed"}, nil
		},
	}
	app.execTaskClientOverride = stub

	// 1. Explicit PTT release must skip the 680ms coalescer and dispatch immediately.
	app.markExplicitPTTCommit()
	startPTT := time.Now()
	app.handleUserTranscript(ep, "turn-ptt-1", "open Safari")
	select {
	case got := <-subCh:
		elapsed := time.Since(startPTT)
		if got != "open Safari" {
			t.Fatalf("PTT transcript = %q, want %q", got, "open Safari")
		}
		if elapsed >= 450*time.Millisecond {
			t.Fatalf("expected PTT to skip 680ms coalescer, elapsed=%v", elapsed)
		}
	case <-time.After(450 * time.Millisecond):
		t.Fatal("PTT explicit release did not skip coalescer within 450ms")
	}
	flushUIDispatcher(disp, WindowRoleLiveBar)

	// 2. Hands-Free (no explicit PTT mark) must still coalesce split segments across 680ms.
	app.handleUserTranscript(ep, "turn-hf-1", "open")
	time.Sleep(100 * time.Millisecond)
	app.handleUserTranscript(ep, "turn-hf-2", "Safari settings")

	// Before 680ms finishes, nothing should have dispatched yet.
	select {
	case unexpected := <-subCh:
		t.Fatalf("hands-free segment dispatched prematurely without coalescing: %q", unexpected)
	case <-time.After(220 * time.Millisecond):
	}

	// After coalescer window expires, merged text dispatches once.
	select {
	case got := <-subCh:
		if !strings.Contains(got, "open") || !strings.Contains(got, "Safari settings") {
			t.Fatalf("expected coalesced hands-free transcript, got %q", got)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("timed out waiting for coalesced hands-free transcript")
	}
}

func TestV092_SpeculativeSTTIntegrationReuseAndAbortZeroRace(t *testing.T) {
	inner := mock.NewProvider(mock.Options{})
	if err := inner.Connect(context.Background(), config.SessionPolicy{}); err != nil {
		t.Fatalf("mock Connect: %v", err)
	}
	tr := &fakeSpecTranscriber{
		response: "打开终端",
		started:  make(chan struct{}, 2),
	}
	w := newLocalSTTProviderWrapper(inner, tr, false, nil)
	defer func() { _ = w.Close() }()

	pcm := make([]byte, 32000) // 1s @ 16kHz PCM16
	w.PrestartSpeculative(context.Background(), pcm)
	select {
	case <-tr.started:
	case <-time.After(time.Second):
		t.Fatal("speculative prestart did not invoke transcriber")
	}

	// Wait briefly for speculative call to finish, then Commit must reuse without calling Transcribe again.
	time.Sleep(40 * time.Millisecond)
	in := realtime.TurnInput{
		SessionID:  "s-spec",
		Epoch:      1,
		TurnID:     "t-1",
		AudioPCM16: [][]byte{pcm},
	}
	if err := w.SubmitTurn(context.Background(), in); err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}
	reused, aborted := w.spec.Stats()
	if reused != 1 || aborted != 0 {
		t.Fatalf("spec stats = (reused=%d, aborted=%d), want (1, 0)", reused, aborted)
	}
	tr.mu.Lock()
	calls := tr.calls
	tr.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected exactly 1 Transcribe call via reuse, got %d", calls)
	}

	// Concurrent Prestart + Abort stress check under -race.
	slowTr := &fakeSpecTranscriber{delay: 80 * time.Millisecond, response: "hi"}
	wSlow := newLocalSTTProviderWrapper(mock.NewProvider(mock.Options{}), slowTr, false, nil)
	defer func() { _ = wSlow.Close() }()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			wSlow.PrestartSpeculative(context.Background(), pcm)
		}()
		go func() {
			defer wg.Done()
			wSlow.AbortSpeculative()
		}()
	}
	wg.Wait()
	_ = wSlow.CancelTurn(context.Background(), 1, 2)
}

func TestV092_EarconAckAndI18nAndVerifyingVisual(t *testing.T) {
	// 1. EarconAck waveform sanity (~60ms, non-empty, finite, bounded, zero-endpoint, defensive copy).
	samples, rate, ok := EarconSamples(EarconAck)
	if !ok {
		t.Fatal("EarconSamples(EarconAck) returned ok=false")
	}
	if rate != EarconSampleRate {
		t.Fatalf("EarconAck rate=%d, want %d", rate, EarconSampleRate)
	}
	wantMin := (EarconSampleRate * 50) / 1000
	wantMax := (EarconSampleRate * 70) / 1000
	if len(samples) < wantMin || len(samples) > wantMax {
		t.Fatalf("EarconAck length=%d samples, want [%d, %d] (~60ms)", len(samples), wantMin, wantMax)
	}
	var maxAbs float64
	for _, s := range samples {
		f := float64(s)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			t.Fatal("EarconAck contains non-finite sample")
		}
		if a := math.Abs(f); a > maxAbs {
			maxAbs = a
		}
	}
	if maxAbs == 0 || maxAbs > 0.25 {
		t.Fatalf("EarconAck peak=%v out of (0, 0.25]", maxAbs)
	}
	if samples[0] != 0 || samples[len(samples)-1] != 0 {
		t.Fatalf("EarconAck endpoints not zero: start=%v end=%v", samples[0], samples[len(samples)-1])
	}
	samples[0] = 0.77
	again, _, _ := EarconSamples(EarconAck)
	if again[0] != 0 {
		t.Fatal("EarconSamples(EarconAck) leaked mutable buffer")
	}

	// Disabled EarconsEnabled stays silent no-op.
	p, err := mygoadapter.NewStreamingPlayer(media.DefaultPlaybackSampleRate, 1, time.Second, 1)
	if err != nil {
		t.Fatalf("NewStreamingPlayer: %v", err)
	}
	defer p.Close()
	if err := PlayEarcon(p, EarconAck, false); err != nil {
		t.Fatalf("PlayEarcon(EarconAck, false): %v", err)
	}
	if p.Clock().IsEchoSuppressed() {
		t.Fatal("disabled EarconAck must not touch PlaybackClock")
	}
	if err := PlayEarcon(p, EarconAck, true); err != nil {
		t.Fatalf("PlayEarcon(EarconAck, true): %v", err)
	}
	if !p.Clock().IsEchoSuppressed() {
		t.Fatal("enabled EarconAck must update PlaybackClock")
	}

	// 2. All 8 languages for verifying / planning / resume_continue_btn / voice_ack_*.
	keys := []string{"planning", "verifying", "resume_continue_btn", "voice_ack_cue_title", "voice_ack_cue_desc", "voice_ack_spoken_phrase"}
	for _, lang := range all8GateLangs {
		for _, k := range keys {
			val := strings.TrimSpace(v092Label(lang, k))
			if val == "" || val == k {
				t.Fatalf("missing v092 translation key=%q lang=%s", k, lang)
			}
			if isNonHanLang(lang) && containsHan(val) {
				t.Fatalf("v092 key=%q lang=%s contains forbidden Han: %q", k, lang, val)
			}
			if (lang == LangZH || lang == LangZHTW) && findNonWhitelistedEnglishLeak(val) != "" {
				t.Fatalf("v092 key=%q lang=%s leaks English prose: %q", k, lang, val)
			}
		}
		gotPlan := formatExecTaskStage(lang, uiclient.ExecTaskStatus{State: "running", Stage: "planning"})
		if gotPlan != v092Label(lang, "planning") {
			t.Fatalf("formatExecTaskStage(planning, %s) = %q, want %q", lang, gotPlan, v092Label(lang, "planning"))
		}
		gotVerify := formatExecTaskStage(lang, uiclient.ExecTaskStatus{State: "running", Stage: "verifying", StepCount: 1, MaxSteps: 15})
		if gotVerify != v092Label(lang, "verifying") {
			t.Fatalf("formatExecTaskStage(verifying, %s) = %q, want %q", lang, gotVerify, v092Label(lang, "verifying"))
		}
	}

	// 3. Verifying pulse ring & executing anticipation ring render visible pixels without crashing.
	for _, tc := range []struct {
		name   string
		fb     *ActionFeedbackVisual
		reduce bool
	}{
		{"verifying_full", &ActionFeedbackVisual{Phase: "verifying", Target: domain.Point{X: 120, Y: 90}, Progress: 0.35, Lang: LangZH}, false},
		{"verifying_reduce", &ActionFeedbackVisual{Phase: "verifying", Target: domain.Point{X: 120, Y: 90}, Progress: 0.35, Lang: LangZH}, true},
		{"executing_anticipation", &ActionFeedbackVisual{Phase: "executing", ActionKind: "click", Target: domain.Point{X: 120, Y: 90}, Progress: 0.12, Lang: LangZH}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := mygoui.NewTester(func() {
				applyGlacierTheme(mygoui.Current(), ThemeLight, true)
				mygoui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *mygoui.Painter, r mygoui.Rect) {
					PaintAnnotationsWithOptions(p, r, nil, OverlayPaintOptions{
						ReduceMotion:   tc.reduce,
						ActionFeedback: tc.fb,
					})
				})
			}, 260, 180)
			defer tt.Close()
			tt.Frame()
		})
	}
}

func TestV092_CanResumeUIAdaptivePollMaxStepsAndVoiceAckDefault(t *testing.T) {
	// 1. Default max steps & adaptive polling schedule.
	if defaultExecTaskMaxSteps != 15 {
		t.Fatalf("defaultExecTaskMaxSteps = %d, want 15", defaultExecTaskMaxSteps)
	}
	if got := execTaskPollIntervalForElapsed(0); got != 80*time.Millisecond {
		t.Fatalf("poll at 0ms = %v, want 80ms", got)
	}
	if got := execTaskPollIntervalForElapsed(1999 * time.Millisecond); got != 80*time.Millisecond {
		t.Fatalf("poll at 1999ms = %v, want 80ms", got)
	}
	if got := execTaskPollIntervalForElapsed(2 * time.Second); got != 180*time.Millisecond {
		t.Fatalf("poll at 2s = %v, want 180ms", got)
	}

	// 2. SettingsState.VoiceAckCue defaults false and round-trips through BuildConfig / SyncFromConfig.
	cfg := config.DefaultConfig()
	if cfg.UI.VoiceAckCue {
		t.Fatal("default cfg.UI.VoiceAckCue must be false")
	}
	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, false, nil)
	if st.VoiceAckCue == nil || st.VoiceAckCue.Get() {
		t.Fatal("SettingsState.VoiceAckCue must default to false")
	}
	st.VoiceAckCue.Set(true)
	built, err := st.BuildConfig()
	if err != nil {
		t.Fatalf("BuildConfig: %v", err)
	}
	if !built.UI.VoiceAckCue {
		t.Fatal("BuildConfig did not persist VoiceAckCue=true")
	}
	st.syncFromConfigCore(config.DefaultConfig(), false, false)
	if st.VoiceAckCue.Get() {
		t.Fatal("syncFromConfigCore did not reset VoiceAckCue=false")
	}

	// 3. CanResume paused state populates LiveBar & QuickInput, never hijacks fresh typed/voice
	// tasks, only resumes on explicit button click or active clarify window (with no double prompt).
	app, disp, lb, qi := newV075ExecTestApp(t, config.ShareConfig{
		DefaultShareMode:     domain.SharePinnedDisplay,
		AuthorizedDisplayIDs: []string{"disp-main"},
	})
	client := &recordingResumeExecClient{
		runCh:    make(chan string, 4),
		resumeCh: make(chan struct{}, 4),
	}
	app.execTaskClientOverride = client
	app.setExecMode(true, "")
	app.Core.opMu.Lock()
	app.Core.cfg.Planner.Enabled = true
	app.Core.cfg.Planner.BaseURL = "http://127.0.0.1:11434/v1"
	app.Core.cfg.Planner.Model = "qwen2.5-vl"
	app.Core.opMu.Unlock()

	app.execTaskMu.Lock()
	app.execTaskGen = 42
	app.execTaskJobID = "job-42"
	app.execTaskMu.Unlock()

	app.applyExecTaskStatusForGen(42, uiclient.ExecTaskStatus{
		TaskID:          "task-42",
		JobID:           "job-42",
		State:           "paused",
		CanResume:       true,
		ResumableTaskID: "ckpt-42",
		Summary:         "Reached step limit",
	})
	flushUIDispatcher(disp, WindowRoleLiveBar)
	flushUIDispatcher(disp, WindowRoleQuickInput)

	if !lb.ExecCanResume.Get() || lb.ExecResumableTaskID.Get() != "ckpt-42" {
		t.Fatalf("LiveBar resume state mismatch: can=%v id=%q", lb.ExecCanResume.Get(), lb.ExecResumableTaskID.Get())
	}
	if !qi.ExecCanResume.Get() || qi.ExecResumableTaskID.Get() != "ckpt-42" {
		t.Fatalf("QuickInput resume state mismatch: can=%v id=%q", qi.ExecCanResume.Get(), qi.ExecResumableTaskID.Get())
	}

	// Headless render of LiveBar paused state shows 「继续 (+15步)」 button.
	lb.Lang.Set(LangZH)
	ttLB := mygoui.NewTester(func() { RenderLiveBar(lb) }, 400, 120)
	defer ttLB.Close()
	ttLB.Frame()
	if !slices.Contains(ttLB.Texts(), v092Label(LangZH, "resume_continue_btn")) {
		t.Fatalf("expected resume button on LiveBar, texts=%v", ttLB.Texts())
	}

	// 3a. Fresh typed prompt WITHOUT clarify window MUST run as a new task and clear resumable state.
	waitExecJob := func(wantJob string) uint64 {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			app.execTaskMu.Lock()
			sub := app.execTaskSubmitting
			job := app.execTaskJobID
			gen := app.execTaskGen
			hasPoller := app.execTaskCancel != nil
			app.execTaskMu.Unlock()
			if !sub && job == wantJob && hasPoller {
				return gen
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for exec job %q", wantJob)
		return 0
	}
	if _, err := app.SubmitActivePrompt(context.Background(), "打开计算器"); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("SubmitActivePrompt fresh task: %v", err)
	}
	select {
	case got := <-client.runCh:
		if got != "打开计算器" {
			t.Fatalf("fresh typed prompt = %q, want %q", got, "打开计算器")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for RunExecTask on fresh typed prompt")
	}
	client.mu.Lock()
	if len(client.resumeIDs) != 0 {
		client.mu.Unlock()
		t.Fatalf("fresh typed prompt must NOT hijack ResumeExecTask: %v", client.resumeIDs)
	}
	client.mu.Unlock()
	flushUIDispatcher(disp, WindowRoleLiveBar)
	flushUIDispatcher(disp, WindowRoleQuickInput)
	if lb.ExecCanResume.Get() || qi.ExecCanResume.Get() || app.peekResumableExecTaskID() != "" {
		t.Fatalf("expected resume state cleared by fresh typed task: lb=%v qi=%v id=%q",
			lb.ExecCanResume.Get(), qi.ExecCanResume.Get(), app.peekResumableExecTaskID())
	}

	// Finish fresh task, pause again with resumable ID, and verify fresh voice command also runs new task.
	genFresh := waitExecJob("job-fresh-1")
	app.applyExecTaskStatusForGen(genFresh, uiclient.ExecTaskStatus{TaskID: "task-fresh-1", JobID: "job-fresh-1", State: "paused", CanResume: true, ResumableTaskID: "ckpt-voice"})
	ep := app.Epochs.Current()
	cfg = app.Core.Config()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = "http://127.0.0.1:11434/v1"
	cfg.Provider.CustomModel = "qwen2.5-vl"
	cfg.Speech.STTEnabled = true
	cfg.Speech.STTProvider = config.SpeechSTTOpenAICompat
	cfg.Speech.STTBaseURL = "http://127.0.0.1:13305/v1"
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-v092-resume",
		Epoch:           ep,
		PinnedDisplayID: "disp-main",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	app.Core.opMu.Lock()
	app.Core.cfg = cfg
	app.Core.activePolicy = &pol
	app.Core.activeTranscriptCap = realtime.UserTranscriptBatchFinal
	app.Core.opMu.Unlock()
	app.turnBusy.Store(false)
	app.handleUserTranscript(ep, "turn-new-voice", "打开备忘录")
	select {
	case got := <-client.runCh:
		if got != "打开备忘录" {
			t.Fatalf("fresh voice prompt = %q, want %q", got, "打开备忘录")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for RunExecTask on fresh voice prompt")
	}
	client.mu.Lock()
	if len(client.resumeIDs) != 0 {
		client.mu.Unlock()
		t.Fatalf("fresh voice prompt must NOT hijack ResumeExecTask: %v", client.resumeIDs)
	}
	client.mu.Unlock()
	if app.peekResumableExecTaskID() != "" {
		t.Fatalf("expected resumable task ID cleared by fresh voice task, got %q", app.peekResumableExecTaskID())
	}

	// 3b. Active clarify window WITH resumable ID passes raw user answer (NO double prompt) to ResumeExecTask.
	genVoice := waitExecJob("job-fresh-1")
	app.applyExecTaskStatusForGen(genVoice, uiclient.ExecTaskStatus{
		TaskID:          "task-clarify-1",
		JobID:           "job-fresh-1",
		State:           "paused",
		CanResume:       true,
		ResumableTaskID: "ckpt-clarify",
		ClarifyQuestion: "选择哪个账户？",
	})
	if !app.hasPendingClarify() {
		t.Fatal("expected hasPendingClarify() == true after paused ClarifyQuestion")
	}
	if _, err := app.SubmitActivePrompt(context.Background(), "第一个工作账户"); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("SubmitActivePrompt clarify resume: %v", err)
	}
	select {
	case <-client.resumeCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for ResumeExecTask on typed clarify reply")
	}
	client.mu.Lock()
	if len(client.resumeIDs) != 1 || client.resumeIDs[0] != "ckpt-clarify" || client.resumePrompts[0] != "第一个工作账户" || client.resumeMaxSteps[0] != 15 {
		client.mu.Unlock()
		t.Fatalf("unexpected typed clarify ResumeExecTask call: ids=%v prompts=%v maxSteps=%v", client.resumeIDs, client.resumePrompts, client.resumeMaxSteps)
	}
	client.mu.Unlock()
	if app.hasPendingClarify() || app.peekResumableExecTaskID() != "" {
		t.Fatal("expected clarify and resumable state cleared after typed clarify resume")
	}

	// 3c. Voice clarify answer WITH resumable ID also passes raw answer without double prompt.
	genClarify := waitExecJob("job-resumed-1")
	app.applyExecTaskStatusForGen(genClarify, uiclient.ExecTaskStatus{
		TaskID:          "task-clarify-2",
		JobID:           "job-resumed-1",
		State:           "paused",
		CanResume:       true,
		ResumableTaskID: "ckpt-clarify-v",
		ClarifyQuestion: "保存到桌面还是文档？",
	})
	app.turnBusy.Store(false)
	app.handleUserTranscript(ep, "turn-clarify-voice", "保存到文档")
	select {
	case <-client.resumeCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for ResumeExecTask on voice clarify reply")
	}
	client.mu.Lock()
	if len(client.resumeIDs) != 2 || client.resumeIDs[1] != "ckpt-clarify-v" || client.resumePrompts[1] != "保存到文档" {
		client.mu.Unlock()
		t.Fatalf("unexpected voice clarify ResumeExecTask call: ids=%v prompts=%v", client.resumeIDs, client.resumePrompts)
	}
	client.mu.Unlock()

	// Completing the task keeps resumable ID cleared.
	genNow := waitExecJob("job-resumed-1")
	app.applyExecTaskStatusForGen(genNow, uiclient.ExecTaskStatus{
		TaskID: "ckpt-clarify-v",
		JobID:  "job-resumed-1",
		State:  "completed",
	})
	flushUIDispatcher(disp, WindowRoleLiveBar)
	flushUIDispatcher(disp, WindowRoleQuickInput)
	if lb.ExecCanResume.Get() || app.peekResumableExecTaskID() != "" {
		t.Fatal("expected resume state cleared after completion")
	}

	// 3d. Explicit Resume button path passes empty followup prompt.
	app.setResumableExecTaskID("ckpt-btn")
	if _, err := app.resumeControlledExecTask(context.Background(), "ckpt-btn", "", nil, ""); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("explicit resumeControlledExecTask: %v", err)
	}
	select {
	case <-client.resumeCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for explicit ResumeExecTask")
	}
	client.mu.Lock()
	if len(client.resumeIDs) != 3 || client.resumeIDs[2] != "ckpt-btn" || client.resumePrompts[2] != "" {
		client.mu.Unlock()
		t.Fatalf("unexpected explicit button ResumeExecTask call: ids=%v prompts=%v", client.resumeIDs, client.resumePrompts)
	}
	client.mu.Unlock()

	// 3e. Active clarify window WITHOUT resumable ID falls back to consumeClarifyResumePrompt.
	genBtn := waitExecJob("job-resumed-1")
	app.applyExecTaskStatusForGen(genBtn, uiclient.ExecTaskStatus{
		TaskID:          "task-clarify-norid",
		JobID:           "job-resumed-1",
		State:           "paused",
		CanResume:       false,
		ClarifyQuestion: "哪种格式？",
	})
	if _, err := app.SubmitActivePrompt(context.Background(), "PDF"); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("SubmitActivePrompt clarify without rid: %v", err)
	}
	select {
	case got := <-client.runCh:
		if !strings.Contains(got, "哪种格式？") || !strings.Contains(got, "PDF") {
			t.Fatalf("expected wrapped clarify prompt when no rid, got %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for RunExecTask on clarify without rid")
	}

	// LiveBar immediate echo quote shows before first stage arrives, then switches to live micro-stage.
	lb.ExecTaskActive.Set(true)
	lb.ExecStepNumber.Set(0)
	lb.ExecTaskStage.Set("")
	lb.HeardText.Set("打开 Safari 查天气")
	ttEcho := mygoui.NewTester(func() { RenderLiveBar(lb) }, 360, 60)
	defer ttEcho.Close()
	ttEcho.Frame()
	if !slices.Contains(ttEcho.Texts(), "打开 Safari 查天气") {
		t.Fatalf("expected immediate heard echo on LiveBar, texts=%v", ttEcho.Texts())
	}
	lb.ExecTaskStage.Set(v092Label(LangZH, "verifying"))
	ttEcho.Frame()
	if !slices.Contains(ttEcho.Texts(), v092Label(LangZH, "verifying")) {
		t.Fatalf("expected verifying stage on LiveBar, texts=%v", ttEcho.Texts())
	}
}

func TestV092_FinalAuditVoiceFencingAndExplicitPTTCancel(t *testing.T) {
	app, _, _, _ := newV075ExecTestApp(t, config.ShareConfig{
		DefaultShareMode:     domain.SharePinnedDisplay,
		AuthorizedDisplayIDs: []string{"disp-main"},
	})
	ep := app.Epochs.Current()
	cfg := app.Core.Config()
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-a",
		Epoch:           ep,
		PinnedDisplayID: "disp-main",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	app.Core.opMu.Lock()
	app.Core.activePolicy = &pol
	app.Core.opMu.Unlock()

	// 1. explicitPTTCommit is bound to (sessionID, epoch) and cleared by handleCancelUnifiedMic().
	app.markExplicitPTTCommitFor("sess-a", ep)
	app.vadPrestartActive.Store(true)
	preCtx, preCancel := context.WithCancel(context.Background())
	app.vadPrestartMu.Lock()
	app.vadPrestartCancel = preCancel
	app.vadPrestartMu.Unlock()
	genBefore := app.vadPrestartGen.Load()

	app.handleCancelUnifiedMic()
	if app.vadPrestartActive.Load() {
		t.Fatal("expected vadPrestartActive=false after handleCancelUnifiedMic")
	}
	if app.vadPrestartGen.Load() <= genBefore {
		t.Fatal("expected vadPrestartGen incremented after handleCancelUnifiedMic")
	}
	if preCtx.Err() == nil {
		t.Fatal("expected prestart context cancelled after handleCancelUnifiedMic")
	}
	if app.consumeExplicitPTTCommit(ep) {
		t.Fatal("expected explicitPTTCommit cleared after handleCancelUnifiedMic")
	}

	// Wrong epoch or switched session must never consume explicitPTTCommit.
	app.markExplicitPTTCommitFor("sess-a", ep)
	if app.consumeExplicitPTTCommit(ep + 1) {
		t.Fatal("expected mismatched epoch to reject explicitPTTCommit")
	}
	app.markExplicitPTTCommitFor("sess-other", ep)
	if app.consumeExplicitPTTCommit(ep) {
		t.Fatal("expected mismatched sessionID to reject explicitPTTCommit")
	}

	// 2. Delayed VAD Prestart arrival after Abort is blocked by generation fencing and captureGen.
	tr := &fakeSpecTranscriber{response: "late", started: make(chan struct{}, 2)}
	w := newLocalSTTProviderWrapper(mock.NewProvider(mock.Options{}), tr, false, nil)
	defer func() { _ = w.Close() }()
	app.Core.localSTTWrapper.Store(w)
	mic := newMyGoMicAdapter(nil)
	app.micAdapter = mic
	mic.mu.Lock()
	mic.curSessionID = "sess-a"
	mic.captureGen = 7
	mic.buf = []tutor.AudioFrame{{SessionID: "sess-a", Epoch: ep, PCM16: make([]byte, 3200)}}
	mic.mu.Unlock()
	pcm, capGen := mic.SnapshotPCM16()
	if len(pcm) == 0 || capGen != 7 {
		t.Fatalf("SnapshotPCM16 = (len=%d, capGen=%d), want (>0, 7)", len(pcm), capGen)
	}

	// Put Core into healthy state and seed active PTT lease for positive/negative fencing checks.
	probeGen, _ := app.Core.exclHealth.BeginVerifying()
	app.Core.exclHealth.RecordObservation(probeGen, 1, privacy.ExclusionVerified, privacy.SelfPollutionResult{}, nil)
	app.Core.pttMu.Lock()
	app.Core.pttLease = PTTLease{Active: true, Source: PTTSourceQuickInput, SessionID: "sess-a", Epoch: ep, Token: 1}
	app.Core.pttMu.Unlock()

	staleGen := app.vadPrestartGen.Add(1)
	app.vadPrestartActive.Store(true)
	staleCtx, staleCancel := context.WithCancel(context.Background())
	app.vadPrestartMu.Lock()
	app.vadPrestartCancel = staleCancel
	app.vadPrestartMu.Unlock()
	// Abort advances vadPrestartGen, clears vadPrestartActive, cancels staleCtx, and bumps captureGen.
	app.cancelVADPrestart(true)
	mic.Abort()
	if mic.CurrentCaptureGen() <= capGen {
		t.Fatalf("expected mic captureGen to advance after Abort: got %d want > %d", mic.CurrentCaptureGen(), capGen)
	}
	if app.execVADPrestartIfCurrent(staleGen, staleCtx, ep, pcm, capGen) {
		t.Fatal("delayed prestart after Abort must be rejected by generation fencing")
	}
	tr.mu.Lock()
	calls := tr.calls
	tr.mu.Unlock()
	if calls != 0 {
		t.Fatalf("expected 0 speculative Transcribe calls after Abort, got %d", calls)
	}

	// 3. SessionCore.PrestartSpeculativeSTT blocks when privacy paused or exclusion health cannot upload.
	app.Core.SetPrivacyPaused(true)
	if app.Core.PrestartSpeculativeSTT(context.Background(), pcm) {
		t.Fatal("expected PrestartSpeculativeSTT rejected while privacy paused")
	}
	app.Core.SetPrivacyPaused(false)
	freshExcl := privacy.NewExclusionHealthMachine(time.Now)
	origExcl := app.Core.exclHealth
	app.Core.exclHealth = freshExcl // HealthUnknown -> CanUpload() == false
	if app.Core.PrestartSpeculativeSTT(context.Background(), pcm) {
		t.Fatal("expected PrestartSpeculativeSTT rejected when exclHealth cannot upload")
	}
	app.Core.exclHealth = origExcl
	if !app.Core.PrestartSpeculativeSTT(context.Background(), pcm) {
		t.Fatal("expected PrestartSpeculativeSTT accepted when exclHealth is healthy and privacy is unpaused")
	}
	select {
	case <-tr.started:
	case <-time.After(time.Second):
		t.Fatal("expected speculative transcriber invoked when healthy and unpaused")
	}
}

func TestV092_FinalAuditVerifyingOverlayStepOverflowAndVoiceAckConsent(t *testing.T) {
	// 1. ExecTaskStatus.Stage == "verifying" triggers OverlayManager verifying visual and clears cleanly.
	app, _, _, _ := newV075ExecTestApp(t, config.ShareConfig{
		DefaultShareMode:     domain.SharePinnedDisplay,
		AuthorizedDisplayIDs: []string{"disp-main"},
	})
	ovMgr := NewOverlayManager(1, false)
	defer ovMgr.Close()
	if _, err := ovMgr.BindDisplay("disp-main", domain.Size{Width: 1280, Height: 720}, domain.Point{}, 1); err != nil {
		t.Fatalf("BindDisplay: %v", err)
	}
	app.OverlayManager = ovMgr
	app.execVisualMu.Lock()
	app.execVisualBrokerEpoch = 2
	app.execVisualLastExecPt = domain.Point{X: 300, Y: 220}
	app.execVisualMu.Unlock()
	app.execTaskMu.Lock()
	app.execTaskGen = 99
	app.execTaskJobID = "job-v"
	app.execTaskMu.Unlock()

	app.applyExecTaskStatusForGen(99, uiclient.ExecTaskStatus{
		TaskID:    "t-v",
		JobID:     "job-v",
		State:     "running",
		Stage:     "verifying",
		StepCount: 2,
		MaxSteps:  15,
	})
	_, fb, tok := app.OverlayManager.CurrentExecutionVisual()
	if fb == nil || fb.Phase != "verifying" || tok == 0 {
		t.Fatalf("expected active verifying overlay visual, got fb=%+v tok=%d", fb, tok)
	}
	if fb.Target.X != 300 || fb.Target.Y != 220 {
		t.Fatalf("expected verifying overlay anchored at last exec point (300,220), got %+v", fb.Target)
	}
	// Switching back to executing clears the verifying visual.
	app.applyExecTaskStatusForGen(99, uiclient.ExecTaskStatus{
		TaskID:    "t-v",
		JobID:     "job-v",
		State:     "running",
		Stage:     "executing",
		StepCount: 3,
		MaxSteps:  15,
	})
	if _, fbAfter, _ := app.OverlayManager.CurrentExecutionVisual(); fbAfter != nil && fbAfter.Phase == "verifying" {
		t.Fatalf("expected verifying overlay cleared after switching to executing, got %+v", fbAfter)
	}

	// 2. stepCount > maxSteps never renders malformed "18/15" in stage or tray labels across all 8 languages.
	for _, lang := range all8GateLangs {
		wantStep := fmt.Sprintf(v090Label(lang, "island_step_fmt"), 18)
		gotStage := formatExecTaskStage(lang, uiclient.ExecTaskStatus{
			State:     "running",
			Stage:     "executing",
			StepCount: 18,
			MaxSteps:  15,
		})
		if strings.Contains(gotStage, "18/15") || gotStage != wantStep {
			t.Fatalf("formatExecTaskStage(%s, 18/15) = %q, want %q without 18/15", lang, gotStage, wantStep)
		}
		gotTray := formatTrayExecLabel(lang, uiclient.ExecTaskStatus{
			State:     "running",
			StepCount: 18,
			MaxSteps:  15,
		}, 12*time.Second)
		if strings.Contains(gotTray, "18/15") || !strings.Contains(gotTray, wantStep) {
			t.Fatalf("formatTrayExecLabel(%s, 18/15) = %q, want %q without 18/15", lang, gotTray, wantStep)
		}
	}

	// 3. Soft gain conversion clamps & applies 0.55 attenuation.
	pcm := make([]byte, 4)
	binary.LittleEndian.PutUint16(pcm[0:2], uint16(10000))
	binary.LittleEndian.PutUint16(pcm[2:4], uint16(uint16(0xFFFF-9999))) // -10000
	soft := pcm16LEToSoftFloat32(pcm, voiceAckCueGain)
	if len(soft) != 2 {
		t.Fatalf("pcm16LEToSoftFloat32 len=%d, want 2", len(soft))
	}
	wantPos := (float32(10000) / 32768.0) * 0.55
	if math.Abs(float64(soft[0]-wantPos)) > 1e-4 {
		t.Fatalf("soft[0]=%v, want ~%v", soft[0], wantPos)
	}

	// 4. Remote TTS requires explicit ThirdPartyAIConsent; loopback is allowed.
	remoteCfg := config.DefaultConfig()
	remoteCfg.UI.VoiceAckCue = true
	remoteCfg.Speech.TTSEnabled = true
	remoteCfg.Speech.TTSProvider = config.SpeechTTSOpenAICompat
	remoteCfg.Speech.TTSBaseURL = "https://api.openai.com/v1"
	if hasTTSThirdPartyConsent(remoteCfg) {
		t.Fatal("expected unconsented remote TTS rejected")
	}
	player, err := mygoadapter.NewStreamingPlayer(media.DefaultPlaybackSampleRate, 1, time.Second, 1)
	if err != nil {
		t.Fatalf("NewStreamingPlayer: %v", err)
	}
	defer player.Close()
	app.player = player
	app.Core.opMu.Lock()
	app.Core.cfg = remoteCfg
	app.Core.opMu.Unlock()
	if _, err := app.Core.NewConfiguredTTSClient(); !errors.Is(err, ErrThirdPartyAIConsentRequired) {
		t.Fatalf("expected ErrThirdPartyAIConsentRequired for unconsented remote TTS, got %v", err)
	}
	app.setExecMode(true, "")
	app.turnBusy.Store(true)
	app.speakVoiceAckCueAsync(app.currentExecVoiceCancelGen())
	remoteCfg.Privacy.GrantAIProviderConsent("openai:text")
	if !hasTTSThirdPartyConsent(remoteCfg) {
		t.Fatal("expected consented remote TTS accepted")
	}

	// Loopback TTS via speakVoiceAckCueAsync uses PlayCueFloat32 (non-interrupting) and respects active state.
	var ttsHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ttsHits.Add(1)
		out := make([]byte, 480) // 10ms @ 24kHz PCM16
		binary.LittleEndian.PutUint16(out[0:2], uint16(8000))
		_, _ = w.Write(out)
	}))
	defer srv.Close()
	loopCfg := config.DefaultConfig()
	loopCfg.UI.VoiceAckCue = true
	loopCfg.Speech.TTSEnabled = true
	loopCfg.Speech.TTSProvider = config.SpeechTTSLocalHTTP
	loopCfg.Speech.TTSBaseURL = srv.URL + "/v1"
	app.Core.opMu.Lock()
	app.Core.cfg = loopCfg
	app.Core.opMu.Unlock()
	app.speakVoiceAckCueAsync(app.currentExecVoiceCancelGen())
	deadline := time.Now().Add(time.Second)
	for ttsHits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if ttsHits.Load() != 1 {
		t.Fatalf("expected loopback TTS hit once, got %d", ttsHits.Load())
	}
	deadline = time.Now().Add(time.Second)
	for !player.Clock().IsEchoSuppressed() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !player.Clock().IsEchoSuppressed() {
		t.Fatal("expected PlayCueFloat32 to register echo suppression on PlaybackClock")
	}

	// 5. CommitPTT fires OnPTTAudioCommitted strictly AFTER StopAndCommit returns.
	var seqMu sync.Mutex
	var events []string
	om := &orderCommitMic{
		frames: []tutor.AudioFrame{{SessionID: "sess-ptt", Epoch: 1, PCM16: make([]byte, 320)}},
		onStop: func() {
			seqMu.Lock()
			events = append(events, "mic_stopped")
			seqMu.Unlock()
		},
	}
	core2 := NewSessionCore(SessionCoreOptions{
		ConfigStore:    app.Core.cfgStore,
		Secrets:        newFakeSecretStore(),
		Mic:            om,
		OverlayManager: ovMgr,
		Callbacks: SessionCoreCallbacks{
			OnPTTAudioCommitted: func(PTTSource) {
				seqMu.Lock()
				events = append(events, "earcon_ack")
				seqMu.Unlock()
			},
		},
	})
	t.Cleanup(func() { core2.Close() })
	cfg2 := config.DefaultConfig()
	cfg2.Provider.Active = config.ProviderMock
	cfg2.Share.DefaultShareMode = domain.ShareDisabled
	cfg2.Audio.MicEnabled = true
	core2.opMu.Lock()
	core2.cfg = cfg2
	core2.opMu.Unlock()
	if err := core2.StartLiveSession(context.Background()); err != nil {
		t.Fatalf("StartLiveSession: %v", err)
	}
	pol2, ok := core2.ActivePolicy()
	if !ok {
		t.Fatal("expected active live session policy")
	}
	core2.opMu.Lock()
	ep2 := core2.activeEngine.CurrentEpoch()
	core2.opMu.Unlock()
	om.frames[0].SessionID = pol2.SessionID()
	om.frames[0].Epoch = ep2
	core2.pttMu.Lock()
	core2.pttLease = PTTLease{
		Active:    true,
		Source:    PTTSourceQuickInput,
		SessionID: pol2.SessionID(),
		Epoch:     ep2,
		Token:     7,
		StartedAt: time.Now(),
	}
	core2.pttMu.Unlock()
	if _, committed, err := core2.CommitPTT(context.Background(), PTTSourceQuickInput, 7); err != nil || !committed {
		t.Fatalf("CommitPTT: committed=%v err=%v", committed, err)
	}
	seqMu.Lock()
	gotEvents := slices.Clone(events)
	seqMu.Unlock()
	if len(gotEvents) != 2 || gotEvents[0] != "mic_stopped" || gotEvents[1] != "earcon_ack" {
		t.Fatalf("expected [mic_stopped earcon_ack], got %v", gotEvents)
	}
}

type orderCommitMic struct {
	frames []tutor.AudioFrame
	onStop func()
}

func (m *orderCommitMic) Start(string, uint64) error { return nil }
func (m *orderCommitMic) StopAndCommit() ([]tutor.AudioFrame, error) {
	if m.onStop != nil {
		m.onStop()
	}
	return m.frames, nil
}
func (m *orderCommitMic) Abort()       {}
func (m *orderCommitMic) Close() error { return nil }

type pointerCallRecord struct {
	prompt string
	hasPtr bool
	pt     domain.Point
}

type recordingPointerExecClient struct {
	stubExecTaskClient
	mu    sync.Mutex
	calls []pointerCallRecord
	ch    chan pointerCallRecord
}

func (r *recordingPointerExecClient) RunExecTaskWithPointer(_ context.Context, prompt, _ string, _ []string, maxSteps int, ptr *domain.Point) (uiclient.ExecTaskStatus, error) {
	rec := pointerCallRecord{prompt: prompt}
	if ptr != nil {
		rec.hasPtr = true
		rec.pt = *ptr
	}
	r.mu.Lock()
	r.calls = append(r.calls, rec)
	ch := r.ch
	r.mu.Unlock()
	if ch != nil {
		select {
		case ch <- rec:
		default:
		}
	}
	return uiclient.ExecTaskStatus{
		TaskID:   "task-ptr",
		JobID:    "job-ptr",
		State:    "completed",
		MaxSteps: maxSteps,
	}, nil
}

func TestV092_PTTPointerCaptureForwardingAndNoStaleLeak(t *testing.T) {
	app, _, _, _ := newV075ExecTestApp(t, config.ShareConfig{
		DefaultShareMode:     domain.SharePinnedDisplay,
		AuthorizedDisplayIDs: []string{"disp-main"},
	})
	app.setExecMode(true, "")
	ep := app.Epochs.Current()
	cfg := app.Core.Config()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = "http://127.0.0.1:11434/v1"
	cfg.Provider.CustomModel = "qwen2.5-vl"
	cfg.Planner.Enabled = true
	cfg.Planner.BaseURL = "http://127.0.0.1:11434/v1"
	cfg.Planner.Model = "qwen2.5-vl"
	cfg.Speech.STTEnabled = true
	cfg.Speech.STTProvider = config.SpeechSTTOpenAICompat
	cfg.Speech.STTBaseURL = "http://127.0.0.1:13305/v1"
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-ptr",
		Epoch:           ep,
		PinnedDisplayID: "disp-main",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	app.Core.opMu.Lock()
	app.Core.cfg = cfg
	app.Core.activePolicy = &pol
	app.Core.activeTranscriptCap = realtime.UserTranscriptBatchFinal
	app.Core.opMu.Unlock()

	client := &recordingPointerExecClient{ch: make(chan pointerCallRecord, 8)}
	app.execTaskClientOverride = client

	var curMu sync.Mutex
	curPt := domain.Point{X: 412.5, Y: 288.25}
	curOK := true
	app.setCursorPointFn(func() (domain.Point, bool) {
		curMu.Lock()
		defer curMu.Unlock()
		return curPt, curOK
	})
	setCur := func(pt domain.Point, ok bool) {
		curMu.Lock()
		curPt = pt
		curOK = ok
		curMu.Unlock()
	}

	waitExecIdle := func() {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			app.execTaskMu.Lock()
			busy := app.execTaskSubmitting || app.execTaskCancel != nil || app.execTaskJobID != ""
			app.execTaskMu.Unlock()
			if !busy {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatal("timed out waiting for previous exec task submission to finish")
	}

	// 1. PTT captures pointer at commit time; later cursor drift before transcript arrives does NOT overwrite it.
	app.markExplicitPTTCommit()
	setCur(domain.Point{X: 999, Y: 888}, true)
	app.handleUserTranscript(ep, "turn-ptr-1", "click this button")
	select {
	case rec := <-client.ch:
		if !rec.hasPtr || rec.pt.X != 412.5 || rec.pt.Y != 288.25 {
			t.Fatalf("expected captured PTT pointer (412.5, 288.25), got %+v", rec)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for PTT RunExecTaskWithPointer")
	}
	waitExecIdle()

	// 2. Subsequent pure typed submission MUST pass nil pointer even with live cursor available.
	app.turnBusy.Store(false)
	if _, err := app.SubmitActivePrompt(context.Background(), "typed task"); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("SubmitActivePrompt: %v", err)
	}
	select {
	case rec := <-client.ch:
		if rec.hasPtr {
			t.Fatalf("pure typed submission must pass nil pointer, got %+v", rec)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for typed RunExecTaskWithPointer")
	}
	waitExecIdle()

	// 3. Cancel clears stashed PTT pointer so neither typed nor cursorless voice reuses it.
	setCur(domain.Point{X: 300, Y: 400}, true)
	app.markExplicitPTTCommit()
	app.handleCancelUnifiedMic()
	setCur(domain.Point{}, false)
	app.turnBusy.Store(false)
	app.handleUserTranscript(ep, "turn-ptr-after-cancel", "click again")
	select {
	case rec := <-client.ch:
		if rec.hasPtr {
			t.Fatalf("cancelled PTT pointer must not be reused, got %+v", rec)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for post-cancel RunExecTaskWithPointer")
	}
	waitExecIdle()

	// 4. Mismatched sessionID or epoch cannot consume another turn's pointer.
	setCur(domain.Point{X: 222, Y: 333}, true)
	app.markExplicitPTTCommitFor("sess-other", ep)
	if got := app.consumePTTPointer(ep); got != nil {
		t.Fatalf("expected mismatched sessionID to return nil pointer, got %+v", got)
	}
	app.markExplicitPTTCommitFor("sess-ptr", ep+1)
	if got := app.consumePTTPointer(ep); got != nil {
		t.Fatalf("expected mismatched epoch to return nil pointer, got %+v", got)
	}

	// 5. Non-finite cursor point is ignored cleanly.
	setCur(domain.Point{X: math.NaN(), Y: 10}, true)
	app.markExplicitPTTCommit()
	app.turnBusy.Store(false)
	app.handleUserTranscript(ep, "turn-ptr-nan", "click invalid")
	select {
	case rec := <-client.ch:
		if rec.hasPtr {
			t.Fatalf("non-finite pointer must be dropped, got %+v", rec)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for NaN pointer RunExecTaskWithPointer")
	}
}

func TestV092_DiskFullI18nAll8Languages(t *testing.T) {
	rawErrors := []string{
		"disk_full: local_stt insufficient free disk space",
		"disk_full: write temp archive",
		"local_disk_full",
		"no space left on device",
		"There is not enough space on the disk.",
		"disk full",
		"insufficient disk space",
	}
	for _, lang := range all8GateLangs {
		want := strings.TrimSpace(v092Label(lang, "disk_full_err"))
		if want == "" || want == "disk_full_err" {
			t.Fatalf("missing disk_full_err for %s", lang)
		}
		if isNonHanLang(lang) && containsHan(want) {
			t.Fatalf("disk_full_err for %s contains forbidden Han: %q", lang, want)
		}
		if (lang == LangZH || lang == LangZHTW) && findNonWhitelistedEnglishLeak(want) != "" {
			t.Fatalf("disk_full_err for %s leaks English prose: %q", lang, want)
		}
		for _, raw := range rawErrors {
			if gotLLM := localizeLocalLLMError(lang, raw); gotLLM != want {
				t.Fatalf("localizeLocalLLMError(%s, %q) = %q, want %q", lang, raw, gotLLM, want)
			}
			if gotSTT := localizeLocalSTTError(lang, raw); gotSTT != want {
				t.Fatalf("localizeLocalSTTError(%s, %q) = %q, want %q", lang, raw, gotSTT, want)
			}
			code := classifyLocalSTTUIError(errors.New(raw))
			if code != "local_stt_err:disk_full" {
				t.Fatalf("classifyLocalSTTUIError(%q) = %q, want local_stt_err:disk_full", raw, code)
			}
			if gotFromCode := localizeLocalSTTError(lang, code); gotFromCode != want {
				t.Fatalf("localizeLocalSTTError(%s, %q) = %q, want %q", lang, code, gotFromCode, want)
			}
		}
	}
}
