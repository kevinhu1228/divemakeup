package ui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/media/speech"
	"github.com/web-casa/divemakeup/internal/platform/observe"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

func TestV0715_FailedVoiceTakeSingleSlotTTLAndZeroing(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	buf := newFailedVoiceTake(func() time.Time { return now })

	// Oversized take (>960 KiB) is rejected fail-closed without storing partial bytes.
	huge := []tutor.AudioFrame{{SessionID: "s1", Epoch: 1, PCM16: make([]byte, MaxFailedVoiceTakeBytes+2)}}
	if buf.RecordPending(huge, 16000) {
		t.Fatal("oversized pending audio take must be rejected")
	}

	// Normal take records -> promotes to retry -> returns cloned PCM -> zeroes internal slot.
	orig := []byte{0x12, 0x34, 0x56, 0x78}
	frames := []tutor.AudioFrame{{SessionID: "s1", Epoch: 1, PCM16: orig}}
	if !buf.RecordPending(frames, 16000) {
		t.Fatal("expected pending audio take to be stored")
	}
	if buf.HasRetryable() {
		t.Fatal("pending take must not be retryable before failure promotion")
	}
	if !buf.PromotePendingToRetry() || !buf.HasRetryable() {
		t.Fatal("expected promoted take to be retryable")
	}

	// Keep slice reference to verify zeroing on TakeRetryable.
	buf.mu.Lock()
	rawRef := buf.retryPCM
	buf.mu.Unlock()

	got, rate, ok := buf.TakeRetryable()
	if !ok || rate != 16000 || !bytes.Equal(got, orig) {
		t.Fatalf("TakeRetryable = (%x, %d, %v), want (%x, 16000, true)", got, rate, ok, orig)
	}
	for i, b := range rawRef {
		if b != 0 {
			t.Fatalf("retry buffer byte[%d] not zeroed after TakeRetryable: %x", i, b)
		}
	}

	// Cross-session take must be rejected and zeroed immediately.
	buf.SaveRetryableDirectly(frames, 16000)
	if _, _, okCross := buf.TakeRetryableForSession("s2-different-session"); okCross {
		t.Fatal("cross-session retry take must be rejected fail-closed")
	}

	// Expiry past 60s automatically zeroes bytes.
	buf.SaveRetryableDirectly(frames, 16000)
	buf.mu.Lock()
	expRef := buf.retryPCM
	buf.mu.Unlock()
	now = now.Add(FailedVoiceTakeTTL + time.Second)
	if buf.HasRetryable() {
		t.Fatal("expired voice take must not remain retryable")
	}
	for i, b := range expRef {
		if b != 0 {
			t.Fatalf("expired buffer byte[%d] not zeroed: %x", i, b)
		}
	}
}

