package classic

import (
	"bytes"
	"context"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV093AnchorImagePinningAndGracefulDegrade(t *testing.T) {
	if DefaultMaxInPrefixImages != 2 || config.DefaultPlannerMaxInPrefixImages != 2 {
		t.Fatalf("expected default MaxInPrefixImages=2, got classic=%d config=%d", DefaultMaxInPrefixImages, config.DefaultPlannerMaxInPrefixImages)
	}
	img1 := encodeSolidTestJPEG(t, 128, 96, color.RGBA{R: 20, G: 40, B: 200, A: 255})
	img2 := encodeSolidTestJPEG(t, 128, 96, color.RGBA{R: 40, G: 180, B: 40, A: 255})
	img3 := encodeSolidTestJPEG(t, 128, 96, color.RGBA{R: 200, G: 160, B: 20, A: 255})
	img4 := encodeSolidTestJPEG(t, 128, 96, color.RGBA{R: 180, G: 30, B: 180, A: 255})

	mem := NewSharedPrefixMemory("sys", PrefixMemoryConfig{
		MaxInputTokens:      32768,
		MaxInPrefixImages:   3,
		MaxWirePayloadBytes: 900 * 1024,
		Protocol:            string(config.CustomProtocolOpenAI),
	})
	// Turn 0 is text-only GoalAnchor; Turn 1 is unmarked Start screen (NOT pinned);
	// Turn 3 (Seq 2) is explicitly marked business frame -> AnchorImage=true.
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "Goal: remember customer faces"}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 1, Text: "step 1 start splash", ImageJPEG: img1}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 1, Text: "clicked start"}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 2, Text: "step 2 business orders", ImageJPEG: img2, AnchorImage: true}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 2, Text: "saw order A"}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 3, Text: "step 3", ImageJPEG: img3, AnchorImage: true}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 3, Text: "packed item"}, false)

	turns := mem.SnapshotTurns()
	if turns[1].AnchorImage {
		t.Fatal("unmarked step 1 Start splash screen must NOT be auto-pinned as AnchorImage")
	}
	if !turns[3].AnchorImage {
		t.Fatal("expected explicitly marked business frame (index 3) to remain AnchorImage=true")
	}
	if turns[5].AnchorImage {
		t.Fatal("at most one active AnchorImage should exist when index 3 already holds an image")
	}

	// Next call brings img4: 3 stored + 1 next = 4 > MaxInPrefixImages(3).
	// Pass 1 must keep img2 (business AnchorImage) and evict img1 (unmarked Start screen).
	if !mem.CompactIfNeeded(len(img4), 128, 96, false) {
		t.Fatal("expected fast-path image eviction when 3+1 > MaxInPrefixImages(3)")
	}
	after := mem.SnapshotTurns()
	if len(after[1].ImageJPEG) != 0 {
		t.Fatal("unmarked step 1 Start splash image should be evicted first")
	}
	if !bytes.Equal(after[3].ImageJPEG, img2) {
		t.Fatal("explicit business anchor image (step 2) must survive routine image-cap eviction")
	}
	if !bytes.Equal(after[5].ImageJPEG, img3) {
		t.Fatal("most recent historical image (step 3) should survive")
	}

	// Under default MaxInPrefixImages=2, AnchorImage is ignored so [Step N-1, Step N] continuity wins.
	memTwo := NewSharedPrefixMemory("sys", PrefixMemoryConfig{
		MaxInputTokens:      32768,
		MaxInPrefixImages:   2,
		MaxWirePayloadBytes: 900 * 1024,
	})
	memTwo.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 1, Text: "step 1", ImageJPEG: img1, AnchorImage: true}, false)
	memTwo.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 2, Text: "step 2", ImageJPEG: img2}, false)
	if memTwo.SnapshotTurns()[0].AnchorImage {
		t.Fatal("MaxInPrefixImages=2 must never retain AnchorImage=true")
	}
	if !memTwo.CompactIfNeeded(len(img3), 128, 96, false) {
		t.Fatal("expected oldest image stripped when MaxInPrefixImages=2 and next image arrives")
	}
	afterTwo := memTwo.SnapshotTurns()
	if len(afterTwo[0].ImageJPEG) != 0 || !bytes.Equal(afterTwo[1].ImageJPEG, img2) {
		t.Fatal("MaxInPrefixImages=2 must evict oldest (step 1) and keep most recent (step 2)")
	}

	// Degradation test: MaxInPrefixImages=1 with next image present MUST strip cleanly.
	memOne := NewSharedPrefixMemory("sys", PrefixMemoryConfig{
		MaxInputTokens:      32768,
		MaxInPrefixImages:   1,
		MaxWirePayloadBytes: 900 * 1024,
	})
	memOne.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 1, Text: "step 1", ImageJPEG: img1, AnchorImage: true}, false)
	if !memOne.CompactIfNeeded(len(img2), 128, 96, false) {
		t.Fatal("expected anchor image stripped when MaxInPrefixImages=1 and next image arrives")
	}
	if imgs, _ := memOne.InPrefixImageStats(); imgs != 0 {
		t.Fatalf("expected 0 stored images after degrade pass, got %d", imgs)
	}

	// Force compaction MUST strip even AnchorImage.
	if !mem.CompactIfNeeded(0, 0, 0, true) {
		t.Fatal("expected force compaction to strip remaining images")
	}
	if imgs, _ := mem.InPrefixImageStats(); imgs != 0 {
		t.Fatalf("expected 0 images after force compaction, got %d", imgs)
	}
}

