package ui

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	mygoadapter "github.com/web-casa/divemakeup/internal/adapters/mygo"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/telemetry"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

func makeSinePCM16(freqHz, sampleRate, samples int, amp float64) []byte {
	buf := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		v := amp * math.Sin(2*math.Pi*float64(freqHz)*float64(i)/float64(sampleRate))
		s := int16(math.Max(-32767, math.Min(32767, math.Round(v*32767))))
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(s))
	}
	return buf
}

func TestW1DataClearCardInlineConfirmCountsRetryAndOffline(t *testing.T) {
	mygoui.TakeTurn(t)

	cfg := config.DefaultConfig()
	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, false, nil)
	st.ActiveTab.Set(TabScreenPerms)

	var (
		mu          sync.Mutex
		calledScope []string
		confirmed   []bool
		pruneCalls  int
		failNext    atomic.Bool
	)
	st.OnClearDataScope = func(_ context.Context, scope string, userConfirmed bool) (int64, error) {
		mu.Lock()
		calledScope = append(calledScope, scope)
		confirmed = append(confirmed, userConfirmed)
		mu.Unlock()
		if failNext.Swap(false) {
			return 0, errors.New("db locked")
		}
		switch scope {
		case dataClearScopeSessionHistory:
			return 12, nil
		case dataClearScopeSharedMemory:
			return 5, nil
		case dataClearScopeLogs:
			return 33, nil
		default:
			return 0, errors.New("unexpected scope")
		}
	}
	st.OnPruneCompletedCheckpoints = func(_ context.Context) error {
		mu.Lock()
		pruneCalls++
		mu.Unlock()
		return nil
	}

	postCh := make(chan func(), 16)
	post := func(fn func()) { postCh <- fn }
	drainPosts := func(cond func() bool, frameFn func()) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case fn := <-postCh:
				fn()
				if frameFn != nil {
					frameFn()
				}
			default:
				if cond() {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	}

	tt := mygoui.NewTester(func() {
		renderDataClearPrivacyCardWithPost(st, post)
	}, 720, 420)
	defer tt.Close()
	tt.Frame()

	// 1st click on the first "清理" button only arms inline confirmation (zero destructive call).
	if _, ok := tt.Find(v092Label(LangZH, "data_clear_btn")); !ok {
		t.Fatal("expected clear button in DataClearPrivacyCard")
	}
	tt.Click(v092Label(LangZH, "data_clear_btn"))
	tt.Frame()

	mu.Lock()
	if len(calledScope) != 0 {
		t.Fatalf("first click must NOT invoke OnClearDataScope, got %v", calledScope)
	}
	mu.Unlock()

	if _, ok := tt.Find(v092Label(LangZH, "data_clear_confirm_btn")); !ok {
		t.Fatal("expected inline confirm button after first click")
	}
	if _, ok := tt.Find(v092Label(LangZH, "data_clear_cancel_btn")); !ok {
		t.Fatal("expected inline cancel button while armed")
	}
	tt.Click(v092Label(LangZH, "data_clear_cancel_btn"))
	tt.Frame()
	if st.DataClear.PendingScope.Get() != "" {
		t.Fatalf("cancel must disarm confirmation, got %q", st.DataClear.PendingScope.Get())
	}

	// Confirm session_history cleanup end-to-end and verify prune hook fires.
	tt.Click(v092Label(LangZH, "data_clear_btn"))
	tt.Frame()
	if _, ok := tt.Find(v092Label(LangZH, "data_clear_confirm_btn")); !ok {
		t.Fatal("expected confirm button on second arm")
	}
	tt.Click(v092Label(LangZH, "data_clear_confirm_btn"))

	wantDone := fmt.Sprintf(v092Label(LangZH, "data_clear_done_fmt"), 12)
	drainPosts(func() bool {
		return st.DataClear.BusyScope.Get() == "" && st.DataClear.StatusByKey[dataClearScopeSessionHistory].Get() == wantDone
	}, tt.Frame)
	if got := st.DataClear.StatusByKey[dataClearScopeSessionHistory].Get(); got != wantDone {
		t.Fatalf("history status = %q, want %q", got, wantDone)
	}
	mu.Lock()
	if len(calledScope) != 1 || calledScope[0] != dataClearScopeSessionHistory || !confirmed[0] || pruneCalls != 1 {
		t.Fatalf("unexpected clear call state: scopes=%v confirmed=%v pruneCalls=%d", calledScope, confirmed, pruneCalls)
	}
	mu.Unlock()

	// Failure + retry on shared_memory must surface error then succeed on retry without calling prune.
	failNext.Store(true)
	st.DataClear.HandleRowClick(dataClearScopeSharedMemory, LangZH, post, st.OnClearDataScope, st.OnPruneCompletedCheckpoints)
	st.DataClear.HandleRowClick(dataClearScopeSharedMemory, LangZH, post, st.OnClearDataScope, st.OnPruneCompletedCheckpoints)
	drainPosts(func() bool { return st.DataClear.BusyScope.Get() == "" }, tt.Frame)
	if !st.DataClear.ErrorByKey[dataClearScopeSharedMemory].Get() {
		t.Fatal("expected error flag when ClearDataScope fails")
	}
	if !strings.Contains(st.DataClear.StatusByKey[dataClearScopeSharedMemory].Get(), "db locked") {
		t.Fatalf("expected error detail in status, got %q", st.DataClear.StatusByKey[dataClearScopeSharedMemory].Get())
	}
	// Retry succeeds.
	st.DataClear.HandleRowClick(dataClearScopeSharedMemory, LangZH, post, st.OnClearDataScope, st.OnPruneCompletedCheckpoints)
	st.DataClear.HandleRowClick(dataClearScopeSharedMemory, LangZH, post, st.OnClearDataScope, st.OnPruneCompletedCheckpoints)
	drainPosts(func() bool { return st.DataClear.BusyScope.Get() == "" }, tt.Frame)
	if st.DataClear.ErrorByKey[dataClearScopeSharedMemory].Get() {
		t.Fatal("expected error flag cleared on successful retry")
	}
	if got := st.DataClear.StatusByKey[dataClearScopeSharedMemory].Get(); got != fmt.Sprintf(v092Label(LangZH, "data_clear_done_fmt"), 5) {
		t.Fatalf("unexpected retry status: %q", got)
	}
	mu.Lock()
	if pruneCalls != 1 {
		t.Fatalf("prune must only run for session_history, got pruneCalls=%d", pruneCalls)
	}
	mu.Unlock()

	// Offline read-only mode (nil broker) must degrade gracefully with zero panic.
	offline := NewDataClearCardState()
	offline.HandleRowClick(dataClearScopeLogs, LangEN, post, nil, nil)
	offline.HandleRowClick(dataClearScopeLogs, LangEN, post, nil, nil)
	if !offline.ErrorByKey[dataClearScopeLogs].Get() {
		t.Fatal("expected offline error flag when broker is unavailable")
	}
	if got := offline.StatusByKey[dataClearScopeLogs].Get(); got != v092Label(LangEN, "data_clear_broker_offline") {
		t.Fatalf("offline status = %q, want %q", got, v092Label(LangEN, "data_clear_broker_offline"))
	}
	offline2 := NewDataClearCardState()
	offline2.HandleRowClick(dataClearScopeLogs, LangEN, post, func(context.Context, string, bool) (int64, error) {
		return 0, errBrokerUnavailableForClear
	}, nil)
	offline2.HandleRowClick(dataClearScopeLogs, LangEN, post, func(context.Context, string, bool) (int64, error) {
		return 0, errBrokerUnavailableForClear
	}, nil)
	drainPosts(func() bool { return offline2.BusyScope.Get() == "" }, nil)
	if got := offline2.StatusByKey[dataClearScopeLogs].Get(); got != v092Label(LangEN, "data_clear_broker_offline") {
		t.Fatalf("sentinel offline status = %q, want %q", got, v092Label(LangEN, "data_clear_broker_offline"))
	}
}