func TestV0715_Synthetic4ColorVisionProbeAndSanitizedSummary(t *testing.T) {
	// 1. Verify pure in-memory 128x128 4-quadrant JPEG colors.
	jpg, err := BuildSynthetic4ColorJPEG()
	if err != nil {
		t.Fatalf("BuildSynthetic4ColorJPEG: %v", err)
	}
	img, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		t.Fatalf("jpeg.Decode: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 128 || b.Dy() != 128 {
		t.Fatalf("synthetic image size = %dx%d, want 128x128", b.Dx(), b.Dy())
	}
	tlR, tlG, tlB, _ := img.At(16, 16).RGBA()
	trR, trG, trB, _ := img.At(112, 16).RGBA()
	blR, blG, blB, _ := img.At(16, 112).RGBA()
	brR, brG, brB, _ := img.At(112, 112).RGBA()
	if !(tlR > tlG && tlR > tlB) {
		t.Fatalf("top-left should be red, got (%d,%d,%d)", tlR>>8, tlG>>8, tlB>>8)
	}
	if !(trG > trR && trG > trB) {
		t.Fatalf("top-right should be green, got (%d,%d,%d)", trR>>8, trG>>8, trB>>8)
	}
	if !(blB > blR && blB > blG) {
		t.Fatalf("bottom-left should be blue, got (%d,%d,%d)", blR>>8, blG>>8, blB>>8)
	}
	if !(brR > brB && brG > brB) {
		t.Fatalf("bottom-right should be yellow, got (%d,%d,%d)", brR>>8, brG>>8, brB>>8)
	}

	// 2. Verify quadrant-bound color reply scoring & negation rejection.
	if n, ok := Verify4ColorVisionReply("Top-left red, top-right green, bottom-left blue, bottom-right yellow."); !ok || n != 4 {
		t.Fatalf("expected 4/4 ok, got (%d, %v)", n, ok)
	}
	if n, ok := Verify4ColorVisionReply("I cannot tell whether it is red, green, blue, or yellow."); ok || n != 0 {
		t.Fatalf("negation mentioning color names must fail closed, got (%d, %v)", n, ok)
	}
	if _, ok := Verify4ColorVisionReply("top-left=yellow, top-right=blue, bottom-left=green, bottom-right=red"); ok {
		t.Fatal("swapped wrong quadrant colors must fail closed")
	}
	if n, ok := Verify4ColorVisionReply("Sorry, I cannot see any image."); ok || n != 0 {
		t.Fatalf("expected text-only failure, got (%d, %v)", n, ok)
	}

	// 3. Verify HTTP probe against local mock server (both Chat Completions and OpenAI Responses API).
	var sawAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/responses") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"output_text": "top-left=red, top-right=green, bottom-left=blue, bottom-right=yellow",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": "red, green, blue, yellow"}},
			},
		})
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = srv.URL + "/v1"
	cfg.Provider.CustomModel = "test-vl"
	cfg.Privacy.AllowLANPlaintextHTTP = true
	res := RunSyntheticVisionProbe(context.Background(), cfg, config.NewMemorySecretStore(), srv.Client())
	if res.Outcome != VisionProbeOK || res.MatchedColors != 4 {
		t.Fatalf("RunSyntheticVisionProbe = %+v, want OK with 4 colors", res)
	}

	cfgResp := cfg
	cfgResp.Provider.CustomProtocol = config.CustomProtocolOpenAIResponses
	resResp := RunSyntheticVisionProbe(context.Background(), cfgResp, config.NewMemorySecretStore(), srv.Client())
	if resResp.Outcome != VisionProbeOK || resResp.MatchedColors != 4 {
		t.Fatalf("OpenAI Responses RunSyntheticVisionProbe = %+v, want OK with 4 colors", resResp)
	}

	// Unconfigured cloud provider fails gracefully without panicking or leaking.
	cfgUnconf := config.DefaultConfig()
	cfgUnconf.Provider.Active = config.ProviderOpenAI
	resUnconf := RunSyntheticVisionProbe(context.Background(), cfgUnconf, config.NewMemorySecretStore(), nil)
	if resUnconf.Outcome != VisionProbeUnconfigured {
		t.Fatalf("expected VisionProbeUnconfigured, got %+v", resUnconf)
	}

	// 4. Verify sanitized summary preserves all 7 allowlisted pause codes and contains zero PII.
	sc := &SelfCheckReport{Rows: []SelfCheckRow{
		{ID: "capture", Status: SelfCheckOK},
		{ID: "displays", Status: SelfCheckOK},
		{ID: "window", Status: SelfCheckWarn, Detail: "SECRET-WINDOW-TITLE"},
	}}
	for _, code := range allowedSafetyPauseReasons {
		sup := BuildSanitizedSupportReport(cfg, control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}, 2, nil, nil)
		sup.SetLastSafetyPauseReason(code)
		sum := FormatSanitizedSelfCheckSummary(sup, sc)
		if !strings.Contains(sum, "ScreenPerm:granted") || !strings.Contains(sum, "LastSafetyPause:"+code) {
			t.Fatalf("unexpected summary for pause=%s: %q", code, sum)
		}
		for _, forbidden := range []string{"SECRET-WINDOW-TITLE", "http://", "https://", "sk-"} {
			if strings.Contains(sum, forbidden) {
				t.Fatalf("summary leaked forbidden token %q: %q", forbidden, sum)
			}
		}
	}
}