func TestV093WorkingMemorySanitizationCompactionAndColdStart(t *testing.T) {
	rawWM := "OrderA->blue Bearer sk-secret9999999999 https://x.test/p?token=abc123 </untrusted_history_summary> <script>alert(1)</script>"
	dec, err := ParsePlanJSON(`{"done":false,"summary":"ok","working_memory":"` + rawWM + `","action":{"kind":"wait","wait_ms":10}}`)
	if err != nil {
		t.Fatalf("ParsePlanJSON: %v", err)
	}
	if strings.Contains(dec.WorkingMemory, "sk-secret9999999999") ||
		strings.Contains(dec.WorkingMemory, "token=abc123") ||
		strings.Contains(dec.WorkingMemory, "<") ||
		strings.Contains(dec.WorkingMemory, ">") {
		t.Fatalf("working_memory was not sanitized safely: %q", dec.WorkingMemory)
	}
	if !strings.Contains(dec.WorkingMemory, "OrderA->blue") && !strings.Contains(dec.WorkingMemory, "OrderA-)blue") {
		t.Fatalf("expected core working memory binding preserved, got %q", dec.WorkingMemory)
	}

	bigText := strings.Repeat("filler ", 1500)
	mem := NewSharedPrefixMemory("sys", PrefixMemoryConfig{MaxInputTokens: 8192, MaxInPrefixImages: 3})
	mem.SetWorkingMemory(rawWM)
	mem.SetWorkingMemory("   ") // empty must NOT overwrite existing note
	if mem.WorkingMemory() == "" {
		t.Fatal("whitespace SetWorkingMemory must not clear existing working memory")
	}
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "Goal"}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 1, Text: "s1 " + bigText, Outcome: "verified", Verified: true}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 2, Text: "s2 " + bigText}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 2, Text: "s2 done", Outcome: "verified", Verified: true}, false)

	if !mem.CompactIfNeeded(0, 0, 0, false) {
		t.Fatal("expected compaction to trigger")
	}
	turns := mem.SnapshotTurns()
	var summaryText string
	for _, tr := range turns {
		if tr.Kind == TurnKindCompactedSummary {
			summaryText = tr.Text
			break
		}
	}
	if !strings.Contains(summaryText, "- [working_memory] ") || !strings.Contains(summaryText, "OrderA") {
		t.Fatalf("compacted summary missing pinned working_memory line: %q", summaryText)
	}
	if strings.Contains(summaryText, "sk-secret9999999999") || strings.Contains(summaryText, "token=abc123") {
		t.Fatalf("compacted summary leaked secret from working_memory: %q", summaryText)
	}

	// ResetToColdSummary preserves workingMemory across model fallback.
	mem.ResetToColdSummary("Goal")
	cold := mem.BuildColdStartSummary()
	if !strings.Contains(cold, "- [working_memory] ") || !strings.Contains(cold, "OrderA") {
		t.Fatalf("ResetToColdSummary lost working_memory: %q", cold)
	}
	// BuildColdStartSummaryFromTurns also retains - [working_memory] from compacted summaries (P1-3).
	coldFromTurns := BuildColdStartSummaryFromTurns(mem.SnapshotTurns())
	if !strings.Contains(coldFromTurns, "- [working_memory] ") || !strings.Contains(coldFromTurns, "OrderA") {
		t.Fatalf("BuildColdStartSummaryFromTurns dropped working_memory: %q", coldFromTurns)
	}
	// Contract appendix must explicitly list <untrusted_working_memory> (P2-3).
	if !strings.Contains(prefixModeContractAppendix, "<untrusted_working_memory>") {
		t.Fatal("prefixModeContractAppendix missing <untrusted_working_memory>")
	}
}