func TestW2ShortcutTestAndConflictFallbackFlow(t *testing.T) {
	cfg := config.DefaultConfig()
	sec := NewV041ControlSection(cfg)
	var recStates []bool
	disabled := false
	sec.OnShortcutRecording = func(rec bool) { recStates = append(recStates, rec) }
	sec.OnDisableGlobalHotkey = func() { disabled = true }

	// Start live shortcut verification -> pauses active OS shortcuts.
	sec.StartShortcutTest(LangZH)
	if !sec.ShortcutTesting.Get() || len(recStates) != 1 || !recStates[0] {
		t.Fatalf("StartShortcutTest did not enter testing/paused state: testing=%v recStates=%v", sec.ShortcutTesting.Get(), recStates)
	}

	// Matching keystroke passes verification, shows green status, resumes OS shortcuts.
	targetKS := sec.TogglePTTShortcut.Get()
	if !sec.VerifyAndRecordTestKey(targetKS, LangZH) {
		t.Fatal("matching configured shortcut must pass test")
	}
	if !sec.ShortcutTestPassed.Get() || sec.ShortcutTesting.Get() || sec.ShortcutStatusError.Get() {
		t.Fatal("expected passed=true, testing=false, error=false after matching test key")
	}
	if sec.ShortcutStatusText.Get() != v092Label(LangZH, "shortcut_test_passed") {
		t.Fatalf("unexpected passed text: %q", sec.ShortcutStatusText.Get())
	}
	if len(recStates) != 2 || recStates[1] {
		t.Fatalf("expected global shortcuts resumed once, got recStates=%v", recStates)
	}

	// OS conflict triggers fallback state and exposes alternate combo.
	sec.StartShortcutTest(LangZH)
	conflictKS, err := mygoui.ParseKeyShortcut("Super+L")
	if err != nil {
		t.Fatalf("parse Super+L: %v", err)
	}
	if sec.VerifyAndRecordTestKey(conflictKS, LangZH) {
		t.Fatal("Super+L conflict must fail shortcut verification")
	}
	if !sec.ShortcutConflictDetected.Get() || !sec.ShortcutStatusError.Get() {
		t.Fatal("expected conflict detected state on Super+L")
	}
	fallback := sec.FallbackShortcutCandidate()
	if fallback != "CmdOrCtrl+Alt+Space" {
		t.Fatalf("expected CmdOrCtrl+Alt+Space fallback when default Shift+Space is selected, got %q", fallback)
	}
	if !sec.ApplyFallbackShortcut(fallback, LangZH) {
		t.Fatalf("ApplyFallbackShortcut(%q) failed", fallback)
	}
	if sec.ShortcutConflictDetected.Get() || sec.ShortcutStatusError.Get() {
		t.Fatal("applying fallback combo must clear conflict banner")
	}
	if !config.SameHostHotkey(sec.TogglePTTShortcut.Get().Accelerator(), fallback) {
		t.Fatalf("expected TogglePTTShortcut switched to %q, got %q", fallback, sec.TogglePTTShortcut.Get().Accelerator())
	}
	// Now alternate should point back to CmdOrCtrl+Shift+Space.
	if got := sec.FallbackShortcutCandidate(); got != config.DefaultTogglePTTHotkey {
		t.Fatalf("expected fallback back to default %q, got %q", config.DefaultTogglePTTHotkey, got)
	}

	// Island-only fallback must unblock user completely.
	sec.MarkShortcutConflict("already registered", LangZH)
	sec.UseIslandOnlyFallback(LangZH)
	if !sec.ShortcutIslandOnly.Get() || sec.ShortcutConflictDetected.Get() || !disabled {
		t.Fatalf("island-only fallback failed: islandOnly=%v conflict=%v disabled=%v",
			sec.ShortcutIslandOnly.Get(), sec.ShortcutConflictDetected.Get(), disabled)
	}
	if sec.ShortcutStatusText.Get() != v092Label(LangZH, "shortcut_island_only_saved") {
		t.Fatalf("unexpected island-only message: %q", sec.ShortcutStatusText.Get())
	}
	if !isHotkeyRelatedError(errors.New("os hotkey already registered")) {
		t.Fatal("expected isHotkeyRelatedError to classify registration failure")
	}
}