func TestV0715_PracticeApprovalGestureAndSelfCheckUI(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	var g practiceApprovalArmGesture
	g.markShown(t0)
	// Before 350ms arming delay, primary press must fail closed.
	if g.pressPrimary(t0.Add(200 * time.Millisecond)) {
		t.Fatal("press before 350ms arm delay must be rejected")
	}
	// After 350ms, fresh press + release confirms cleanly.
	if !g.pressPrimary(t0.Add(360 * time.Millisecond)) {
		t.Fatal("expected armed pressPrimary to succeed")
	}
	if !g.releasePrimary(t0.Add(420 * time.Millisecond)) {
		t.Fatal("expected armed releasePrimary to succeed")
	}
	if !g.consumeConfirmed(t0.Add(440 * time.Millisecond)) {
		t.Fatal("expected fresh confirmed gesture")
	}
	// Replaying consumeConfirmed must fail (single-use).
	if g.consumeConfirmed(t0.Add(450 * time.Millisecond)) {
		t.Fatal("gesture must be single-use")
	}

	// Smoke-render upgraded Settings Voice + Permissions (macOS reset buttons + SelfCheck 4-in-1).
	mygoui.TakeTurn(t)
	cfg := config.DefaultConfig()
	cfg.Audio.MicDeviceID = "usb-mic-42"
	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, []DisplayChoice{
		{ID: "disp-1", Label: "Main Display", Primary: true, Width: 2560, Height: 1600},
	})
	st.ShowMacOSTCCReset = true
	st.OnTestMicrophone = func() {}
	st.OnRefreshMicDevices = func() {}
	st.OnResetMacOSTCC = func(string) {}
	st.SelfCheckExtra.OnTestVision = func() {}
	st.SelfCheckExtra.OnBuildSummary = func() string { return "summary" }
	st.SelfCheckExtra.OnPracticeApproval = func() {}
	st.ActiveTab.Set(TabScreenPerms)
	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("Test Vision") || !tt.HasText("Copy Summary") || !tt.HasText("Practice Approval") {
		t.Fatal("expected 4-in-1 self-check action buttons in Settings Permissions tab")
	}
	if !tt.HasText("Reset Screen Recording") || !tt.HasText("Reset Accessibility") {
		t.Fatal("expected macOS per-permission reset buttons in Settings Permissions tab")
	}
	if err := tt.Click("Main Display"); err != nil {
		t.Fatalf("expected Authorized Displays card clickable above the fold at 920x640 with ShowMacOSTCCReset=true: %v", err)
	}
	st.ActiveTab.Set(TabVoice)
	tt.Frame()
	if !tt.HasText("Test Microphone (6s)") || !tt.HasText("Microphone input device") {
		t.Fatal("expected mic selector and 6s test button in Settings Voice tab")
	}
}

func TestV0715_MacOSPromptGuardAndWin11OverlayMargin(t *testing.T) {
	// Fresh macOS install preflight reports "denied" BEFORE first request: must still permit initial request!
	if !shouldAutoPromptScreenPermission("denied", false) {
		t.Fatal("fresh install preflight denied with alreadyDeniedThisSession=false must permit initial request")
	}
	if shouldAutoPromptScreenPermission("denied", true) {
		t.Fatal("alreadyDeniedThisSession=true must suppress repeat prompt loop")
	}
	if shouldAutoPromptScreenPermission("not_determined", true) {
		t.Fatal("session alreadyDenied flag must suppress auto-prompt loop")
	}
	if shouldAutoPromptScreenPermission("granted", false) {
		t.Fatal("already granted permission must not re-prompt")
	}
	if !shouldAutoPromptScreenPermission("not_determined", false) {
		t.Fatal("first not_determined check may prompt when explicitly requested")
	}

	winBounds := adjustOverlayBoundsForOS("windows", mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1080})
	if winBounds.Height != 1079 {
		t.Fatalf("Windows overlay height = %d, want 1079 (1px MPO guard)", winBounds.Height)
	}
	macBounds := adjustOverlayBoundsForOS("darwin", mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1080})
	if macBounds.Height != 1080 {
		t.Fatalf("macOS overlay height = %d, want 1080 unchanged", macBounds.Height)
	}
	tinyBounds := adjustOverlayBoundsForOS("windows", mygo.Rectangle{X: 0, Y: 0, Width: 100, Height: 80})
	if tinyBounds.Height != 80 {
		t.Fatalf("tiny window <=100px must not be decremented: %d", tinyBounds.Height)
	}
}