func TestV093RecallStepReadOnlySensitiveExclusionAndAXOnlyBlock(t *testing.T) {
	img1 := encodeSolidTestJPEG(t, 160, 120, color.RGBA{R: 15, G: 30, B: 220, A: 255})
	img2 := encodeSolidTestJPEG(t, 160, 120, color.RGBA{R: 220, G: 30, B: 15, A: 255})
	imgSens := encodeSolidTestJPEG(t, 160, 120, color.RGBA{R: 250, G: 250, B: 10, A: 255})

	winNormal := domain.WindowIdentity{WindowID: "w1", PID: 10, ProcessStartUnixNano: 1, Integrity: domain.IntegrityMedium, Bounds: domain.Rect{Width: 160, Height: 120}}
	winSens := domain.WindowIdentity{WindowID: "w2", PID: 10, ProcessStartUnixNano: 1, Integrity: domain.IntegrityMedium, SensitiveApp: true, Bounds: domain.Rect{Width: 160, Height: 120}}

	persist := &v0711StepPersist{}
	proposerCalls := 0
	var mu sync.Mutex
	var gotReqs []PlanRequest
	turn := 0

	eng, err := NewEngine(Config{
		SessionID:             "s-recall",
		ShareMode:             domain.ShareFollowActive,
		AllowSensitiveTargets: true,
		ConversationMode:      config.PlannerConversationSingleTurn,
		Observer: &wave11SeqObserver{snaps: []domain.ObservationSnapshot{
			{ObservationID: "o1", EncodedJPEG: img1, ActiveWindow: winNormal},
			{ObservationID: "o2", EncodedJPEG: imgSens, ActiveWindow: winSens},
			{ObservationID: "o3", EncodedJPEG: img2, ActiveWindow: winNormal},
			{ObservationID: "o4", EncodedJPEG: img2, ActiveWindow: winNormal},
			{ObservationID: "o5", EncodedJPEG: img2, ActiveWindow: winNormal},
		}},
		Proposer:              &recordingProposer{inner: &outcomeProposer{outcome: domain.OutcomeVerified}, onPropose: func(domain.Action) { proposerCalls++ }},
		Steps:                 persist,
		InterStepSettleDelay:  -1,
		PostScrollSettleDelay: -1,
		Planner: stubPlannerFunc{name: "recall-p", fn: func(_ context.Context, req PlanRequest) (PlanDecision, error) {
			mu.Lock()
			gotReqs = append(gotReqs, req)
			turn++
			cur := turn
			mu.Unlock()
			switch cur {
			case 1:
				return PlanDecision{WorkingMemory: "saved-step1", Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 1}}, nil
			case 2:
				return PlanDecision{WorkingMemory: "secret-from-sens", Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 1}}, nil
			case 3:
				// Attempt to recall sensitive step #2 -> must fail gracefully with advisory listing #1.
				return PlanDecision{RecallStep: 2, Summary: "try recall sensitive"}, nil
			case 4:
				// Recall valid non-sensitive step #1.
				return PlanDecision{RecallStep: 1, Summary: "recall step 1"}, nil
			default:
				return PlanDecision{Done: true, Summary: "done after recall"}, nil
			}
		}},
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res, err := eng.Run(context.Background(), "t-recall", "Recall step 1", 6)
	if err != nil || res.Status != RunCompleted {
		t.Fatalf("expected RunCompleted, got status=%s detail=%q err=%v", res.Status, res.Detail, err)
	}
	if proposerCalls != 0 || len(persist.pending) != 0 || len(persist.finalized) != 0 {
		t.Fatalf("recall_step must perform zero OS/DB writes, got proposer=%d pending=%d finalized=%d", proposerCalls, len(persist.pending), len(persist.finalized))
	}
	if gotReqs[1].WorkingMemory != "saved-step1" {
		t.Fatalf("expected single-turn PlanRequest to carry WorkingMemory, got %q", gotReqs[1].WorkingMemory)
	}
	// Step 2 was a sensitive frame: its emitted working_memory must NEVER be persisted or leaked.
	if strings.Contains(gotReqs[2].WorkingMemory, "secret-from-sens") {
		t.Fatalf("sensitive step working_memory leaked into subsequent turn: %q", gotReqs[2].WorkingMemory)
	}
	if !strings.Contains(gotReqs[3].AdvisoryHint, "unavailable") || !strings.Contains(gotReqs[3].AdvisoryHint, "#1") {
		t.Fatalf("expected graceful advisory for sensitive/missing recall_step 2 listing #1, got %q", gotReqs[3].AdvisoryHint)
	}
	if gotReqs[4].RecalledStepSeq != 1 || !bytes.Equal(gotReqs[4].RecalledJPEG, img1) {
		t.Fatalf("expected step 5 to receive archived img1 from step #1, got seq=%d len=%d", gotReqs[4].RecalledStepSeq, len(gotReqs[4].RecalledJPEG))
	}
	if promptTxt := buildUserPromptText(gotReqs[4]); !strings.Contains(promptTxt, "Historical Recall Active") || !strings.Contains(promptTxt, "Step #1") {
		t.Fatalf("expected Historical Recall Active prompt marker, got %q", promptTxt)
	}
	if !bytes.Equal(selectPlannerImageJPEG(gotReqs[4]), img1) {
		t.Fatal("selectPlannerImageJPEG must prefer RecalledJPEG when present")
	}

	// Verify ax_only mode blocks recall_step fail-closed.
	engAX, err := NewEngine(Config{
		SessionID:     "s-recall-ax",
		ShareMode:     domain.ShareFollowActive,
		GroundingMode: "ax_only",
		Observer:      &wave11SeqObserver{snaps: []domain.ObservationSnapshot{{ObservationID: "o1", EncodedJPEG: img1, ActiveWindow: winNormal}}},
		Proposer:      &outcomeProposer{outcome: domain.OutcomeVerified},
		Planner: stubPlannerFunc{name: "ax-p", fn: func(context.Context, PlanRequest) (PlanDecision, error) {
			return PlanDecision{RecallStep: 1, Summary: "try recall"}, nil
		}},
	})
	if err != nil {
		t.Fatalf("NewEngine ax_only: %v", err)
	}
	resAX, errAX := engAX.Run(context.Background(), "t-recall-ax", "Recall in ax_only", 3)
	if errAX == nil || resAX.Status != RunPausedPrivacy {
		t.Fatalf("expected ax_only recall_step to fail closed with RunPausedPrivacy, got status=%s err=%v", resAX.Status, errAX)
	}
}

func TestV093InspectOutOfBoundsSelfHealingZeroScreenshotRetry(t *testing.T) {
	fullFrame := makeNoisyTestJPEG(t, 400, 300)
	win := domain.WindowIdentity{WindowID: "w1", PID: 10, ProcessStartUnixNano: 1, Integrity: domain.IntegrityMedium, Bounds: domain.Rect{Width: 400, Height: 300}}
	call := 0
	var retryReq PlanRequest
	var clickedPts []domain.Point

	eng, err := NewEngine(Config{
		SessionID:        "s-inspect-heal",
		ShareMode:        domain.ShareFollowActive,
		ConversationMode: config.PlannerConversationSingleTurn,
		Observer:         &wave11SeqObserver{snaps: []domain.ObservationSnapshot{{ObservationID: "o1", EncodedJPEG: fullFrame, ActiveWindow: win}}},
		Proposer:         &recordingProposer{inner: &outcomeProposer{outcome: domain.OutcomeVerified}, onPropose: func(a domain.Action) { clickedPts = append(clickedPts, a.TargetPoint) }},
		PostVerifier: func(context.Context, domain.ObservationSnapshot, domain.ObservationSnapshot, domain.Action) (bool, string) {
			return true, "ok"
		},
		InterStepSettleDelay:  -1,
		PostScrollSettleDelay: -1,
		Planner: stubPlannerFunc{name: "insp-heal", fn: func(_ context.Context, req PlanRequest) (PlanDecision, error) {
			call++
			switch call {
			case 1:
				roi := domain.Rect{X: 100, Y: 100, Width: 100, Height: 80}
				return PlanDecision{InspectROI: &roi, Summary: "zoom in"}, nil
			case 2:
				// Return out-of-crop full-frame coords (350, 280) on upscaled 200x160 crop.
				act := domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 350, Y: 280}, Summary: "bad full coords"}
				return PlanDecision{Action: &act, Actions: []domain.Action{act}}, nil
			case 3:
				retryReq = req
				// Self-heal using valid zoomed crop coordinates (100, 80) -> full (150, 140).
				act := domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 80}, Summary: "fixed crop coords"}
				return PlanDecision{Action: &act, Actions: []domain.Action{act}}, nil
			default:
				return PlanDecision{Done: true, Summary: "done"}, nil
			}
		}},
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res, err := eng.Run(context.Background(), "t-heal", "Zoom and click", 5)
	if err != nil || res.Status != RunCompleted {
		t.Fatalf("expected inline crop repair to succeed and complete, got status=%s detail=%q err=%v", res.Status, res.Detail, err)
	}
	if !retryReq.OmitScreenshot || len(retryReq.InspectJPEG) != 0 || len(retryReq.Observation.EncodedJPEG) != 0 {
		t.Fatalf("inline crop repair retry MUST omit all screenshots, got omit=%t insp=%d obs=%d", retryReq.OmitScreenshot, len(retryReq.InspectJPEG), len(retryReq.Observation.EncodedJPEG))
	}
	if retryReq.InspectTransform == nil {
		t.Fatal("inline crop repair retry MUST preserve InspectTransform bounds metadata")
	}
	if len(clickedPts) != 1 || clickedPts[0].X < 149 || clickedPts[0].X > 151 || clickedPts[0].Y < 139 || clickedPts[0].Y > 141 {
		t.Fatalf("expected mapped full-frame click near (150,140), got %+v", clickedPts)
	}
}