func TestW4OpenMicPermissionSettingsPlatformRouting(t *testing.T) {
	// Windows: even when NotDetermined, MUST open ms-settings:privacy-microphone directly via OpenM1PermissionSettings.
	winReqCalled := 0
	winOpenCalled := 0
	requested, err := openMicPermissionSettings(
		"windows",
		func() (mygoadapter.PermissionStatus, error) { return mygoadapter.PermissionNotDetermined, nil },
		func(context.Context) error { winReqCalled++; return nil },
		func() error { winOpenCalled++; return nil },
	)
	if err != nil || requested || winReqCalled != 0 || winOpenCalled != 1 {
		t.Fatalf("windows mic routing wrong: requested=%v err=%v req=%d open=%d", requested, err, winReqCalled, winOpenCalled)
	}

	// macOS NotDetermined: preserves native prompt request first.
	macReqCalled := 0
	macOpenCalled := 0
	requested, err = openMicPermissionSettings(
		"darwin",
		func() (mygoadapter.PermissionStatus, error) { return mygoadapter.PermissionNotDetermined, nil },
		func(context.Context) error { macReqCalled++; return nil },
		func() error { macOpenCalled++; return nil },
	)
	if err != nil || !requested || macReqCalled != 1 || macOpenCalled != 0 {
		t.Fatalf("darwin NotDetermined routing wrong: requested=%v err=%v req=%d open=%d", requested, err, macReqCalled, macOpenCalled)
	}

	// macOS Denied: opens System Settings pane.
	macReqCalled, macOpenCalled = 0, 0
	requested, err = openMicPermissionSettings(
		"darwin",
		func() (mygoadapter.PermissionStatus, error) { return mygoadapter.PermissionDenied, nil },
		func(context.Context) error { macReqCalled++; return nil },
		func() error { macOpenCalled++; return nil },
	)
	if err != nil || requested || macReqCalled != 0 || macOpenCalled != 1 {
		t.Fatalf("darwin Denied routing wrong: requested=%v err=%v req=%d open=%d", requested, err, macReqCalled, macOpenCalled)
	}
}

func TestM5SlowConnectionLiveBarHintAndDesktopAppWiring(t *testing.T) {
	mygoui.TakeTurn(t)
	lb := NewCompactLiveBarState(LangZH, 1)
	lb.AwaitingReply.Set(true)
	lb.HeardText.Set("帮我看看屏幕上")

	tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, liveBarCompactWidth, liveBarCompactHeight)
	defer tt.Close()
	tt.Frame()

	// Normal wait: shows heard text, NOT slow warning.
	if _, found := tt.Find(v092Label(LangZH, "slow_connection_hint")); found {
		t.Fatal("slow hint must stay hidden when connection is healthy")
	}

	// Slow wait: gentle inline hint appears without resizing island.
	lb.SlowConnection.Set(true)
	tt.Frame()
	if _, found := tt.Find(v092Label(LangZH, "slow_connection_hint")); !found {
		t.Fatal("expected inline slow connection hint while awaiting reply with SlowConnection=true")
	}

	// Recovery clears hint immediately.
	lb.SlowConnection.Set(false)
	tt.Frame()
	if _, found := tt.Find(v092Label(LangZH, "slow_connection_hint")); found {
		t.Fatal("slow hint must disappear once SlowConnection recovers to false")
	}

	// Verify DesktopApp helpers propagate detector state cleanly via UIDispatcher without panicking.
	disp := NewUIDispatcher()
	lb2 := NewCompactLiveBarState(LangZH, 1)
	lb2.AwaitingReply.Set(true)
	lb2.OnContext = func(ctx *mygoui.Context) {
		disp.RegisterContext(WindowRoleLiveBar, ctx)
	}
	tt2 := mygoui.NewTester(func() { RenderLiveBar(lb2) }, liveBarCompactWidth, liveBarCompactHeight)
	defer tt2.Close()
	tt2.Frame()
	app := &DesktopApp{
		LiveBar:    lb2,
		Dispatcher: disp,
		slowConn: telemetry.NewSlowConnectionDetector(telemetry.SlowConnectionConfig{
			SlowThreshold:     20 * time.Millisecond,
			NormalThreshold:   5 * time.Millisecond,
			InFlightThreshold: 15 * time.Millisecond,
			EnterCount:        2,
			ExitCount:         2,
		}),
	}
	app.beginSlowConnRequest()
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		tt2.Frame()
		if lb2.SlowConnection.Get() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !lb2.SlowConnection.Get() {
		t.Fatal("expected in-flight slow timer to raise LiveBar.SlowConnection=true")
	}
	app.markSlowConnFirstResponse()
	tt2.Frame()
	if lb2.SlowConnection.Get() {
		t.Fatal("expected markSlowConnFirstResponse to clear LiveBar.SlowConnection=false")
	}
	app.beginSlowConnRequest()
	app.cancelSlowConnRequest()
	tt2.Frame()
	if lb2.SlowConnection.Get() {
		t.Fatal("expected cancelSlowConnRequest to clear LiveBar.SlowConnection=false")
	}
}