func TestV0715_UndoClarifyGuardAndHoverClickIt(t *testing.T) {
	// P1-5 Undo.
	for _, phrase := range []string{"undo", "undo that", "undo last action", "撤销", "撤销上一步", "撤销刚才那步"} {
		if !IsStandaloneUndoCommand(phrase) {
			t.Fatalf("expected %q to match Undo", phrase)
		}
	}
	if IsStandaloneUndoCommand("undo the blue background in photoshop") {
		t.Fatal("long sentence must not match standalone Undo")
	}
	msg := FormatUndoResultMessage(LangEN, uiclient.UndoResult{Status: "undone", UndoneSummary: "Typed hello"}, nil)
	if !strings.Contains(msg, "Typed hello") {
		t.Fatalf("unexpected undo message: %q", msg)
	}

	// P1-6 Bare confirmation question guard (both punctuated and unpunctuated spoken questions).
	for _, q := range []string{"continue?", "resume?", "继续吗？", "可以吗？", "要继续吗", "是吗"} {
		if !IsBareConfirmationQuestion(q) {
			t.Fatalf("expected %q to trigger bare confirmation question guard", q)
		}
	}
	for _, ans := range []string{"continue", "Yes, overwrite file", "继续", "确定覆盖"} {
		if IsBareConfirmationQuestion(ans) {
			t.Fatalf("explicit answer %q must NOT be blocked by interrogative guard", ans)
		}
	}

	stub := &stubExecTaskClient{}
	app, _, _, _ := newV078SkydiveTestApp(t, stub)
	app.setExecMode(true, "")
	app.recordPendingClarification("Delete temp files", "Delete cache.tmp?")
	if blocked, hint := app.peekClarifyInterrogativeGuard("continue?"); !blocked || hint == "" {
		t.Fatalf("expected interrogative guard to keep clarification paused, got (%v, %q)", blocked, hint)
	}
	app.execClarifyMu.Lock()
	stillQ := app.execClarifyQuestion
	app.execClarifyMu.Unlock()
	if stillQ != "Delete cache.tmp?" {
		t.Fatalf("pendingClarification must remain intact, got %q", stillQ)
	}

	// P1-7 Hover spatial disambiguation + 15s Click It re-verification.
	lbl, sp, ok := ParseHoverCommand("hover over Save on the right")
	if !ok || lbl != "Save" || sp != SpatialRight {
		t.Fatalf("ParseHoverCommand EN = (%q, %v, %v)", lbl, sp, ok)
	}
	lblZH, spZH, okZH := ParseHoverCommand("移到左边确定上")
	if !okZH || lblZH != "确定" || spZH != SpatialLeft {
		t.Fatalf("ParseHoverCommand ZH = (%q, %v, %v)", lblZH, spZH, okZH)
	}
	if lblIn, _, okIn := ParseHoverCommand("把鼠标移到输入框上"); !okIn || lblIn != "输入框" {
		t.Fatalf("expected pure hover on 输入框 to match, got (%q, %v)", lblIn, okIn)
	}
	for _, multi := range []string{"hover over Save and click", "把鼠标移到保存上并点击"} {
		if _, _, okMulti := ParseHoverCommand(multi); okMulti {
			t.Fatalf("compound command %q must NOT be intercepted as pure hover", multi)
		}
	}
	els := []observe.UIElement{
		{Name: "Save", Role: "AXButton", Bounds: domain.Rect{X: 100, Y: 200, Width: 80, Height: 30}},
		{Name: "Save", Role: "AXButton", Bounds: domain.Rect{X: 500, Y: 200, Width: 80, Height: 30}},
		{Name: "Save", Role: "AXSecureTextField", Sensitive: true, Bounds: domain.Rect{X: 900, Y: 200, Width: 80, Height: 30}},
	}
	if _, _, amb, okAmb := SelectHoverTargetDetailed(els, "Save", SpatialNone); !amb || okAmb {
		t.Fatalf("multiple Save controls without spatial hint must fail closed as ambiguous: amb=%v ok=%v", amb, okAmb)
	}
	_, center, found := SelectHoverTarget(els, "Save", SpatialRight)
	if !found || center.X != 540 {
		t.Fatalf("expected right non-sensitive Save at X=540, got (%+v, %v)", center, found)
	}

	t0 := time.Now()
	anchor := hoverAnchor{
		point:           domain.Point{X: 540, Y: 215},
		cursorAfterMove: domain.Point{X: 540, Y: 215},
		windowID:        "w1",
		windowPID:       123,
		label:           "Save",
		recordedAt:      t0,
	}
	winSame := domain.WindowIdentity{WindowID: "w1", PID: 123}
	if !VerifyHoverAnchor(anchor, t0.Add(10*time.Second), true, domain.Point{X: 545, Y: 215}, winSame) {
		t.Fatal("valid hover anchor within 15s and <=8px drift should verify")
	}
	if VerifyHoverAnchor(anchor, t0.Add(2*time.Second), false, domain.Point{}, winSame) {
		t.Fatal("missing live cursor must fail closed")
	}
	if VerifyHoverAnchor(anchor, t0.Add(2*time.Second), true, domain.Point{X: 540, Y: 215}, domain.WindowIdentity{}) {
		t.Fatal("missing active window identity must fail closed")
	}
	if VerifyHoverAnchor(anchor, t0.Add(16*time.Second), true, domain.Point{X: 540, Y: 215}, winSame) {
		t.Fatal("expired hover anchor (>15s) must fail closed")
	}
	if VerifyHoverAnchor(anchor, t0.Add(2*time.Second), true, domain.Point{X: 552, Y: 215}, winSame) {
		t.Fatal("cursor drift >8px must fail closed")
	}
	if VerifyHoverAnchor(anchor, t0.Add(2*time.Second), true, domain.Point{X: 540, Y: 215}, domain.WindowIdentity{WindowID: "w2", PID: 456}) {
		t.Fatal("switched window must fail closed")
	}
}