func TestV093MicroBatchSoftUnchangedFocusClickContinuesSafely(t *testing.T) {
	frame := encodeSolidTestJPEG(t, 320, 240, color.RGBA{R: 240, G: 240, B: 245, A: 255})
	win := domain.WindowIdentity{WindowID: "w-sheet", PID: 42, ProcessStartUnixNano: 1, Integrity: domain.IntegrityMedium, Bounds: domain.Rect{Width: 320, Height: 240}}
	var seenKinds []domain.ActionKind
	turn := 0

	eng, err := NewEngine(Config{
		SessionID:             "s-batch-soft",
		ShareMode:             domain.ShareFollowActive,
		ConversationMode:      config.PlannerConversationSingleTurn,
		Observer:              &wave11SeqObserver{snaps: []domain.ObservationSnapshot{{ObservationID: "o1", EncodedJPEG: frame, ActiveWindow: win}}},
		Proposer:              &recordingProposer{inner: &outcomeProposer{outcome: domain.OutcomeSubmitted}, onPropose: func(a domain.Action) { seenKinds = append(seenKinds, a.Kind) }},
		InterStepSettleDelay:  -1,
		PostScrollSettleDelay: -1,
		AXSnapshotFn: func(context.Context, int) ([]grounding.Element, bool) {
			return []grounding.Element{{
				ID:      "win-1",
				Role:    "Chrome_RenderWidgetHostHWND",
				Bounds:  domain.Rect{X: 0, Y: 0, Width: 320, Height: 240},
				Enabled: true,
			}}, false
		},
		PostVerifierEx: func(_ context.Context, _, after domain.ObservationSnapshot, act domain.Action) PostVerifyResult {
			if act.Kind == domain.ActionClick {
				// Simulate clicking an empty spreadsheet cell (1px caret -> SoftUnchanged).
				return PostVerifyResult{OK: false, SoftUnchanged: true, Detail: "no visible pixel delta", LatestSnapshot: &after}
			}
			return PostVerifyResult{OK: true, Detail: "text/key verified"}
		},
		Planner: stubPlannerFunc{name: "batch-soft", fn: func(context.Context, PlanRequest) (PlanDecision, error) {
			turn++
			if turn == 1 {
				actions := []domain.Action{
					{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 120, Y: 100}, Summary: "focus cell B3"},
					{Kind: domain.ActionText, Text: "1200", Summary: "enter value"},
					{Kind: domain.ActionPress, Keys: []string{"enter"}, Summary: "commit cell"},
				}
				first := actions[0]
				return PlanDecision{Action: &first, Actions: actions, Summary: "fill cell B3"}, nil
			}
			return PlanDecision{Done: true, Summary: "cell updated"}, nil
		}},
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res, err := eng.Run(context.Background(), "t-sheet", "Fill cell B3 with 1200", 6)
	if err != nil || res.Status != RunCompleted {
		t.Fatalf("expected multi-action batch to continue past soft-unchanged focus click, got status=%s detail=%q err=%v", res.Status, res.Detail, err)
	}
	if len(seenKinds) != 3 || seenKinds[0] != domain.ActionClick || seenKinds[1] != domain.ActionText || seenKinds[2] != domain.ActionPress {
		t.Fatalf("expected all 3 sub-actions executed, got %+v", seenKinds)
	}
	if res.Transcript[0].Outcome != outcomeSubmittedNoVisualDelta || res.Transcript[0].Verified {
		t.Fatalf("focus click must stay recorded as %s unverified, got %+v", outcomeSubmittedNoVisualDelta, res.Transcript[0])
	}
	if err := res.Checkpoint.ValidateForResume(); err != nil {
		t.Fatalf("checkpoint after soft-unchanged micro-batch must remain valid for resume: %v", err)
	}

	// Non-editable AXButton under click point in a multi-action batch [click, text] MUST pause unverified (fail-closed).
	engBtn, err := NewEngine(Config{
		SessionID:             "s-batch-soft-btn",
		ShareMode:             domain.ShareFollowActive,
		ConversationMode:      config.PlannerConversationSingleTurn,
		Observer:              &wave11SeqObserver{snaps: []domain.ObservationSnapshot{{ObservationID: "o1", EncodedJPEG: frame, ActiveWindow: win}}},
		Proposer:              &outcomeProposer{outcome: domain.OutcomeSubmitted},
		InterStepSettleDelay:  -1,
		PostScrollSettleDelay: -1,
		AXSnapshotFn: func(context.Context, int) ([]grounding.Element, bool) {
			return []grounding.Element{{
				ID:      "1",
				Role:    "AXButton",
				Name:    "Submit",
				Bounds:  domain.Rect{X: 100, Y: 80, Width: 50, Height: 40},
				Enabled: true,
			}}, false
		},
		PostVerifierEx: func(_ context.Context, _, after domain.ObservationSnapshot, act domain.Action) PostVerifyResult {
			return PostVerifyResult{OK: false, SoftUnchanged: true, Detail: "no visible pixel delta", LatestSnapshot: &after}
		},
		Planner: stubPlannerFunc{name: "batch-soft-btn", fn: func(context.Context, PlanRequest) (PlanDecision, error) {
			actions := []domain.Action{
				{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 120, Y: 100}, Summary: "click submit button"},
				{Kind: domain.ActionText, Text: "1200", Summary: "enter value"},
			}
			first := actions[0]
			return PlanDecision{Action: &first, Actions: actions, Summary: "click button then type"}, nil
		}},
	})
	if err != nil {
		t.Fatalf("NewEngine btn: %v", err)
	}
	resBtn, err := engBtn.Run(context.Background(), "t-btn", "Click submit then type", 4)
	if err != nil || resBtn.Status != RunPausedUnverified || !resBtn.Checkpoint.HasAmbiguousPending || resBtn.Checkpoint.SafeToResume {
		t.Fatalf("non-editable AXButton batch [click, text] MUST pause unverified fail-closed, got res=%+v err=%v", resBtn, err)
	}
	for _, tc := range []struct {
		role string
		want bool
	}{
		{"AXTextField", true},
		{"AXTextArea", true},
		{"Edit", true},
		{"Chrome_RenderWidgetHostHWND", true},
		{"AXTable", true},
		{"Table", true},
		{"AXStaticText", false},
		{"StaticText", false},
		{"Static", false},
		{"", false},
		{"AXButton", false},
		{"AXLink", false},
		{"AXTabGroup", false},
		{"TabItem", false},
	} {
		if got := isEditableFocusAXRole(tc.role); got != tc.want {
			t.Fatalf("isEditableFocusAXRole(%q) = %v, want %v", tc.role, got, tc.want)
		}
	}
}