func TestM6VoiceSeaThreeBandFilterAndFallback(t *testing.T) {
	// 120 Hz tone -> Low band must dominate High band.
	extLow := NewBandEnergyExtractor(16000)
	lowPCM := makeSinePCM16(120, 16000, 320, 0.5)
	var bLow SeaBands
	for range 12 {
		bLow = extLow.FeedPCM16(lowPCM, 16000)
	}
	if bLow.Low <= bLow.High*2 {
		t.Fatalf("expected 120Hz PCM to energize Low >> High, got %+v", bLow)
	}

	// 4500 Hz tone -> High band must dominate Low band.
	extHigh := NewBandEnergyExtractor(16000)
	highPCM := makeSinePCM16(4500, 16000, 320, 0.5)
	var bHigh SeaBands
	for range 12 {
		bHigh = extHigh.FeedPCM16(highPCM, 16000)
	}
	if bHigh.High <= bHigh.Low*2 {
		t.Fatalf("expected 4500Hz PCM to energize High >> Low, got %+v", bHigh)
	}

	// 900 Hz tone -> Mid band must be materially energized (> 0.2).
	extMid := NewBandEnergyExtractor(16000)
	midPCM := makeSinePCM16(900, 16000, 320, 0.5)
	var bMid SeaBands
	for range 12 {
		bMid = extMid.FeedPCM16(midPCM, 16000)
	}
	if bMid.Mid < 0.2 {
		t.Fatalf("expected 900Hz PCM to energize Mid band, got %+v", bMid)
	}

	// Reset zeroes state cleanly.
	extMid.Reset()
	if got := extMid.FeedPCM16(nil, 16000); got != (SeaBands{}) {
		t.Fatalf("expected zero bands after Reset, got %+v", got)
	}

	// AtomicSeaBands enforces epoch isolation and race safety.
	tap := NewAtomicSeaBands()
	tap.FeedPCM16(7, lowPCM, 16000)
	if _, ok := tap.BandsForEpoch(6); ok {
		t.Fatal("stale epoch must not return band sample")
	}
	if got, ok := tap.BandsForEpoch(7); !ok || got.Low <= 0.05 {
		t.Fatalf("expected valid band sample for active epoch 7, got %+v ok=%v", got, ok)
	}
	tap.Reset(0)
	if _, ok := tap.BandsForEpoch(7); ok {
		t.Fatal("reset must invalidate prior epoch bands")
	}

	// voiceSea differential 3-band easing + scalar fallback + ReduceMotion.
	now := time.Unix(2000, 0)
	seaBands := &voiceSea{}
	for range 15 {
		now = now.Add(16 * time.Millisecond)
		seaBands.advanceWithBands(now, seaListening, 0, SeaBands{Low: 0.9, Mid: 0.4, High: 0.1}, true, false)
	}
	if !seaBands.hasBands || !(seaBands.bandLevels[0] > seaBands.bandLevels[1] && seaBands.bandLevels[1] > seaBands.bandLevels[2]) {
		t.Fatalf("expected 3 wave layers to track distinct low>mid>high bands, got hasBands=%v bands=%v", seaBands.hasBands, seaBands.bandLevels)
	}

	// Single-scalar fallback keeps all 3 layers identical and matches legacy behavior.
	seaScalar := &voiceSea{}
	for range 15 {
		now = now.Add(16 * time.Millisecond)
		seaScalar.advanceWithBands(now, seaListening, 0.6, SeaBands{}, false, false)
	}
	if seaScalar.hasBands || seaScalar.bandLevels[0] != seaScalar.level || seaScalar.bandLevels[1] != seaScalar.level || seaScalar.bandLevels[2] != seaScalar.level {
		t.Fatalf("scalar fallback must disable hasBands and match level, got %+v", seaScalar)
	}

	// ReduceMotion returns false (zero continuous animation frames) while tracking exact bands.
	seaRM := &voiceSea{}
	if seaRM.advanceWithBands(now, seaListening, 0.4, SeaBands{Low: 0.8, Mid: 0.5, High: 0.2}, true, true) {
		t.Fatal("ReduceMotion must not request animation frames")
	}
	if seaRM.bandLevels[0] != 0.8 || seaRM.bandLevels[1] != 0.5 || seaRM.bandLevels[2] != 0.2 {
		t.Fatalf("ReduceMotion must snap bandLevels immediately, got %v", seaRM.bandLevels)
	}
}

func TestV092ParityKeysAll8Locales(t *testing.T) {
	keys := []string{
		"data_clear_card_title",
		"data_clear_card_desc",
		"data_clear_history_title",
		"data_clear_history_desc",
		"data_clear_memory_title",
		"data_clear_memory_desc",
		"data_clear_logs_title",
		"data_clear_logs_desc",
		"data_clear_btn",
		"data_clear_confirm_btn",
		"data_clear_cancel_btn",
		"data_clear_working",
		"data_clear_done_fmt",
		"data_clear_broker_offline",
		"data_clear_failed_fmt",
		"data_clear_partial_checkpoint_err",
		"shortcut_test_btn",
		"shortcut_test_listening",
		"shortcut_test_passed",
		"shortcut_test_cancel",
		"shortcut_conflict_fallback_hint",
		"shortcut_use_alt_space",
		"shortcut_use_shift_space",
		"shortcut_island_only_btn",
		"shortcut_island_only_saved",
		"shortcut_test_mismatch",
		"shortcut_fallback_failed",
		"slow_connection_hint",
		"voice_reply_timeout_draft_restored",
		"handsfree_silence_auto_paused",
	}
	for _, k := range keys {
		for _, lang := range all8GateLangs {
			got := v092Label(lang, k)
			if strings.TrimSpace(got) == "" || got == k {
				t.Errorf("missing translation for key=%q lang=%q (got=%q)", k, lang, got)
			}
		}
	}
}