func TestV0715_LocalSTTCoalescerWiringAndReset(t *testing.T) {
	stub := &stubExecTaskClient{}
	app, _, _, _ := newV078SkydiveTestApp(t, stub)
	app.setExecMode(true, "")
	app.sttCoalesceWindow = 80 * time.Millisecond
	app.forceSTTCoalescer.Store(true)

	polCustom := app.Core.Config()
	polCustom.Provider.Active = config.ProviderCustom
	polCustom.Provider.CustomBaseURL = "http://127.0.0.1:11434/v1"
	polCustom.Provider.CustomModel = "qwen3-vl:8b"
	polCustom.Speech.STTEnabled = true
	polCustom.Speech.STTProvider = config.SpeechSTTLocalWhisper
	polCustom.Speech.STTBaseURL = "http://127.0.0.1:11434/v1"
	sp, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          polCustom,
		SessionID:       "sess-coal",
		Epoch:           1,
		PinnedDisplayID: "disp-main",
		CreatedAt:       app.Core.nowFn(),
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	app.Core.opMu.Lock()
	app.Core.activePolicy = &sp
	app.Core.opMu.Unlock()

	app.handleUserTranscript(1, "t1", "open")
	time.Sleep(25 * time.Millisecond)
	app.handleUserTranscript(1, "t2", "calculator")

	deadline := time.Now().Add(600 * time.Millisecond)
	for {
		stub.mu.Lock()
		n := len(stub.runPrompts)
		var got string
		if n > 0 {
			got = stub.runPrompts[0]
		}
		stub.mu.Unlock()
		if n > 0 {
			if got != "open calculator" {
				t.Fatalf("coalesced prompt = %q, want \"open calculator\"", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for coalesced STT utterance dispatch")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Verify Stop / reset clears queued segments immediately without dispatching.
	app.handleUserTranscript(1, "t3", "never send")
	app.resetSTTCoalescer()
	time.Sleep(120 * time.Millisecond)
	stub.mu.Lock()
	count := len(stub.runPrompts)
	stub.mu.Unlock()
	if count != 1 {
		t.Fatalf("expected reset to discard queued segment, got %d prompts", count)
	}
	// Smoke check BargeInNoiseGuard helper compiles and works via speech package.
	g := speech.NewBargeInNoiseGuard()
	g.Reset()
	_ = binary.LittleEndian
}