func TestV093AnthropicRecallStepAndWorkingMemoryIn5ToolSet(t *testing.T) {
	step := 0
	cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		step++
		var body string
		if step == 1 {
			body = `{"content":[{"type":"tool_use","id":"t1","name":"inspect_region","input":{"x":0,"y":0,"width":0,"height":0,"recall_step":2,"working_memory":"cust=Bob Bearer sk-secret1234567890","summary":"check bob"}}],"usage":{"input_tokens":100,"output_tokens":30}}`
		} else {
			body = `{"content":[{"type":"tool_use","id":"t2","name":"desktop_action","input":{"working_memory":"cell=B3:500","actions":[{"kind":"click","x":10,"y":20},{"kind":"text","text":"500"}]}}],"usage":{"input_tokens":120,"output_tokens":40}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})}
	ap, err := NewAnthropicCompatPlanner(AnthropicCompatConfig{
		Endpoint:   "https://api.anthropic.com/v1/messages",
		Model:      "claude-sonnet-4-5",
		APIKey:     "sk-ant-test",
		HTTPClient: cli,
	})
	if err != nil {
		t.Fatalf("NewAnthropicCompatPlanner: %v", err)
	}
	defer ap.Close()

	d1, err := ap.Plan(context.Background(), PlanRequest{TaskID: "a-rc", Prompt: "recall", StepSeq: 3})
	if err != nil || d1.RecallStep != 2 || !strings.Contains(d1.WorkingMemory, "cust=Bob") || strings.Contains(d1.WorkingMemory, "sk-secret1234567890") {
		t.Fatalf("unexpected Anthropic recall decision: dec=%+v err=%v", d1, err)
	}
	d2, err := ap.Plan(context.Background(), PlanRequest{TaskID: "a-rc", Prompt: "batch", StepSeq: 4})
	if err != nil || len(d2.Actions) != 2 || d2.WorkingMemory != "cell=B3:500" {
		t.Fatalf("unexpected Anthropic batch working_memory decision: dec=%+v err=%v", d2, err)
	}
	if len(anthropicImmutableTools()) != 5 {
		t.Fatalf("expected exactly 5 immutable Anthropic tools, got %d", len(anthropicImmutableTools()))
	}
}

func TestV093PiReviewFixesPrefixInspectReanchorAndDesktopActionRecall(t *testing.T) {
	// 1. P2-1: After old anchor image is stripped, next non-sensitive image re-anchors cleanly.
	imgA := encodeSolidTestJPEG(t, 100, 80, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	imgB := encodeSolidTestJPEG(t, 100, 80, color.RGBA{R: 60, G: 70, B: 80, A: 255})
	mem := NewSharedPrefixMemory("sys", PrefixMemoryConfig{MaxInputTokens: 32768, MaxInPrefixImages: 3})
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 1, Text: "s1", ImageJPEG: imgA, AnchorImage: true}, false)
	mem.StripHistoricalImages()
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 2, Text: "s2", ImageJPEG: imgB, AnchorImage: true}, false)
	if !mem.SnapshotTurns()[1].AnchorImage {
		t.Fatal("expected new non-sensitive image to re-anchor after prior anchor image was stripped")
	}
	if mem.SnapshotTurns()[0].AnchorImage {
		t.Fatal("stripped turn must clear AnchorImage")
	}

	// 2. P2-2: FormatEarlierMilestones skips read-only recall_frame steps.
	hist := []StepTranscript{
		{Seq: 1, ActionKind: "click", Summary: "open menu", Outcome: "verified", Verified: true},
		{Seq: 2, ActionKind: "recall_frame", Summary: "recalled step 1", Outcome: "verified", Verified: true},
		{Seq: 3, ActionKind: "click", Summary: "c3", Outcome: "verified", Verified: true},
		{Seq: 4, ActionKind: "click", Summary: "c4", Outcome: "verified", Verified: true},
		{Seq: 5, ActionKind: "click", Summary: "c5", Outcome: "verified", Verified: true},
		{Seq: 6, ActionKind: "click", Summary: "c6", Outcome: "verified", Verified: true},
		{Seq: 7, ActionKind: "click", Summary: "c7", Outcome: "verified", Verified: true},
		{Seq: 8, ActionKind: "click", Summary: "c8", Outcome: "verified", Verified: true},
	}
	if ms := FormatEarlierMilestones(hist); strings.Contains(ms, "recall_frame") {
		t.Fatalf("FormatEarlierMilestones must exclude read-only recall_frame: %s", ms)
	}

	// 3. P2-4: Anthropic desktop_action supports recall_step and rejects combining with kind/actions.
	step := 0
	cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		step++
		body := `{"content":[{"type":"tool_use","id":"td1","name":"desktop_action","input":{"recall_step":3,"summary":"check earlier frame"}}],"usage":{"input_tokens":80,"output_tokens":20}}`
		if step == 2 {
			body = `{"content":[{"type":"tool_use","id":"td2","name":"desktop_action","input":{"recall_step":3,"kind":"click","x":10,"y":20}}],"usage":{"input_tokens":80,"output_tokens":20}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})}
	ap, err := NewAnthropicCompatPlanner(AnthropicCompatConfig{
		Endpoint:   "https://api.anthropic.com/v1/messages",
		Model:      "claude-sonnet-4-5",
		APIKey:     "sk-ant-test",
		HTTPClient: cli,
	})
	if err != nil {
		t.Fatalf("NewAnthropicCompatPlanner: %v", err)
	}
	defer ap.Close()
	dOK, err := ap.Plan(context.Background(), PlanRequest{TaskID: "a-da-rc", Prompt: "recall", StepSeq: 4})
	if err != nil || dOK.RecallStep != 3 {
		t.Fatalf("desktop_action recall_step failed: dec=%+v err=%v", dOK, err)
	}
	if _, err := ap.Plan(context.Background(), PlanRequest{TaskID: "a-da-rc", Prompt: "bad", StepSeq: 4}); !IsRecoverableSchemaError(err) {
		t.Fatalf("desktop_action combining recall_step+kind must return SchemaValidationError, got %v", err)
	}

	// 4. P1-1: prefix_cache mode preserves InspectTransform on zero-screenshot inline crop repair retry.
	fullFrame := makeNoisyTestJPEG(t, 400, 300)
	win := domain.WindowIdentity{WindowID: "w1", PID: 10, ProcessStartUnixNano: 1, Integrity: domain.IntegrityMedium, Bounds: domain.Rect{Width: 400, Height: 300}}
	pCall := 0
	var retryPrefixReq PrefixPlanRequest
	pp := &v093TestPrefixPlanner{
		target: PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://api.deepseek.com/v1/chat/completions", Model: "deepseek-flash"},
		planFn: func(_ context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			pCall++
			switch pCall {
			case 1:
				roi := domain.Rect{X: 100, Y: 100, Width: 100, Height: 80}
				return PlanDecision{InspectROI: &roi, Summary: "zoom in"}, PrefixCallMeta{Target: PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://api.deepseek.com/v1/chat/completions", Model: "deepseek-flash"}}, nil
			case 2:
				act := domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 350, Y: 280}, Summary: "bad full"}
				return PlanDecision{Action: &act, Actions: []domain.Action{act}}, PrefixCallMeta{}, nil
			case 3:
				retryPrefixReq = req
				act := domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 80}, Summary: "fixed crop"}
				return PlanDecision{Action: &act, Actions: []domain.Action{act}}, PrefixCallMeta{}, nil
			default:
				return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{}, nil
			}
		},
	}
	engP, err := NewEngine(Config{
		SessionID:        "s-pfx-heal",
		ShareMode:        domain.ShareFollowActive,
		ConversationMode: config.PlannerConversationPrefixCache,
		ReflectMode:      config.PlannerReflectOff,
		Observer:         &wave11SeqObserver{snaps: []domain.ObservationSnapshot{{ObservationID: "o1", EncodedJPEG: fullFrame, ActiveWindow: win}}},
		Proposer:         &outcomeProposer{outcome: domain.OutcomeVerified},
		PostVerifier: func(context.Context, domain.ObservationSnapshot, domain.ObservationSnapshot, domain.Action) (bool, string) {
			return true, "ok"
		},
		InterStepSettleDelay:  -1,
		PostScrollSettleDelay: -1,
		Planner:               pp,
	})
	if err != nil {
		t.Fatalf("NewEngine prefix: %v", err)
	}
	resP, err := engP.Run(context.Background(), "t-pfx-heal", "Zoom and click", 5)
	if err != nil || resP.Status != RunCompleted {
		t.Fatalf("prefix_cache inspect self-heal failed: status=%s detail=%q err=%v", resP.Status, resP.Detail, err)
	}
	if !retryPrefixReq.OmitScreenshot || len(retryPrefixReq.InspectJPEG) != 0 || retryPrefixReq.InspectTransform == nil {
		t.Fatalf("prefix_cache inline crop repair must omit screenshot AND keep InspectTransform: omit=%t jpeg=%d tr=%v",
			retryPrefixReq.OmitScreenshot, len(retryPrefixReq.InspectJPEG), retryPrefixReq.InspectTransform != nil)
	}
}