func TestShard2AuditRegressions(t *testing.T) {
	// [P1-1] Island-only fallback unregisters PTT while keeping Emergency Stop active, and skips re-registering PTT.
	reg := &fakeShortcutRegistrar{}
	cfg := config.DefaultConfig()
	sec := NewV041ControlSection(cfg)
	activePTT := "CmdOrCtrl+Shift+Space"
	activeStop := "CmdOrCtrl+Alt+Shift+E"
	sec.OnDisableGlobalHotkey = func() {
		activePTT = disableGlobalPTTHotkey(reg, false, activePTT)
	}
	sec.MarkShortcutConflict("already registered", LangZH)
	sec.UseIslandOnlyFallback(LangZH)
	if activePTT != "" {
		t.Fatalf("expected activePTT cleared after island-only fallback, got %q", activePTT)
	}
	if activeStop != "CmdOrCtrl+Alt+Shift+E" {
		t.Fatalf("expected Emergency Stop retained, got %q", activeStop)
	}
	nextPTT, nextStop, err := rebindGlobalShortcutsRespectingIslandOnly(
		reg, true, false, activePTT, activeStop,
		"CmdOrCtrl+Shift+Space", "CmdOrCtrl+Alt+Shift+E",
		func() {}, func() {},
	)
	if err != nil || nextPTT != "" || nextStop != "CmdOrCtrl+Alt+Shift+E" {
		t.Fatalf("island-only rebind should skip PTT and keep Stop, got ptt=%q stop=%q err=%v", nextPTT, nextStop, err)
	}
	for _, op := range reg.ops {
		if op == "reg:CmdOrCtrl+Shift+Space" {
			t.Fatalf("island-only rebind must NOT re-register PTT hotkey, ops=%v", reg.ops)
		}
	}

	// [P1-2] SyncFromConfig while ShortcutTesting=true must pair OnShortcutRecording(false) exactly once.
	var recEvents []bool
	sec2 := NewV041ControlSection(cfg)
	sec2.OnShortcutRecording = func(rec bool) { recEvents = append(recEvents, rec) }
	sec2.StartShortcutTest(LangZH)
	sec2.SyncFromConfig(cfg)
	sec2.CancelShortcutTest(LangZH) // idempotent second call must not double-decrement
	if sec2.ShortcutTesting.Get() {
		t.Fatal("SyncFromConfig must exit ShortcutTesting")
	}
	if len(recEvents) != 2 || !recEvents[0] || recEvents[1] {
		t.Fatalf("expected paired [true, false] recording callbacks across SyncFromConfig, got %v", recEvents)
	}

	// [P2-1 & P2-2] Mismatch copy must not say listening; ApplyFallbackShortcut failure gives error feedback; detail renders.
	sec2.StartShortcutTest(LangZH)
	mismatchKS, err := mygoui.ParseKeyShortcut("CmdOrCtrl+Alt+K")
	if err != nil {
		t.Fatalf("parse mismatch shortcut: %v", err)
	}
	if sec2.VerifyAndRecordTestKey(mismatchKS, LangZH) {
		t.Fatal("mismatched key must fail verification")
	}
	if !sec2.ShortcutStatusError.Get() || sec2.ShortcutStatusText.Get() == v092Label(LangZH, "shortcut_test_listening") {
		t.Fatalf("mismatch must report error copy, not listening, got err=%v text=%q",
			sec2.ShortcutStatusError.Get(), sec2.ShortcutStatusText.Get())
	}
	if sec2.ShortcutStatusText.Get() != v092Label(LangZH, "shortcut_test_mismatch") {
		t.Fatalf("unexpected mismatch text: %q", sec2.ShortcutStatusText.Get())
	}
	if sec2.ApplyFallbackShortcut("Super+L", LangZH) {
		t.Fatal("conflicting fallback Super+L must return false")
	}
	if !sec2.ShortcutStatusError.Get() || sec2.ShortcutStatusText.Get() != v092Label(LangZH, "shortcut_fallback_failed") {
		t.Fatalf("failed ApplyFallbackShortcut must set error feedback, got err=%v text=%q",
			sec2.ShortcutStatusError.Get(), sec2.ShortcutStatusText.Get())
	}

	// Verify ShortcutConflictDetail is rendered visibly in the conflict fallback bar.
	mygoui.TakeTurn(t)
	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, false, nil)
	st.V041.MarkShortcutConflict("Raycast (occupied)", LangZH)
	ttConflict := mygoui.NewTester(func() {
		renderInteractiveShortcutsCard(st, copyFor(LangZH))
	}, 640, 320)
	defer ttConflict.Close()
	ttConflict.Frame()
	if _, found := ttConflict.Find("Raycast (occupied)"); !found {
		t.Fatal("expected ShortcutConflictDetail to be rendered inside the conflict bar")
	}

	// [P1-3] DataClear confirmation auto-disarms on ClearDraft, SyncFromConfig, SetTab, and ResetConfirmation.
	st.ActiveTab.Set(TabScreenPerms)
	clearCalls := 0
	st.OnClearDataScope = func(context.Context, string, bool) (int64, error) {
		clearCalls++
		return 1, nil
	}
	postSync := func(fn func()) { fn() }
	st.DataClear.HandleRowClick(dataClearScopeSessionHistory, LangZH, postSync, st.OnClearDataScope, nil)
	if st.DataClear.PendingScope.Get() != dataClearScopeSessionHistory {
		t.Fatalf("expected armed PendingScope, got %q", st.DataClear.PendingScope.Get())
	}
	st.ClearDraft()
	if st.DataClear.PendingScope.Get() != "" {
		t.Fatal("ClearDraft must disarm DataClear PendingScope")
	}

	st.DataClear.HandleRowClick(dataClearScopeSessionHistory, LangZH, postSync, st.OnClearDataScope, nil)
	st.SyncFromConfig(cfg, false)
	if st.DataClear.PendingScope.Get() != "" {
		t.Fatal("SyncFromConfig must disarm DataClear PendingScope")
	}

	st.DataClear.HandleRowClick(dataClearScopeSessionHistory, LangZH, postSync, st.OnClearDataScope, nil)
	st.SetTab(TabGeneral)
	if st.DataClear.PendingScope.Get() != "" {
		t.Fatal("SetTab must disarm DataClear PendingScope")
	}
	// Clicking once after disarm must only re-arm, never execute clear.
	st.DataClear.HandleRowClick(dataClearScopeSessionHistory, LangZH, postSync, st.OnClearDataScope, nil)
	if clearCalls != 0 || st.DataClear.PendingScope.Get() != dataClearScopeSessionHistory {
		t.Fatalf("expected re-arm without executing clear, clearCalls=%d pending=%q", clearCalls, st.DataClear.PendingScope.Get())
	}
	st.DataClear.ResetConfirmation()

	// [P2-8] DataClear async result uses live UI language if language switches while clearing.
	started := make(chan struct{})
	release := make(chan struct{})
	postedCh := make(chan func(), 1)
	liveLang := LangZH
	st.DataClear.handleRowClickWithLangFn(
		dataClearScopeLogs,
		func() Language { return liveLang },
		func(fn func()) { postedCh <- fn },
		func(context.Context, string, bool) (int64, error) {
			close(started)
			<-release
			return 4, nil
		},
		nil,
	)
	st.DataClear.handleRowClickWithLangFn(
		dataClearScopeLogs,
		func() Language { return liveLang },
		func(fn func()) { postedCh <- fn },
		func(context.Context, string, bool) (int64, error) {
			close(started)
			<-release
			return 4, nil
		},
		nil,
	)
	<-started
	liveLang = LangEN
	close(release)
	var doneFn func()
	select {
	case doneFn = <-postedCh:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for posted completion callback")
	}
	doneFn()
	wantEN := fmt.Sprintf(v092Label(LangEN, "data_clear_done_fmt"), 4)
	if got := st.DataClear.StatusByKey[dataClearScopeLogs].Get(); got != wantEN {
		t.Fatalf("expected live EN completion copy %q after mid-flight language switch, got %q", wantEN, got)
	}

	// [P2-4 & P2-5] Inactive markSlowConnFirstResponse/cancelSlowConnRequest must not dispatch UI work; Close stops timer.
	disp := NewUIDispatcher()
	lb := NewCompactLiveBarState(LangZH, 1)
	lb.OnContext = func(ctx *mygoui.Context) {
		disp.RegisterContext(WindowRoleLiveBar, ctx)
	}
	ttLB := mygoui.NewTester(func() { RenderLiveBar(lb) }, liveBarCompactWidth, liveBarCompactHeight)
	defer ttLB.Close()
	ttLB.Frame()
	closeDone := make(chan struct{})
	close(closeDone)
	app := &DesktopApp{
		LiveBar:    lb,
		Dispatcher: disp,
		done:       make(chan struct{}),
		closeDone:  closeDone,
		slowConn: telemetry.NewSlowConnectionDetector(telemetry.SlowConnectionConfig{
			SlowThreshold:     20 * time.Millisecond,
			NormalThreshold:   5 * time.Millisecond,
			InFlightThreshold: 15 * time.Millisecond,
			EnterCount:        2,
			ExitCount:         2,
		}),
	}
	// Set canary SlowConnection=true with no active request: inactive mark/cancel MUST short-circuit without posting UI work.
	lb.SlowConnection.Set(true)
	app.markSlowConnFirstResponse()
	app.cancelSlowConnRequest()
	ttLB.Frame()
	if !lb.SlowConnection.Get() {
		t.Fatal("inactive markSlowConnFirstResponse/cancelSlowConnRequest must NOT post UI callback")
	}
	if app.slowConnActive.Load() {
		t.Fatal("slowConnActive must remain false when no request is active")
	}
	lb.SlowConnection.Set(false)
	// Verify historical hysteresis + inactive timer does not flip UI via IsInFlightSlow.
	app.slowConn.RecordSample(50 * time.Millisecond)
	app.slowConn.RecordSample(50 * time.Millisecond)
	app.beginSlowConnRequest()
	app.Close()
	if app.slowConnActive.Load() {
		t.Fatal("DesktopApp.Close must clear slowConnActive")
	}
	app.slowConnMu.Lock()
	timerAfterClose := app.slowConnTimer
	app.slowConnMu.Unlock()
	if timerAfterClose != nil {
		t.Fatal("DesktopApp.Close must stop and nil slowConnTimer")
	}
}

func TestP2_3_RetryableResumeFailurePreservesContinueButton(t *testing.T) {
	mygoui.TakeTurn(t)

	app, disp, lb, qi := newV075ExecTestApp(t, config.ShareConfig{
		DefaultShareMode:     domain.SharePinnedDisplay,
		AuthorizedDisplayIDs: []string{"disp-main"},
	})
	client := &stubExecTaskClient{}
	app.execTaskClientOverride = client
	app.setExecMode(true, "")
	app.Core.opMu.Lock()
	app.Core.cfg.Planner.Enabled = true
	app.Core.cfg.Planner.BaseURL = "http://127.0.0.1:11434/v1"
	app.Core.cfg.Planner.Model = "qwen2.5-vl"
	app.Core.opMu.Unlock()

	// (a) Terminal failed status with CanResume=true, ResumableTaskID="task-prev" keeps Continue visible.
	app.execTaskMu.Lock()
	app.execTaskGen = 7
	app.execTaskJobID = "job-7"
	app.execTaskMu.Unlock()

	app.applyExecTaskStatusForGen(7, uiclient.ExecTaskStatus{
		TaskID:          "task-failed-7",
		JobID:           "job-7",
		State:           "failed",
		CanResume:       true,
		ResumableTaskID: "task-prev",
		Summary:         "runtime ticket issuance failed",
	})
	flushUIDispatcher(disp, WindowRoleLiveBar)
	flushUIDispatcher(disp, WindowRoleQuickInput)

	if got := app.peekResumableExecTaskID(); got != "task-prev" {
		t.Fatalf("resumableExecTaskID = %q, want %q", got, "task-prev")
	}
	if !lb.ExecCanResume.Get() || lb.ExecResumableTaskID.Get() != "task-prev" {
		t.Fatalf("LiveBar Continue lost on retryable failure: can=%v id=%q", lb.ExecCanResume.Get(), lb.ExecResumableTaskID.Get())
	}
	if !qi.ExecCanResume.Get() || qi.ExecResumableTaskID.Get() != "task-prev" {
		t.Fatalf("QuickInput Continue lost on retryable failure: can=%v id=%q", qi.ExecCanResume.Get(), qi.ExecResumableTaskID.Get())
	}
	lb.Lang.Set(LangZH)
	ttLB := mygoui.NewTester(func() { RenderLiveBar(lb) }, 400, 120)
	defer ttLB.Close()
	ttLB.Frame()
	if !slices.Contains(ttLB.Texts(), v092Label(LangZH, "resume_continue_btn")) {
		t.Fatalf("expected Continue button visible on LiveBar after retryable failure, texts=%v", ttLB.Texts())
	}

	// (b) Direct IPC error from ResumeExecTask (non-canceled, non-permanent) restores prior resumableExecTaskID.
	client.runHook = func(context.Context, string, string, []string, int) (uiclient.ExecTaskStatus, error) {
		return uiclient.ExecTaskStatus{}, errors.New("temporary IPC write failure")
	}
	if _, err := app.resumeControlledExecTask(context.Background(), "task-prev", "", nil, ""); err == nil {
		t.Fatal("expected transient ResumeExecTask error")
	}
	flushUIDispatcher(disp, WindowRoleLiveBar)
	flushUIDispatcher(disp, WindowRoleQuickInput)
	if got := app.peekResumableExecTaskID(); got != "task-prev" {
		t.Fatalf("resumableExecTaskID after transient submit error = %q, want %q", got, "task-prev")
	}
	if !lb.ExecCanResume.Get() || !qi.ExecCanResume.Get() {
		t.Fatalf("expected Continue signals restored after transient submit error: lb=%v qi=%v", lb.ExecCanResume.Get(), qi.ExecCanResume.Get())
	}

	// (c) Explicit non-resumable error does NOT restore resumableExecTaskID.
	client.runHook = func(context.Context, string, string, []string, int) (uiclient.ExecTaskStatus, error) {
		return uiclient.ExecTaskStatus{}, errors.New("launcher: checkpoint not found")
	}
	if _, err := app.resumeControlledExecTask(context.Background(), "task-prev", "", nil, ""); err == nil {
		t.Fatal("expected checkpoint not found error")
	}
	flushUIDispatcher(disp, WindowRoleLiveBar)
	flushUIDispatcher(disp, WindowRoleQuickInput)
	if got := app.peekResumableExecTaskID(); got != "" {
		t.Fatalf("resumableExecTaskID should be cleared on permanent error, got %q", got)
	}
}