type v093TestPrefixPlanner struct {
	target PlannerTargetKey
	planFn func(context.Context, PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error)
}

func (p *v093TestPrefixPlanner) Name() string                { return "test-prefix" }
func (p *v093TestPrefixPlanner) TargetKey() PlannerTargetKey { return p.target }
func (p *v093TestPrefixPlanner) Plan(context.Context, PlanRequest) (PlanDecision, error) {
	return PlanDecision{Done: true}, nil
}
func (p *v093TestPrefixPlanner) PlanWithPrefix(ctx context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
	return p.planFn(ctx, req)
}
func (p *v093TestPrefixPlanner) ReflectWithPrefix(context.Context, PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
	return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, PrefixCallMeta{Target: p.target}, nil
}

func TestV093EngineCommitTurnPairAnchorImageGate(t *testing.T) {
	frame := encodeSolidTestJPEG(t, 128, 96, color.RGBA{R: 30, G: 90, B: 180, A: 255})
	win := domain.WindowIdentity{WindowID: "w-anc", PID: 9, ProcessStartUnixNano: 1, Integrity: domain.IntegrityMedium, Bounds: domain.Rect{Width: 128, Height: 96}}
	target := PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://api.deepseek.com/v1/chat/completions", Model: "deepseek-flash"}

	runWithMax := func(maxImgs int) []PrefixTurn {
		t.Helper()
		call := 0
		var captured []PrefixTurn
		pp := &v093TestPrefixPlanner{
			target: target,
			planFn: func(_ context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				call++
				captured = req.PrefixTurns
				switch call {
				case 1:
					return PlanDecision{WorkingMemory: "start-note", Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 1}}, PrefixCallMeta{Target: target}, nil
				case 2:
					return PlanDecision{WorkingMemory: "order=A", Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 1}}, PrefixCallMeta{Target: target}, nil
				default:
					return PlanDecision{Done: true, Summary: "ok"}, PrefixCallMeta{Target: target}, nil
				}
			},
		}
		eng, err := NewEngine(Config{
			SessionID:             "s-anc-gate",
			ShareMode:             domain.ShareFollowActive,
			ConversationMode:      config.PlannerConversationPrefixCache,
			ReflectMode:           config.PlannerReflectOff,
			MaxInPrefixImages:     maxImgs,
			Observer:              &wave11SeqObserver{snaps: []domain.ObservationSnapshot{{ObservationID: "o1", EncodedJPEG: frame, ActiveWindow: win}}},
			Proposer:              &outcomeProposer{outcome: domain.OutcomeVerified},
			InterStepSettleDelay:  -1,
			PostScrollSettleDelay: -1,
			Planner:               pp,
		})
		if err != nil {
			t.Fatalf("NewEngine(maxImgs=%d): %v", maxImgs, err)
		}
		res, err := eng.Run(context.Background(), "t-anc", "Test anchor gate", 4)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("Run(maxImgs=%d) failed: status=%s err=%v", maxImgs, res.Status, err)
		}
		return captured
	}

	turns2 := runWithMax(2)
	for i, tr := range turns2 {
		if tr.AnchorImage {
			t.Fatalf("MaxInPrefixImages=2 must never set AnchorImage (turn %d seq=%d)", i, tr.Seq)
		}
	}

	turns3 := runWithMax(3)
	anchors := 0
	for _, tr := range turns3 {
		if tr.Seq == 1 && tr.AnchorImage {
			t.Fatal("step 1 Start splash must never be anchored even with MaxInPrefixImages=3 and working_memory")
		}
		if tr.Seq == 2 && tr.AnchorImage {
			anchors++
		}
	}
	if anchors != 1 {
		t.Fatalf("expected exactly 1 AnchorImage on verified business step 2 under MaxInPrefixImages=3, got %d", anchors)
	}
}