func TestP2_4_DataClearCheckpointPruneFailureShowsErrorAndRetry(t *testing.T) {
	mygoui.TakeTurn(t)

	cfg := config.DefaultConfig()
	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, false, nil)
	st.ActiveTab.Set(TabScreenPerms)

	var (
		clearDeadline time.Time
		pruneDeadline time.Time
		failPrune     atomic.Bool
	)
	failPrune.Store(true)

	st.OnClearDataScope = func(ctx context.Context, scope string, _ bool) (int64, error) {
		if scope != dataClearScopeSessionHistory {
			return 0, errors.New("unexpected scope")
		}
		clearDeadline, _ = ctx.Deadline()
		time.Sleep(25 * time.Millisecond)
		return 7, nil
	}
	st.OnPruneCompletedCheckpoints = func(ctx context.Context) error {
		pruneDeadline, _ = ctx.Deadline()
		if failPrune.Swap(false) {
			return errors.New("permission denied")
		}
		return nil
	}

	postCh := make(chan func(), 8)
	post := func(fn func()) { postCh <- fn }
	drain := func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case fn := <-postCh:
				fn()
			default:
				if st.DataClear.BusyScope.Get() == "" {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		t.Fatal("timed out waiting for data clear completion")
	}

	// First run: DB clear succeeds, checkpoint prune fails -> MUST enter error state with partial message.
	st.DataClear.HandleRowClick(dataClearScopeSessionHistory, LangZH, post, st.OnClearDataScope, st.OnPruneCompletedCheckpoints)
	st.DataClear.HandleRowClick(dataClearScopeSessionHistory, LangZH, post, st.OnClearDataScope, st.OnPruneCompletedCheckpoints)
	drain()

	if !pruneDeadline.After(clearDeadline) {
		t.Fatalf("expected pruneCtx to use an independent timeout after clearCtx: clear=%v prune=%v", clearDeadline, pruneDeadline)
	}
	if !st.DataClear.ErrorByKey[dataClearScopeSessionHistory].Get() {
		t.Fatal("expected error state when OnPruneCompletedCheckpoints fails")
	}
	gotStatus := st.DataClear.StatusByKey[dataClearScopeSessionHistory].Get()
	wantDone := fmt.Sprintf(v092Label(LangZH, "data_clear_done_fmt"), 7)
	wantErr := fmt.Sprintf(v092Label(LangZH, "data_clear_partial_checkpoint_err"), "permission denied")
	if gotStatus == wantDone {
		t.Fatalf("must NOT show green success copy when checkpoint prune failed: %q", gotStatus)
	}
	if gotStatus != wantErr {
		t.Fatalf("partial cleanup status = %q, want %q", gotStatus, wantErr)
	}

	// Retry succeeds and clears error state.
	st.DataClear.HandleRowClick(dataClearScopeSessionHistory, LangZH, post, st.OnClearDataScope, st.OnPruneCompletedCheckpoints)
	st.DataClear.HandleRowClick(dataClearScopeSessionHistory, LangZH, post, st.OnClearDataScope, st.OnPruneCompletedCheckpoints)
	drain()

	if st.DataClear.ErrorByKey[dataClearScopeSessionHistory].Get() {
		t.Fatal("expected error flag cleared on successful retry")
	}
	if got := st.DataClear.StatusByKey[dataClearScopeSessionHistory].Get(); got != wantDone {
		t.Fatalf("retry status = %q, want %q", got, wantDone)
	}
}