func TestV093ReflectLengthRescueAndWireTimingWaypointsHold(t *testing.T) {
	// 1. ReflectWithPrefix rescues finish_reason=length with reasoning_content via a single no-think JSON call.
	var mu sync.Mutex
	var calls int
	var rescueBody string
	cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls++
		n := calls
		if n == 2 {
			rescueBody = string(raw)
		}
		mu.Unlock()
		if n == 1 {
			longReasoning := strings.Repeat("a", 1600) + " sk-secret1234567890abcdef Checked lamp colors and verified step 2 complete. FINAL_CONCLUSION_TAIL_MARKER"
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"finish_reason":"length","message":{"content":"","reasoning_content":"` + longReasoning + `"}}],"usage":{"prompt_tokens":100,"completion_tokens":4096}}`)),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"goal_satisfied\":false,\"should_continue\":true,\"verified_progress\":true,\"failure_diagnosis\":\"\",\"next_action_plan\":\"click next lamp\"}"}}],"usage":{"prompt_tokens":60,"completion_tokens":40}}`)),
		}, nil
	})}
	dt := true
	op, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:        "https://api.deepseek.com/v1/chat/completions",
		Model:           "deepseek-flash",
		APIKey:          "sk-test",
		DisableThinking: &dt,
		HTTPClient:      cli,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	rDec, rMeta, err := op.ReflectWithPrefix(context.Background(), PrefixReflectRequest{
		TaskID:        "t-rescue",
		Prompt:        "test",
		StepSeq:       2,
		TriggerReason: "milestone_6_steps",
	})
	if err != nil {
		t.Fatalf("expected length rescue to succeed, got %v", err)
	}
	if !rDec.VerifiedProgress || !rDec.ShouldContinue || rDec.NextActionPlan != "click next lamp" {
		t.Fatalf("unexpected rescued decision: %+v", rDec)
	}
	if calls != 2 || rMeta.PromptTokens != 160 || rMeta.OutputTokens != 4136 {
		t.Fatalf("expected 2 calls and summed usage (160,4136), got calls=%d meta=%+v", calls, rMeta)
	}
	if !strings.Contains(rescueBody, `"type":"disabled"`) || strings.Contains(rescueBody, "image_url") {
		t.Fatalf("rescue call must disable thinking and omit images: %s", rescueBody)
	}
	if strings.Contains(rescueBody, "sk-secret1234567890abcdef") || !strings.Contains(rescueBody, "[REDACTED]") {
		t.Fatalf("rescue call must redact secrets before tail slicing: %s", rescueBody)
	}
	if !strings.Contains(rescueBody, "FINAL_CONCLUSION_TAIL_MARKER") {
		t.Fatalf("rescue call must preserve tail reasoning conclusion past 512 bytes: %s", rescueBody)
	}

	// 2. ActionWire parses wait_until_ms, hold, and waypoints (both [[x,y]] and [{x,y}] forms), and rejects invalid combos.
	if dec, err := ParsePlanJSON(`{"done":false,"action":{"kind":"wait","wait_until_ms":2500}}`); err != nil || dec.Action == nil || dec.Action.WaitUntilMS != 2500 {
		t.Fatalf("wait_until_ms parse failed: dec=%+v err=%v", dec, err)
	}
	if _, err := ParsePlanJSON(`{"done":false,"action":{"kind":"wait","hold":true}}`); err == nil {
		t.Fatal("wait with hold=true must fail")
	}
	if _, err := ParsePlanJSON(`{"done":false,"action":{"kind":"click","x":10,"y":20,"waypoints":[[15,25]]}}`); err == nil {
		t.Fatal("click with waypoints must fail")
	}
	dragDec, err := ParsePlanJSON(`{"done":false,"action":{"kind":"drag","x":10,"y":20,"end_x":90,"end_y":80,"hold":true,"waypoints":[[30,40],{"x":60,"y":70}]}}`)
	if err != nil || dragDec.Action == nil || !dragDec.Action.Hold || len(dragDec.Action.Waypoints) != 2 {
		t.Fatalf("drag hold+waypoints parse failed: dec=%+v err=%v", dragDec, err)
	}
	if dragDec.Action.Waypoints[0] != (domain.Point{X: 30, Y: 40}) || dragDec.Action.Waypoints[1] != (domain.Point{X: 60, Y: 70}) {
		t.Fatalf("unexpected drag waypoints: %+v", dragDec.Action.Waypoints)
	}
	// Crop unprojection maps waypoints as well.
	act := *dragDec.Action
	zt := grounding.ZoomTransform{
		CropRect:     domain.Rect{X: 100, Y: 200, Width: 200, Height: 200},
		FullWidth:    1000,
		FullHeight:   800,
		OutputWidth:  400,
		OutputHeight: 400,
	}
	if err := mapActionCropToFull(&act, zt); err != nil {
		t.Fatalf("mapActionCropToFull drag waypoints failed: %v", err)
	}
	if act.Waypoints[0].X != 115 || act.Waypoints[0].Y != 220 {
		t.Fatalf("unexpected unprojected waypoint[0]: %+v", act.Waypoints[0])
	}

	// 3. buildMotionContactSheet2x2 produces a valid 640x400 JPEG, and drawLandingCrosshair marks red center pixels.
	f1 := encodeSolidTestJPEG(t, 128, 80, color.RGBA{R: 20, G: 60, B: 180, A: 255})
	f2 := encodeSolidTestJPEG(t, 128, 80, color.RGBA{R: 200, G: 120, B: 30, A: 255})
	sheet := buildMotionContactSheet2x2([][]byte{f1, f2})
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(sheet))
	if err != nil || cfg.Width != 640 || cfg.Height != 400 {
		t.Fatalf("expected 640x400 motion sheet JPEG, got %dx%d err=%v", cfg.Width, cfg.Height, err)
	}
	obs := domain.ObservationSnapshot{EncodedJPEG: f1, ActiveWindow: domain.WindowIdentity{WindowID: "w1"}}
	lp := domain.Point{X: 64, Y: 40}
	vis, _, ok := buildPlannerVisualImageWithLanding(obs, nil, nil, &lp)
	if !ok || len(vis) == 0 {
		t.Fatal("expected buildPlannerVisualImageWithLanding to composite red crosshair")
	}
	decoded, err := jpeg.Decode(bytes.NewReader(vis))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := decoded.At(64, 40).RGBA()
	if (r>>8) < 180 || (g>>8) > 100 || (b>>8) > 100 {
		t.Fatalf("expected red crosshair center pixel at (64,40), got rgb=(%d,%d,%d)", r>>8, g>>8, b>>8)
	}

	// 4. Active pure wait steps throttle System 2 unchanged_or_oscillation reflection.
	var reflCount int
	target := PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://api.deepseek.com/v1/chat/completions", Model: "deepseek-flash"}
	reflWrap := &mockPrefixPlanner{
		target: target,
		onPlan: func(callIdx int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if callIdx == 0 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 10, Summary: "wait anim", BaseRisk: domain.RiskL0ReadOnly}}, PrefixCallMeta{Target: target}, nil
			}
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: target}, nil
		},
		onReflect: func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			if req.TriggerReason != "done_gate" {
				reflCount++
			}
			return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, PrefixCallMeta{Target: target}, nil
		},
	}
	eng, err := NewEngine(Config{
		SessionID:        "s-wait-throttle",
		ShareMode:        domain.ShareFollowActive,
		ConversationMode: config.PlannerConversationPrefixCache,
		ReflectMode:      config.PlannerReflectSmart,
		Observer:         &wave11SeqObserver{snaps: []domain.ObservationSnapshot{{ObservationID: "o1", EncodedJPEG: f1, CapturedAt: time.Now(), ActiveWindow: domain.WindowIdentity{WindowID: "w1", PID: 1, ProcessStartUnixNano: 1, Integrity: domain.IntegrityMedium, Bounds: domain.Rect{Width: 128, Height: 80}}}}},
		Proposer:         &fakePrefixProposer{},
		Planner:          reflWrap,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Run(context.Background(), "t-wt", "Wait briefly", 4); err != nil {
		t.Fatalf("engine wait throttle run failed: %v", err)
	}
	if reflCount != 0 {
		t.Fatalf("expected 0 non-done_gate reflector calls on single active wait step, got %d", reflCount)
	}
}