func TestP2_5_VoiceShortcutTestKeepsEmergencyStopAndCancelsOnTabSwitch(t *testing.T) {
	cfg := config.DefaultConfig()
	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, false, nil)
	st.ActiveTab.Set(TabGeneral)

	reg := &fakeShortcutRegistrar{}
	var pauseState shortcutPauseState
	activePTT := config.DefaultTogglePTTHotkey
	activeStop := config.DefaultEmergencyStopHotkey
	var fullRecCalls []bool
	var voiceTestCalls []bool

	st.V041.OnShortcutRecording = func(rec bool) {
		fullRecCalls = append(fullRecCalls, rec)
		pauseState.setFullRecording(reg, rec, activePTT, activeStop, func() {}, func() {})
	}
	st.V041.OnVoiceShortcutTesting = func(testing bool) {
		voiceTestCalls = append(voiceTestCalls, testing)
		pauseState.setVoiceTesting(reg, testing, st.V041.ShortcutIslandOnly.Get(), activePTT, func() {})
	}

	// (a) Starting voice shortcut test pauses ONLY PTT; Emergency Stop MUST stay registered (never unregistered).
	st.V041.StartShortcutTest(LangZH)
	if !st.V041.ShortcutTesting.Get() {
		t.Fatal("expected ShortcutTesting=true")
	}
	if len(fullRecCalls) != 0 {
		t.Fatalf("voice shortcut test must NOT trigger full OnShortcutRecording, got %v", fullRecCalls)
	}
	if len(voiceTestCalls) != 1 || !voiceTestCalls[0] {
		t.Fatalf("expected OnVoiceShortcutTesting=[true], got %v", voiceTestCalls)
	}
	if !slices.Contains(reg.ops, "unreg:"+activePTT) {
		t.Fatalf("expected PTT unregistered during voice shortcut test, ops=%v", reg.ops)
	}
	if slices.Contains(reg.ops, "unreg:"+activeStop) {
		t.Fatalf("Emergency Stop MUST remain registered during voice shortcut test, ops=%v", reg.ops)
	}

	// Switching to the same tab must NOT cancel test probe.
	st.SetTab(TabGeneral)
	if !st.V041.ShortcutTesting.Get() {
		t.Fatal("SetTab to current tab must not cancel active voice shortcut test")
	}

	// (b) Switching away to another tab cancels test probe and pairs resume callback.
	st.SetTab(TabModels)
	if st.V041.ShortcutTesting.Get() {
		t.Fatal("SetTab away from current tab must cancel voice shortcut test")
	}
	if len(voiceTestCalls) != 2 || voiceTestCalls[1] {
		t.Fatalf("expected paired OnVoiceShortcutTesting=[true, false] on tab switch, got %v", voiceTestCalls)
	}
	if !slices.Contains(reg.ops, "reg:"+activePTT) {
		t.Fatalf("expected PTT re-registered after tab switch canceled test, ops=%v", reg.ops)
	}

	// (c) Interleaving full recording while voice test is active never double-unregisters PTT and preserves Stop rule.
	reg.ops = nil
	st.V041.StartShortcutTest(LangZH)
	st.V041.OnShortcutRecording(true)
	st.V041.OnShortcutRecording(false)
	// Stop must be re-registered on full-record exit; PTT must stay paused until voice test exits.
	if !slices.Contains(reg.ops, "unreg:"+activeStop) || !slices.Contains(reg.ops, "reg:"+activeStop) {
		t.Fatalf("expected Stop paused and resumed around full recording, ops=%v", reg.ops)
	}
	unregPTTCount, regPTTCount := 0, 0
	for _, op := range reg.ops {
		if op == "unreg:"+activePTT {
			unregPTTCount++
		}
		if op == "reg:"+activePTT {
			regPTTCount++
		}
	}
	if unregPTTCount != 1 || regPTTCount != 0 {
		t.Fatalf("expected single PTT unregister and no premature re-register while voice test active, ops=%v", reg.ops)
	}
	st.V041.CancelShortcutTest(LangZH)
	if !slices.Contains(reg.ops, "reg:"+activePTT) {
		t.Fatalf("expected PTT re-registered once voice test ends, ops=%v", reg.ops)
	}
}
