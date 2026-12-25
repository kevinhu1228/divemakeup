package classic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
)

func makeSolidTestJPEG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

type fakePrefixObserver struct {
	mu     sync.Mutex
	frames []domain.ObservationSnapshot
	idx    int
}

func (o *fakePrefixObserver) Displays(context.Context) ([]domain.DisplayInfo, error) {
	return []domain.DisplayInfo{{ID: "disp-1", LogicalBounds: domain.Rect{Width: 640, Height: 480}}}, nil
}

func (o *fakePrefixObserver) ActiveWindow(context.Context, int) (domain.WindowIdentity, error) {
	return domain.WindowIdentity{WindowID: "win-1", AppID: "com.test.app", Title: "App", Integrity: domain.IntegrityMedium, PID: 100}, nil
}

func (o *fakePrefixObserver) Capture(_ context.Context, req ports.CaptureRequest) (domain.ObservationSnapshot, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.frames) == 0 {
		return domain.ObservationSnapshot{
			ObservationID: "empty",
			SessionID:     req.SessionID,
			Epoch:         req.Epoch,
			ActiveWindow:  domain.WindowIdentity{WindowID: "win-1", AppID: "com.test.app", Title: "App", Integrity: domain.IntegrityMedium, PID: 100},
		}, nil
	}
	i := o.idx
	if i >= len(o.frames) {
		i = len(o.frames) - 1
	}
	o.idx++
	cp := o.frames[i]
	cp.SessionID = req.SessionID
	cp.Epoch = req.Epoch
	cp.EncodedJPEG = bytes.Clone(cp.EncodedJPEG)
	return cp, nil
}

type fakePrefixProposer struct {
	mu      sync.Mutex
	results []domain.ActionResult
	errs    []error
	idx     int
	props   []domain.ActionProposal
}

func (p *fakePrefixProposer) Propose(_ context.Context, prop domain.ActionProposal) (domain.ActionResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.props = append(p.props, prop)
	i := p.idx
	p.idx++
	res := domain.ActionResult{ActionID: prop.ActionID, Epoch: prop.Epoch, Outcome: domain.OutcomeVerified}
	var err error
	if i < len(p.results) {
		res = p.results[i]
		if res.ActionID == "" {
			res.ActionID = prop.ActionID
		}
		if res.Epoch == 0 {
			res.Epoch = prop.Epoch
		}
	}
	if i < len(p.errs) {
		err = p.errs[i]
	}
	return res, err
}

type mockPrefixPlanner struct {
	mu          sync.Mutex
	target      PlannerTargetKey
	planCalls   int
	prefixCalls []PrefixPlanRequest
	reflCalls   []PrefixReflectRequest

	onPlan       func(callIdx int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error)
	onReflect    func(callIdx int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error)
	onLegacyPlan func(req PlanRequest) (PlanDecision, error)
}

func (m *mockPrefixPlanner) Name() string { return "mock_prefix" }

func (m *mockPrefixPlanner) TargetKey() PlannerTargetKey {
	if m.target.IsZero() {
		return PlannerTargetKey{Protocol: string(config.CustomProtocolOpenAI), Endpoint: "https://api.example.com/v1/chat/completions", Model: "mock-model"}
	}
	return m.target
}

func (m *mockPrefixPlanner) Plan(_ context.Context, req PlanRequest) (PlanDecision, error) {
	m.mu.Lock()
	m.planCalls++
	fn := m.onLegacyPlan
	m.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return PlanDecision{Done: true, Summary: "legacy done"}, nil
}

func (m *mockPrefixPlanner) PlanWithPrefix(_ context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
	m.mu.Lock()
	idx := len(m.prefixCalls)
	m.prefixCalls = append(m.prefixCalls, req)
	fn := m.onPlan
	tgt := m.TargetKey()
	m.mu.Unlock()
	if fn != nil {
		return fn(idx, req)
	}
	return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: tgt}, nil
}

func (m *mockPrefixPlanner) ReflectWithPrefix(_ context.Context, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
	m.mu.Lock()
	idx := len(m.reflCalls)
	m.reflCalls = append(m.reflCalls, req)
	fn := m.onReflect
	tgt := m.TargetKey()
	m.mu.Unlock()
	if fn != nil {
		return fn(idx, req)
	}
	return ReflectDecision{GoalSatisfied: true, ShouldContinue: false, VerifiedProgress: true}, PrefixCallMeta{Target: tgt}, nil
}

type legacyOnlyPlanner struct {
	calls int
}

func (l *legacyOnlyPlanner) Name() string { return "legacy_only" }
func (l *legacyOnlyPlanner) Plan(_ context.Context, _ PlanRequest) (PlanDecision, error) {
	l.calls++
	return PlanDecision{Done: true, Summary: "legacy ok"}, nil
}

func TestV093PrefixCacheHappyPathMetricsAndAppendOnly(t *testing.T) {
	f1 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	f2 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 200, G: 10, B: 40, A: 255})
	f3 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 40, G: 220, B: 90, A: 255})
	obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
		{EncodedJPEG: f1, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
		{EncodedJPEG: f2, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T2", Integrity: domain.IntegrityMedium}},
		{EncodedJPEG: f3, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T3", Integrity: domain.IntegrityMedium}},
	}}
	prop := &fakePrefixProposer{}
	mp := &mockPrefixPlanner{}
	mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
		switch i {
		case 0:
			return PlanDecision{
				Summary: "step 1",
				Action:  &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}, Summary: "click 1"},
			}, PrefixCallMeta{PromptTokens: 1000, CachedReadTokens: 0, CacheCreationTokens: 800, OutputTokens: 40, CacheUsageKnown: true, WireImageBytes: int64(len(f1)), Target: mp.TargetKey()}, nil
		case 1:
			return PlanDecision{
				Summary: "step 2",
				Action:  &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 40, Y: 40}, Summary: "click 2"},
			}, PrefixCallMeta{PromptTokens: 1200, CachedReadTokens: 900, CacheCreationTokens: 200, OutputTokens: 35, CacheUsageKnown: true, WireImageBytes: int64(len(f1) + len(f2)), Target: mp.TargetKey()}, nil
		default:
			return PlanDecision{Done: true, Summary: "finished"}, PrefixCallMeta{PromptTokens: 1300, CachedReadTokens: 1100, OutputTokens: 20, CacheUsageKnown: true, WireImageBytes: int64(len(f2) + len(f3)), Target: mp.TargetKey()}, nil
		}
	}
	mp.onReflect = func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
		if req.TriggerReason != "done_gate" {
			t.Errorf("unexpected reflect trigger: %q", req.TriggerReason)
		}
		return ReflectDecision{GoalSatisfied: true, ShouldContinue: false, VerifiedProgress: true}, PrefixCallMeta{PromptTokens: 1400, CachedReadTokens: 1200, OutputTokens: 15, CacheUsageKnown: true, WireImageBytes: int64(len(f3)), Target: mp.TargetKey()}, nil
	}

	eng, err := NewEngine(Config{
		SessionID:             "s-v093-happy",
		ShareMode:             domain.ShareFollowActive,
		Observer:              obs,
		Proposer:              prop,
		Planner:               mp,
		InterStepSettleDelay:  -1,
		PostScrollSettleDelay: -1,
		ConversationMode:      config.PlannerConversationPrefixCache,
		ReflectMode:           config.PlannerReflectSmart,
		UserInstructions:      "Be concise.",
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res, err := eng.Run(context.Background(), "t-happy", "Do two clicks", 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Status != RunCompleted {
		t.Fatalf("status=%s detail=%s", res.Status, res.Detail)
	}
	if mp.planCalls != 0 {
		t.Fatalf("expected legacy Plan() unused in prefix_cache mode, got %d", mp.planCalls)
	}
	if len(mp.prefixCalls) != 3 {
		t.Fatalf("expected 3 PlanWithPrefix calls, got %d", len(mp.prefixCalls))
	}
	// SystemPrompt MUST remain byte-identical across all PlanWithPrefix and ReflectWithPrefix calls.
	wantSys := ImmutablePrefixSystemPrompt(config.FormatUserInstructionsPromptSection("Be concise."))
	for i, call := range mp.prefixCalls {
		if call.SystemPrompt != wantSys {
			t.Fatalf("call %d SystemPrompt mutated", i)
		}
	}
	if len(mp.reflCalls) != 1 || mp.reflCalls[0].SystemPrompt != wantSys {
		t.Fatalf("reflect call count/SystemPrompt mismatch: %d", len(mp.reflCalls))
	}
	// Append-only PrefixTurns growth: 1 (GoalAnchor) -> 3 -> 5.
	if len(mp.prefixCalls[0].PrefixTurns) != 1 || len(mp.prefixCalls[1].PrefixTurns) != 3 || len(mp.prefixCalls[2].PrefixTurns) != 5 {
		t.Fatalf("unexpected prefix turn counts: %d, %d, %d",
			len(mp.prefixCalls[0].PrefixTurns), len(mp.prefixCalls[1].PrefixTurns), len(mp.prefixCalls[2].PrefixTurns))
	}
	if !strings.HasPrefix(mp.prefixCalls[1].PrefixTurns[1].Text, prefixModeFastActHeader+"\n") {
		t.Fatalf("historical user turn must preserve verbatim [MODE: FAST_ACT] header, got %q", mp.prefixCalls[1].PrefixTurns[1].Text)
	}
	if res.Metrics == nil {
		t.Fatal("expected non-nil Metrics")
	}
	if res.Metrics.PromptTokens != 4900 || res.Metrics.CachedReadTokens != 3200 || res.Metrics.CacheCreationTokens != 1000 ||
		res.Metrics.OutputTokens != 110 || !res.Metrics.CacheUsageKnown || res.Metrics.CacheCallsKnown != 4 || res.Metrics.CacheCallsTotal != 4 {
		t.Fatalf("unexpected token/cache metrics: %+v", res.Metrics)
	}
	if res.Metrics.UniqueImagesSent != 3 {
		t.Fatalf("expected 3 unique images sent (done_gate reuses f3), got %d", res.Metrics.UniqueImagesSent)
	}
	if res.Metrics.VerifiedMutatingSteps != 2 || res.Metrics.ReflectorCalls != 1 {
		t.Fatalf("unexpected mutating/reflect counts: %+v", res.Metrics)
	}
	if res.Checkpoint.SchemaVersion != CheckpointSchemaVersion {
		t.Fatalf("expected Checkpoint SchemaVersion=%d, got %d", CheckpointSchemaVersion, res.Checkpoint.SchemaVersion)
	}
}

func TestV093SingleTurnAndLegacyPlannerFallback(t *testing.T) {
	obs := &fakePrefixObserver{}
	prop := &fakePrefixProposer{}

	// 1. single_turn with PrefixPlanner must call legacy Plan(), not PlanWithPrefix.
	mp := &mockPrefixPlanner{}
	eng1, err := NewEngine(Config{
		SessionID:        "s-st",
		ShareMode:        domain.ShareFollowActive,
		Observer:         obs,
		Proposer:         prop,
		Planner:          mp,
		ConversationMode: config.PlannerConversationSingleTurn,
		ReflectMode:      config.PlannerReflectAlways,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res1, err := eng1.Run(context.Background(), "t-st", "Goal", 1)
	if err != nil || res1.Status != RunCompleted {
		t.Fatalf("single_turn Run failed: status=%s err=%v", res1.Status, err)
	}
	if mp.planCalls != 1 || len(mp.prefixCalls) != 0 || len(mp.reflCalls) != 0 {
		t.Fatalf("expected only legacy Plan() call, got plan=%d prefix=%d refl=%d", mp.planCalls, len(mp.prefixCalls), len(mp.reflCalls))
	}

	// 2. Non-PrefixPlanner in default prefix_cache mode falls back cleanly to Plan().
	lp := &legacyOnlyPlanner{}
	eng2, err := NewEngine(Config{
		SessionID: "s-leg",
		ShareMode: domain.ShareFollowActive,
		Observer:  obs,
		Proposer:  prop,
		Planner:   lp,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res2, err := eng2.Run(context.Background(), "t-leg", "Goal", 1)
	if err != nil || res2.Status != RunCompleted || lp.calls != 1 {
		t.Fatalf("legacy fallback failed: status=%s calls=%d err=%v", res2.Status, lp.calls, err)
	}
}

func TestV093DoneGateFourQuadrantsAndMaxRejections(t *testing.T) {
	// Subcase A: (false, true) once -> rejects done, injects advisory, then retry completes.
	t.Run("reject_once_then_complete", func(t *testing.T) {
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 1 && !strings.Contains(req.AdvisoryHint, "<untrusted_reflection_advisory>") {
				t.Errorf("expected reflection advisory on retry, got %q", req.AdvisoryHint)
			}
			return PlanDecision{Done: true, Summary: fmt.Sprintf("done attempt %d", i)}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		mp.onReflect = func(i int, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			if i == 0 {
				return ReflectDecision{GoalSatisfied: false, ShouldContinue: true, FailureDiagnosis: "save button not clicked", NextActionPlan: "click Save"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			return ReflectDecision{GoalSatisfied: true, ShouldContinue: false, VerifiedProgress: true}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, err := NewEngine(Config{
			SessionID: "s-dg-1", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mp,
			MaxSteps: 1, ReflectMode: config.PlannerReflectSmart,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := eng.Run(context.Background(), "t-dg-1", "Save file", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if res.Metrics.ReflectorDoneRejections != 1 || res.Metrics.ReflectorCalls != 2 {
			t.Fatalf("unexpected metrics: %+v", res.Metrics)
		}
	})

	// Subcase B: (false, true) twice -> MUST pause with RunPausedClarification (never fake RunCompleted!).
	t.Run("reject_twice_pauses_clarification", func(t *testing.T) {
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(_ int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		mp.onReflect = func(_ int, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			return ReflectDecision{GoalSatisfied: false, ShouldContinue: true, FailureDiagnosis: "still unsaved"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, err := NewEngine(Config{
			SessionID: "s-dg-2", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mp,
			MaxSteps: 4, ReflectMode: config.PlannerReflectSmart,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := eng.Run(context.Background(), "t-dg-2", "Save file", 1)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Status != RunPausedClarification {
			t.Fatalf("expected RunPausedClarification, got %s", res.Status)
		}
		if res.Checkpoint.DoneRejections != 2 || res.Checkpoint.SchemaVersion != CheckpointSchemaVersion || !res.Checkpoint.SafeToResume {
			t.Fatalf("unexpected checkpoint: %+v", res.Checkpoint)
		}
		if err := res.Checkpoint.ValidateForResume(); err != nil {
			t.Fatalf("checkpoint must be valid for resume: %v", err)
		}
	})

	// Subcase C: (false, false) -> immediately pauses with RunPausedClarification.
	t.Run("impossible_pauses_clarification", func(t *testing.T) {
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(_ int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		mp.onReflect = func(_ int, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			return ReflectDecision{GoalSatisfied: false, ShouldContinue: false, FailureDiagnosis: "permission blocked"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-dg-3", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mp,
			ReflectMode: config.PlannerReflectSmart,
		})
		res, err := eng.Run(context.Background(), "t-dg-3", "Delete root", 1)
		if err != nil || res.Status != RunPausedClarification || !strings.Contains(res.ClarifyQuestion, "permission blocked") {
			t.Fatalf("status=%s q=%q err=%v", res.Status, res.ClarifyQuestion, err)
		}
	})
}

func TestV093SmartTriggersUnchangedRejectedAndMilestone6(t *testing.T) {
	// Milestone 6: wait and inspect do NOT count toward VerifiedMutatingSteps; 6th real click triggers milestone_6_steps.
	t.Run("milestone_6_ignores_wait_and_inspect", func(t *testing.T) {
		f := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 1, G: 2, B: 3, A: 255})
		frames := make([]domain.ObservationSnapshot, 12)
		for i := range frames {
			frames[i] = domain.ObservationSnapshot{
				EncodedJPEG:  makeSolidTestJPEG(t, 120, 90, color.RGBA{R: uint8(i * 20), G: uint8(100 + i*10), B: uint8(i * 15), A: 255}),
				ActiveWindow: domain.WindowIdentity{WindowID: fmt.Sprintf("w-%d", i), AppID: "app", Title: fmt.Sprintf("T-%d", i), Integrity: domain.IntegrityMedium},
			}
		}
		// Keep frames 1 (inspect_roi) and 2 (zoom-crop consumer) identical so pendingInspect passes freshness check.
		frames[2] = frames[1]
		_ = f
		var triggers []string
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			switch i {
			case 0:
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 1, Summary: "wait"}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			case 1:
				return PlanDecision{InspectROI: &domain.Rect{X: 10, Y: 10, Width: 40, Height: 40}, Summary: "zoom"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			case 2:
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 20}, Summary: "zoom click"}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			case 3, 4, 5, 6, 7:
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: float64(10 + (i-2)*60), Y: 20}, Summary: fmt.Sprintf("click %d", i)}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			default:
				return PlanDecision{Done: true, Summary: "ok"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
		}
		mp.onReflect = func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			triggers = append(triggers, req.TriggerReason)
			if req.TriggerReason == "milestone_6_steps" {
				return ReflectDecision{GoalSatisfied: false, ShouldContinue: true, NextActionPlan: "finish up"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-m6", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{frames: frames}, Proposer: &fakePrefixProposer{}, Planner: mp,
			MaxSteps: 12, InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectSmart,
		})
		res, err := eng.Run(context.Background(), "t-m6", "Six clicks", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if res.Metrics.VerifiedMutatingSteps != 6 {
			t.Fatalf("expected 6 verified mutating steps, got %d", res.Metrics.VerifiedMutatingSteps)
		}
		if len(triggers) != 2 || triggers[0] != "milestone_6_steps" || triggers[1] != "done_gate" {
			t.Fatalf("unexpected triggers: %v", triggers)
		}
		// Ensure inspect_roi zoom crop NEVER leaked into PrefixTurns!
		for idx, call := range mp.prefixCalls {
			if idx == 2 {
				if len(call.InspectJPEG) == 0 {
					t.Fatal("expected transient InspectJPEG on call 2")
				}
			}
			if idx == 3 {
				for _, pt := range call.PrefixTurns {
					if pt.Seq == 3 && len(pt.ImageJPEG) > 0 {
						t.Fatal("inspect_roi zoom crop leaked into SharedPrefixMemory!")
					}
				}
			}
		}
	})

	// Unchanged screen triggers unchanged_or_oscillation before hitting pause limit.
	t.Run("unchanged_triggers_reflect", func(t *testing.T) {
		same := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 50, G: 50, B: 50, A: 255})
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: same, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "Same", Integrity: domain.IntegrityMedium}},
			{EncodedJPEG: same, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "Same", Integrity: domain.IntegrityMedium}},
		}}
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}, Summary: "click"}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			return PlanDecision{Done: true, Summary: "ok"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		var gotTrigger string
		mp.onReflect = func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			gotTrigger = req.TriggerReason
			return ReflectDecision{GoalSatisfied: true, ShouldContinue: false, NextActionPlan: "done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-unch", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			PostVerifier: func(context.Context, domain.ObservationSnapshot, domain.ObservationSnapshot, domain.Action) (bool, string) {
				return true, "ok"
			},
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectSmart,
		})
		// Make proposer return OutcomeSubmitted so post-verify evaluates unchanged screen immediately.
		eng.cfg.Proposer = &fakePrefixProposer{results: []domain.ActionResult{{Outcome: domain.OutcomeSubmitted}}}
		res, err := eng.Run(context.Background(), "t-unch", "Click once", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if gotTrigger != "unchanged_or_oscillation" {
			t.Fatalf("expected unchanged_or_oscillation, got %q", gotTrigger)
		}
	})

	// Fail-closed invariant (Fix #1): OutcomeRejected, OutcomeFailed, and propErr MUST NEVER
	// become RunCompleted or auto-retry — even when Reflector returns {goal_satisfied:true, should_continue:false}
	// or {goal_satisfied:false, should_continue:true}. Reflector runs strictly read-only when zero
	// side effects occurred, solely to enrich Detail / ClarifyQuestion.
	t.Run("action_rejected_or_failed_always_fail_closed", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			res      domain.ActionResult
			err      error
			rDec     ReflectDecision
			wantStat RunStatus
			wantSafe bool
			wantAmb  bool
		}{
			{
				name:     "failed_reflect_claims_done",
				res:      domain.ActionResult{Outcome: domain.OutcomeFailed, Reason: "element gone"},
				rDec:     ReflectDecision{GoalSatisfied: true, ShouldContinue: false, FailureDiagnosis: "diag done"},
				wantStat: RunPausedRejected, wantSafe: false, wantAmb: false,
			},
			{
				name:     "failed_reflect_claims_continue",
				res:      domain.ActionResult{Outcome: domain.OutcomeFailed, Reason: "element gone"},
				rDec:     ReflectDecision{GoalSatisfied: false, ShouldContinue: true, FailureDiagnosis: "diag retry"},
				wantStat: RunPausedRejected, wantSafe: false, wantAmb: false,
			},
			{
				name:     "rejected_reflect_claims_done",
				res:      domain.ActionResult{Outcome: domain.OutcomeRejected, Reason: "stale target"},
				rDec:     ReflectDecision{GoalSatisfied: true, ShouldContinue: false, FailureDiagnosis: "diag rej done"},
				wantStat: RunPausedRejected, wantSafe: false, wantAmb: false,
			},
			{
				name:     "prop_err_rejected_reflect_claims_continue",
				res:      domain.ActionResult{Outcome: domain.OutcomeRejected, Reason: "denied"},
				err:      fmt.Errorf("ipc rejected"),
				rDec:     ReflectDecision{GoalSatisfied: false, ShouldContinue: true, FailureDiagnosis: "diag ipc rej"},
				wantStat: RunPausedRejected, wantSafe: false, wantAmb: false,
			},
			{
				name:     "prop_err_failed_reflect_claims_done",
				res:      domain.ActionResult{Outcome: domain.OutcomeFailed, Reason: "failed"},
				err:      fmt.Errorf("ipc failed"),
				rDec:     ReflectDecision{GoalSatisfied: true, ShouldContinue: false, FailureDiagnosis: "diag ipc fail"},
				wantStat: RunPausedUnknown, wantSafe: false, wantAmb: true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				prop := &fakePrefixProposer{results: []domain.ActionResult{tc.res}, errs: []error{tc.err}}
				mp := &mockPrefixPlanner{}
				mp.onPlan = func(_ int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
					return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
				}
				reflCalled := 0
				mp.onReflect = func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
					reflCalled++
					if req.TriggerReason != "action_rejected_or_failed" {
						t.Errorf("unexpected trigger %q", req.TriggerReason)
					}
					return tc.rDec, PrefixCallMeta{Target: mp.TargetKey()}, nil
				}
				eng, _ := NewEngine(Config{
					SessionID: "s-fc", ShareMode: domain.ShareFollowActive,
					Observer: &fakePrefixObserver{}, Proposer: prop, Planner: mp,
					ReflectMode: config.PlannerReflectSmart,
				})
				res, _ := eng.Run(context.Background(), "t-fc", "Try action", 1)
				if res.Status != tc.wantStat {
					t.Fatalf("status=%s want %s (detail=%q)", res.Status, tc.wantStat, res.Detail)
				}
				if res.Checkpoint.SafeToResume != tc.wantSafe || res.Checkpoint.HasAmbiguousPending != tc.wantAmb {
					t.Fatalf("checkpoint mismatch: %+v", res.Checkpoint)
				}
				if len(prop.props) != 1 || reflCalled != 1 {
					t.Fatalf("expected 1 proposal (no auto-retry) and 1 read-only reflect, got props=%d refl=%d", len(prop.props), reflCalled)
				}
				if !strings.Contains(res.Detail, tc.rDec.FailureDiagnosis) || res.ClarifyQuestion != tc.rDec.FailureDiagnosis {
					t.Fatalf("expected sanitized diagnosis enriched in Detail/ClarifyQuestion, got detail=%q q=%q", res.Detail, res.ClarifyQuestion)
				}
			})
		}

		// Side-effect/approval guards: Reflector MUST NOT run when DispatchedRunes>0, ProgressUnconfirmed,
		// ApprovalRequired, or ChallengeID != "".
		for _, guard := range []struct {
			name string
			res  domain.ActionResult
		}{
			{"dispatched_runes", domain.ActionResult{Outcome: domain.OutcomeFailed, DispatchedRunes: 5, Reason: "partial"}},
			{"progress_unconfirmed", domain.ActionResult{Outcome: domain.OutcomeFailed, ProgressUnconfirmed: true, Reason: "uncertain"}},
			{"approval_challenge", domain.ActionResult{Outcome: domain.OutcomeRejected, ChallengeID: "ch-1", Reason: "needs approval"}},
		} {
			t.Run("skip_reflect_"+guard.name, func(t *testing.T) {
				prop := &fakePrefixProposer{results: []domain.ActionResult{guard.res}}
				mp := &mockPrefixPlanner{}
				mp.onPlan = func(_ int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
					return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
				}
				reflCalled := 0
				mp.onReflect = func(_ int, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
					reflCalled++
					return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, PrefixCallMeta{Target: mp.TargetKey()}, nil
				}
				eng, _ := NewEngine(Config{
					SessionID: "s-guard", ShareMode: domain.ShareFollowActive,
					Observer: &fakePrefixObserver{}, Proposer: prop, Planner: mp,
					ReflectMode: config.PlannerReflectSmart,
				})
				res, _ := eng.Run(context.Background(), "t-guard", "Try guarded", 1)
				if res.Status != RunPausedRejected || reflCalled != 0 {
					t.Fatalf("expected RunPausedRejected with 0 reflect calls, got status=%s refl=%d", res.Status, reflCalled)
				}
			})
		}
	})
}

func TestV093ReflectModesAlwaysAndOffAndTimeoutNoCooldown(t *testing.T) {
	t.Run("always_and_off", func(t *testing.T) {
		mpAlways := &mockPrefixPlanner{}
		mpAlways.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 1}}, PrefixCallMeta{Target: mpAlways.TargetKey()}, nil
			}
			return PlanDecision{Done: true, Summary: "ok"}, PrefixCallMeta{Target: mpAlways.TargetKey()}, nil
		}
		mpAlways.onReflect = func(_ int, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			return ReflectDecision{GoalSatisfied: false, ShouldContinue: true}, PrefixCallMeta{Target: mpAlways.TargetKey()}, nil
		}
		// Return satisfied on done_gate.
		var rIdx int
		mpAlways.onReflect = func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			rIdx++
			if req.TriggerReason == "done_gate" {
				return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, PrefixCallMeta{Target: mpAlways.TargetKey()}, nil
			}
			return ReflectDecision{GoalSatisfied: false, ShouldContinue: true}, PrefixCallMeta{Target: mpAlways.TargetKey()}, nil
		}
		engAlways, _ := NewEngine(Config{
			SessionID: "s-alw", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mpAlways,
			ReflectMode: config.PlannerReflectAlways,
		})
		resA, _ := engAlways.Run(context.Background(), "t-alw", "Wait", 1)
		if resA.Status != RunCompleted || resA.Metrics.ReflectorCalls != 2 {
			t.Fatalf("always mode expected 2 reflects, got status=%s calls=%d", resA.Status, resA.Metrics.ReflectorCalls)
		}

		mpOff := &mockPrefixPlanner{}
		engOff, _ := NewEngine(Config{
			SessionID: "s-off", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mpOff,
			ReflectMode: config.PlannerReflectOff,
		})
		resO, _ := engOff.Run(context.Background(), "t-off", "Done", 1)
		if resO.Status != RunCompleted || resO.Metrics.ReflectorCalls != 0 {
			t.Fatalf("off mode expected 0 reflects, got status=%s calls=%d", resO.Status, resO.Metrics.ReflectorCalls)
		}
	})

	t.Run("timeout_degrades_gracefully_without_cooldown", func(t *testing.T) {
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 1}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			return PlanDecision{Done: true, Summary: "completed anyway"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		mp.onReflect = func(_ int, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			return ReflectDecision{}, PrefixCallMeta{}, ErrReflectTimeout
		}
		router, err := NewCooldownRouter(CooldownRouterConfig{
			Primary:    PlannerRoute{Key: mp.TargetKey(), Planner: mp},
			Cooldown:   time.Minute,
			MaxRetries: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-to", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: router,
			ReflectMode: config.PlannerReflectAlways,
		})
		res, err := eng.Run(context.Background(), "t-to", "Wait then done", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("timeout should degrade gracefully, got status=%s err=%v", res.Status, err)
		}
		if res.Metrics.ReflectorTimeouts != 2 {
			t.Fatalf("expected 2 reflector timeouts, got %d", res.Metrics.ReflectorTimeouts)
		}
		if !strings.Contains(res.Detail, "degraded") {
			t.Fatalf("expected degraded note on done_gate timeout, got %q", res.Detail)
		}
		if cooling, _ := router.Registry().InCooldown(mp.TargetKey()); cooling {
			t.Fatal("ErrReflectTimeout MUST NOT push primary planner into cooldown!")
		}
	})
}

func TestV093Payload413CompactRetrySteerSkillSensitiveAndBudgetOmit(t *testing.T) {
	// 1. HTTP 413 ErrPayloadTooLarge compacts and retries once cleanly.
	t.Run("413_compacts_and_retries_once", func(t *testing.T) {
		f1 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 10, G: 10, B: 10, A: 255})
		f2 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 80, G: 80, B: 80, A: 255})
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: f1, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
			{EncodedJPEG: f2, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T2", Integrity: domain.IntegrityMedium}},
		}}
		var returned413 bool
		var epochs []uint64
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			epochs = append(epochs, req.PrefixEpoch)
			if i == 0 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			if !returned413 {
				returned413 = true
				return PlanDecision{}, PrefixCallMeta{}, ErrPayloadTooLarge
			}
			return PlanDecision{Done: true, Summary: "ok after 413"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-413", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		res, err := eng.Run(context.Background(), "t-413", "Test 413", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if res.Metrics.PrefixCompactions < 1 || res.Metrics.PrefixEpoch <= 1 || len(epochs) != 3 || epochs[2] <= epochs[1] {
			t.Fatalf("expected bumped epoch after 413 compaction: epochs=%v metrics=%+v", epochs, res.Metrics)
		}
	})

	// 2. Steer() mid-reflect discards stale ReflectDecision and appends TurnKindGoalUpdate at tail.
	t.Run("steer_discards_stale_reflect_and_appends_tail", func(t *testing.T) {
		var eng *Engine
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{Done: true, Summary: "old done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			// Verify Turn 0 is untouched and TurnKindGoalUpdate appears at tail.
			if !strings.Contains(req.PrefixTurns[0].Text, "Original Goal") {
				t.Errorf("Turn 0 was mutated: %q", req.PrefixTurns[0].Text)
			}
			foundUpdate := false
			for _, pt := range req.PrefixTurns {
				if pt.Kind == TurnKindGoalUpdate && strings.Contains(pt.Text, "New Goal") {
					foundUpdate = true
				}
			}
			if !foundUpdate {
				t.Errorf("expected TurnKindGoalUpdate in PrefixTurns: %+v", req.PrefixTurns)
			}
			return PlanDecision{Done: true, Summary: "new goal done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		mp.onReflect = func(i int, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			if i == 0 {
				eng.Steer("New Goal")
				return ReflectDecision{GoalSatisfied: false, ShouldContinue: false, FailureDiagnosis: "STALE DIAGNOSIS"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, _ = NewEngine(Config{
			SessionID: "s-steer", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mp,
			ReflectMode: config.PlannerReflectSmart,
		})
		res, err := eng.Run(context.Background(), "t-steer", "Original Goal", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("stale reflect must be discarded; got status=%s detail=%s err=%v", res.Status, res.Detail, err)
		}
		if strings.Contains(res.Detail, "STALE DIAGNOSIS") {
			t.Fatalf("stale reflect leaked into detail: %q", res.Detail)
		}
	})

	// 3. SkillGuidanceFn appends once at tail without mutating Turn 0 or duplicating.
	t.Run("skill_guidance_deduped_tail_append", func(t *testing.T) {
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i < 2 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 1}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-sk", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mp,
			ReflectMode: config.PlannerReflectOff,
			SkillGuidanceFn: func(domain.WindowIdentity, string) string {
				return "Step 1: open menu\nStep 2: export"
			},
		})
		res, err := eng.Run(context.Background(), "t-sk", "Export", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v", res.Status, err)
		}
		skillTurns := 0
		for _, pt := range mp.prefixCalls[2].PrefixTurns {
			if pt.Kind == TurnKindSkillContext {
				skillTurns++
			}
		}
		if skillTurns != 1 {
			t.Fatalf("expected exactly 1 TurnKindSkillContext, got %d", skillTurns)
		}
		if strings.Contains(mp.prefixCalls[2].PrefixTurns[0].Text, "open menu") {
			t.Fatal("skill guidance mutated Turn 0")
		}
	})

	// 4. Sensitive frames unconditionally excluded from SharedPrefixMemory even when AllowSensitiveTargets=true.
	t.Run("sensitive_frame_excluded_even_full_auto", func(t *testing.T) {
		sensImg := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: sensImg, ActiveWindow: domain.WindowIdentity{WindowID: "w-sens", AppID: "com.pw", Title: "Vault", SensitiveApp: true, Integrity: domain.IntegrityMedium}},
			{EncodedJPEG: sensImg, ActiveWindow: domain.WindowIdentity{WindowID: "w-sens", AppID: "com.pw", Title: "Vault", SensitiveApp: true, Integrity: domain.IntegrityMedium}},
		}}
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			meta := PrefixCallMeta{Target: mp.TargetKey()}
			if !req.OmitScreenshot {
				meta.ImagesInWire = 1
			}
			if i == 0 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}}}, meta, nil
			}
			return PlanDecision{Done: true, Summary: "done"}, meta, nil
		}
		mp.onReflect = func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			meta := PrefixCallMeta{Target: mp.TargetKey()}
			if !req.OmitScreenshot {
				meta.ImagesInWire = 1
			}
			if req.TriggerReason == "done_gate" {
				return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, meta, nil
			}
			return ReflectDecision{GoalSatisfied: false, ShouldContinue: true}, meta, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-sens", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			AllowSensitiveTargets: true,
			InterStepSettleDelay:  -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		res, err := eng.Run(context.Background(), "t-sens", "Check vault", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		for _, pt := range mp.prefixCalls[1].PrefixTurns {
			if len(pt.ImageJPEG) > 0 {
				t.Fatal("sensitive screenshot leaked into SharedPrefixMemory despite unconditional block!")
			}
		}
	})

	// 5. MaxImagesPerTask=1 sets OmitScreenshot=true on subsequent PlanWithPrefix AND ReflectWithPrefix.
	t.Run("max_images_sets_omit_on_plan_and_reflect", func(t *testing.T) {
		img := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 12, G: 34, B: 56, A: 255})
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: img, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
			{EncodedJPEG: img, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T2", Integrity: domain.IntegrityMedium}},
		}}
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			meta := PrefixCallMeta{Target: mp.TargetKey()}
			if !req.OmitScreenshot {
				meta.ImagesInWire = 1
			}
			if i == 0 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}}}, meta, nil
			}
			return PlanDecision{Done: true, Summary: "done"}, meta, nil
		}
		mp.onReflect = func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			meta := PrefixCallMeta{Target: mp.TargetKey()}
			if !req.OmitScreenshot {
				meta.ImagesInWire = 1
			}
			if req.TriggerReason == "done_gate" {
				return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, meta, nil
			}
			return ReflectDecision{GoalSatisfied: false, ShouldContinue: true}, meta, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-bud", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			MaxImagesPerTask:     1,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectAlways,
		})
		res, err := eng.Run(context.Background(), "t-bud", "One image", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v", res.Status, err)
		}
		if mp.prefixCalls[0].OmitScreenshot {
			t.Fatal("expected first PlanWithPrefix to allow image")
		}
		if !mp.prefixCalls[1].OmitScreenshot {
			t.Fatal("expected second PlanWithPrefix to set OmitScreenshot=true")
		}
		for _, pt := range mp.prefixCalls[1].PrefixTurns {
			if len(pt.ImageJPEG) > 0 {
				t.Fatal("expected historical images stripped when image budget exhausted")
			}
		}
		if len(mp.reflCalls) == 0 || !mp.reflCalls[0].OmitScreenshot {
			t.Fatalf("expected ReflectWithPrefix to set OmitScreenshot=true when budget exhausted, got %+v", mp.reflCalls)
		}
	})
}

func TestV093CheckpointV2RoundTripResumeAndLegacyCompat(t *testing.T) {
	// Legacy SchemaVersion==0 remains accepted.
	legacy := CheckpointState{
		TaskID:       "legacy-1",
		Prompt:       "Legacy task",
		NextSeq:      2,
		SafeToResume: true,
		Transcript:   []StepTranscript{{Seq: 1, ActionID: "s1", ActionKind: "click", Summary: "ok", Outcome: "verified", Verified: true}},
	}
	if err := legacy.ValidateForResume(); err != nil {
		t.Fatalf("legacy schema_version=0 should be accepted, got %v", err)
	}

	// Unknown SchemaVersion > 2 rejected.
	badVer := legacy
	badVer.SchemaVersion = 99
	if err := badVer.ValidateForResume(); err == nil {
		t.Fatal("expected schema_version=99 rejected")
	}

	// Negative counters rejected.
	badCounter := legacy
	badCounter.SchemaVersion = 2
	badCounter.DoneRejections = -1
	if err := badCounter.ValidateForResume(); err == nil {
		t.Fatal("expected negative DoneRejections rejected")
	}

	// Resume preserves v2 counters AND honest outcome labels (never marking no_delta/rejected/failed as succeeded).
	cp := CheckpointState{
		SchemaVersion:          2,
		TaskID:                 "t-res",
		Prompt:                 "Finish form",
		NextSeq:                4,
		SafeToResume:           true,
		ConsecutiveUnchanged:   1,
		LastUnchangedActionKey: "click:1,1::",
		DoneRejections:         1,
		ReflectorCalls:         3,
		VerifiedMutatingSteps:  5,
		TotalImageBytesSent:    4096,
		UniqueImagesSent:       2,
		Transcript: []StepTranscript{
			{Seq: 1, ActionID: "s1", ActionKind: "click", Summary: "bad click", Outcome: "rejected", Verified: false},
			{Seq: 2, ActionID: "s2", ActionKind: "open_app", Summary: "missing app", Outcome: "failed", Verified: false},
			{Seq: 3, ActionID: "s3", ActionKind: "click", Summary: "no change", Outcome: outcomeSubmittedNoVisualDelta, Verified: false},
		},
	}
	mp := &mockPrefixPlanner{}
	mp.onPlan = func(_ int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
		summary := req.PrefixTurns[1].Text
		if !strings.Contains(summary, "rejected, NOT executed") || !strings.Contains(summary, "failed") || !strings.Contains(summary, "submitted_no_visual_delta, NOT verified") {
			t.Errorf("resume summary lost honest outcome labels: %s", summary)
		}
		return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
	}
	mp.onReflect = func(_ int, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
		// Second done rejection hits max 2 immediately because DoneRejections=1 was restored!
		return ReflectDecision{GoalSatisfied: false, ShouldContinue: true, FailureDiagnosis: "still incomplete"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
	}
	eng, _ := NewEngine(Config{
		SessionID: "s-res", ShareMode: domain.ShareFollowActive,
		Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mp,
		ReflectMode: config.PlannerReflectSmart,
	})
	res, err := eng.ResumeFromCheckpoint(context.Background(), cp, 1)
	if err != nil {
		t.Fatalf("ResumeFromCheckpoint err: %v", err)
	}
	if res.Status != RunPausedClarification {
		t.Fatalf("expected RunPausedClarification on 2nd cumulative done rejection, got %s", res.Status)
	}
	if res.Checkpoint.DoneRejections != 2 || res.Checkpoint.ReflectorCalls != 4 ||
		res.Checkpoint.VerifiedMutatingSteps != 5 || res.Checkpoint.TotalImageBytesSent != 4096 || res.Checkpoint.UniqueImagesSent != 2 {
		t.Fatalf("v2 counters not preserved across resume: %+v", res.Checkpoint)
	}
}

func TestV093ReasoningEffortWireAndAnthropicToolResultPairing(t *testing.T) {
	// 1. OpenAICompatPlanner passes reasoning_effort when DisableThinking=false.
	var gotChat map[string]any
	chatCli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotChat)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"ok\"}"}}]}`)),
		}, nil
	})}
	dt := false
	op, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:        "https://api.openai.com/v1/chat/completions",
		Model:           "gpt-4o",
		APIKey:          "sk-test",
		DisableThinking: &dt,
		ReasoningEffort: "low",
		HTTPClient:      chatCli,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	if _, err := op.Plan(context.Background(), PlanRequest{TaskID: "t1", Prompt: "hi"}); err != nil {
		t.Fatal(err)
	}
	if gotChat["reasoning_effort"] != "low" {
		t.Fatalf("expected reasoning_effort=low, got %v", gotChat["reasoning_effort"])
	}

	// 2. OpenAIResponsesPlanner passes reasoning.effort when DisableThinking=false.
	var gotResp map[string]any
	respCli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotResp)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":true,\"summary\":\"ok\"}"}]}]}`)),
		}, nil
	})}
	rp, err := NewOpenAIResponsesPlanner(OpenAICompatConfig{
		Endpoint:        "https://api.openai.com/v1/responses",
		Model:           "o4-mini",
		APIKey:          "sk-test",
		DisableThinking: &dt,
		ReasoningEffort: "medium",
		HTTPClient:      respCli,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rp.Close()
	if _, err := rp.Plan(context.Background(), PlanRequest{TaskID: "t2", Prompt: "hi"}); err != nil {
		t.Fatal(err)
	}
	rm, ok := gotResp["reasoning"].(map[string]any)
	if !ok || rm["effort"] != "medium" {
		t.Fatalf("expected reasoning={effort:medium}, got %v", gotResp["reasoning"])
	}

	// 3. Anthropic tool_use id -> next user turn tool_result pairing via Engine loop.
	var anthPayloads []string
	var aStep int
	anthCli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		anthPayloads = append(anthPayloads, string(raw))
		aStep++
		if aStep == 1 {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"content":[{"type":"tool_use","id":"toolu_abc","name":"desktop_action","input":{"kind":"wait","wait_ms":1,"summary":"wait"}}],"usage":{"input_tokens":100,"output_tokens":20}}`)),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"content":[{"type":"tool_use","id":"toolu_fin","name":"finish_task","input":{"summary":"done"}}],"usage":{"input_tokens":120,"output_tokens":15}}`)),
		}, nil
	})}
	ap, err := NewAnthropicCompatPlanner(AnthropicCompatConfig{
		Endpoint:   "https://api.anthropic.com/v1/messages",
		Model:      "claude-sonnet-4-20250514",
		APIKey:     "sk-ant-test",
		HTTPClient: anthCli,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ap.Close()
	eng, _ := NewEngine(Config{
		SessionID: "s-ant", ShareMode: domain.ShareFollowActive,
		Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: ap,
		ReflectMode: config.PlannerReflectOff,
	})
	res, err := eng.Run(context.Background(), "t-ant", "Wait then done", 1)
	if err != nil || res.Status != RunCompleted {
		t.Fatalf("anthropic loop failed: status=%s err=%v detail=%s", res.Status, err, res.Detail)
	}
	if len(anthPayloads) != 2 || !strings.Contains(anthPayloads[1], `"tool_result"`) || !strings.Contains(anthPayloads[1], `"toolu_abc"`) {
		t.Fatalf("expected tool_result pairing for toolu_abc in 2nd Anthropic request, got %s", strings.Join(anthPayloads, "\n---\n"))
	}
}

func TestV093EngineVerbatimPrefixAndAllRemainingFixes(t *testing.T) {
	// Fix #2: Engine end-to-end byte-identical prefix across Turn 1 and Turn 2 (OpenAI Chat & Responses).
	t.Run("engine_byte_identical_prefix_chat_and_responses", func(t *testing.T) {
		f1 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 11, G: 22, B: 33, A: 255})
		f2 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 99, G: 88, B: 77, A: 255})
		var mu sync.Mutex
		var chatBodies []map[string]any
		chatStep := 0
		chatCli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			chatBodies = append(chatBodies, b)
			chatStep++
			n := chatStep
			mu.Unlock()
			var resp string
			if n == 1 {
				// Include trailing whitespace in assistant content to verify verbatim replay!
				resp = `{"choices":[{"message":{"content":"  {\"done\":false,\"summary\":\"first click\",\"action\":{\"kind\":\"click\",\"x\":10,\"y\":20}}  \n"}}]}`
			} else {
				resp = `{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"all done\"}"}}]}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(resp))}, nil
		})}
		op, err := NewOpenAICompatPlanner(OpenAICompatConfig{Endpoint: "https://api.openai.com/v1/chat/completions", Model: "gpt-4o", APIKey: "sk", SendImage: true, HTTPClient: chatCli})
		if err != nil {
			t.Fatal(err)
		}
		defer op.Close()
		engChat, _ := NewEngine(Config{
			SessionID: "s-bp-chat", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{frames: []domain.ObservationSnapshot{
				{EncodedJPEG: f1, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
				{EncodedJPEG: f2, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T2", Integrity: domain.IntegrityMedium}},
			}},
			Proposer: &fakePrefixProposer{}, Planner: op,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		chatRes, err := engChat.Run(context.Background(), "t-bp-chat", "Click then finish", 1)
		if err != nil || chatRes.Status != RunCompleted {
			t.Fatalf("chat engine run failed: status=%s err=%v detail=%s", chatRes.Status, err, chatRes.Detail)
		}
		// Turn 1 sends f1, Turn 2 sends f1 + f2 (with prior landing crosshair overlay) -> exact Base64 total wire bytes.
		lp := domain.Point{X: 10, Y: 20}
		f2Vis, _, okVis := buildPlannerVisualImageWithLanding(
			domain.ObservationSnapshot{
				EncodedJPEG:  f2,
				ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T2", Integrity: domain.IntegrityMedium},
			},
			nil, nil, &lp,
		)
		if !okVis {
			f2Vis = f2
		}
		wantChatB64 := base64EncodedBytes(int64(len(f1)))*2 + base64EncodedBytes(int64(len(f2Vis)))
		if chatRes.Metrics.TotalImageBytesSent != wantChatB64 {
			t.Fatalf("Chat TotalImageBytesSent=%d, want exact Base64 %d", chatRes.Metrics.TotalImageBytesSent, wantChatB64)
		}
		mu.Lock()
		m0, _ := chatBodies[0]["messages"].([]any)
		m1, _ := chatBodies[1]["messages"].([]any)
		mu.Unlock()
		if len(m0) != 2 || len(m1) != 4 {
			t.Fatalf("expected merged user messages [2 -> 4], got %d -> %d", len(m0), len(m1))
		}
		for i := range m0 {
			b0, _ := json.Marshal(m0[i])
			b1, _ := json.Marshal(m1[i])
			if !bytes.Equal(b0, b1) {
				t.Fatalf("Chat Turn 2 msg[%d] drifted from Turn 1:\nturn1=%s\nturn2=%s", i, b0, b1)
			}
		}
		// Assistant msg[2] in Turn 2 MUST keep trailing whitespace verbatim.
		asstMsg, _ := m1[2].(map[string]any)
		if asstContent, _ := asstMsg["content"].(string); !strings.HasPrefix(asstContent, "  {") || !strings.HasSuffix(asstContent, "  \n") {
			t.Fatalf("Chat assistant message was not replayed verbatim: %q", asstContent)
		}

		// OpenAI Responses end-to-end byte-identical prefix check.
		var respBodies []map[string]any
		respStep := 0
		respCli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			respBodies = append(respBodies, b)
			respStep++
			n := respStep
			mu.Unlock()
			var resp string
			if n == 1 {
				resp = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":false,\"summary\":\"first\",\"action\":{\"kind\":\"click\",\"x\":10,\"y\":20}} \n"}]}]}`
			} else {
				resp = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":true,\"summary\":\"done\"}"}]}]}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(resp))}, nil
		})}
		rp, err := NewOpenAIResponsesPlanner(OpenAICompatConfig{Endpoint: "https://api.openai.com/v1/responses", Model: "gpt-5.1", APIKey: "sk", SendImage: true, HTTPClient: respCli})
		if err != nil {
			t.Fatal(err)
		}
		defer rp.Close()
		engResp, _ := NewEngine(Config{
			SessionID: "s-bp-resp", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{frames: []domain.ObservationSnapshot{
				{EncodedJPEG: f1, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
				{EncodedJPEG: f2, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T2", Integrity: domain.IntegrityMedium}},
			}},
			Proposer: &fakePrefixProposer{}, Planner: rp,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		if res, err := engResp.Run(context.Background(), "t-bp-resp", "Click then finish", 1); err != nil || res.Status != RunCompleted {
			t.Fatalf("responses engine run failed: status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		mu.Lock()
		in0, _ := respBodies[0]["input"].([]any)
		in1, _ := respBodies[1]["input"].([]any)
		mu.Unlock()
		if len(in0) != 2 || len(in1) != 4 {
			t.Fatalf("expected merged Responses input [2 -> 4], got %d -> %d", len(in0), len(in1))
		}
		for i := range in0 {
			b0, _ := json.Marshal(in0[i])
			b1, _ := json.Marshal(in1[i])
			if !bytes.Equal(b0, b1) {
				t.Fatalf("Responses Turn 2 input[%d] drifted from Turn 1:\nturn1=%s\nturn2=%s", i, b0, b1)
			}
		}
	})

	// Fix #3: Atomic Steer() (prompt, goalVersion) snapshot under -race.
	t.Run("atomic_steer_snapshot_race", func(t *testing.T) {
		eng, err := NewEngine(Config{
			SessionID: "s-steer-race", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: &mockPrefixPlanner{},
		})
		if err != nil {
			t.Fatal(err)
		}
		eng.initSteerState("goal-0", nil)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 1; i <= 500; i++ {
				eng.Steer(fmt.Sprintf("goal-%d", i))
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				p, gv := eng.currentGoalSnapshot()
				want := fmt.Sprintf("goal-%d", gv-1)
				if p != want {
					t.Errorf("torn Steer snapshot: prompt=%q goalVersion=%d (want %q)", p, gv, want)
				}
			}
		}()
		wg.Wait()
	})

	// Fix #4: Pre-flight Base64 budget strips historical images first, accounts failed 413 wire bytes,
	// and ResumeFromCheckpoint restores UniqueImagesSent & TotalImageBytesSent.
	t.Run("base64_wire_budget_failed_accounting_and_resume_restore", func(t *testing.T) {
		f1 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 1, G: 2, B: 3, A: 255})
		f2 := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 20, G: 40, B: 60, A: 255})
		b64Size := base64EncodedBytes(int64(len(f1)))
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: f1, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
			{EncodedJPEG: f2, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T2", Integrity: domain.IntegrityMedium}},
		}}
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}}}, PrefixCallMeta{WireImageBytes: b64Size, ImagesInWire: 1, Target: mp.TargetKey()}, nil
			}
			return PlanDecision{Done: true, Summary: "ok"}, PrefixCallMeta{WireImageBytes: b64Size, ImagesInWire: 1, Target: mp.TargetKey()}, nil
		}
		// Budget fits 2x b64Size (Turn 1 + Turn 2 active), NOT 3x b64Size (Turn 1 + hist + Turn 2 active).
		eng, _ := NewEngine(Config{
			SessionID: "s-b64", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			MaxImageBytesPerTask: b64Size*2 + 16,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		res, err := eng.Run(context.Background(), "t-b64", "Budget strip hist", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if mp.prefixCalls[1].OmitScreenshot {
			t.Fatal("Turn 2 should strip historical image first instead of omitting active screenshot")
		}
		for _, pt := range mp.prefixCalls[1].PrefixTurns {
			if len(pt.ImageJPEG) > 0 {
				t.Fatal("historical image should have been stripped to stay within Base64 wire budget")
			}
		}

		// Resume with UniqueImagesSent == MaxImagesPerTask MUST immediately omit screenshot.
		mpRes := &mockPrefixPlanner{}
		engRes, _ := NewEngine(Config{
			SessionID: "s-res-bud", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mpRes,
			MaxImagesPerTask: 2, ReflectMode: config.PlannerReflectOff,
		})
		cp := CheckpointState{
			SchemaVersion:       2,
			TaskID:              "t-res-bud",
			Prompt:              "Resume budget",
			NextSeq:             3,
			SafeToResume:        true,
			UniqueImagesSent:    2,
			TotalImageBytesSent: b64Size * 2,
		}
		if _, err := engRes.ResumeFromCheckpoint(context.Background(), cp, 1); err != nil {
			t.Fatalf("ResumeFromCheckpoint: %v", err)
		}
		if !mpRes.prefixCalls[0].OmitScreenshot {
			t.Fatal("ResumeFromCheckpoint must restore plannerImagesSent=cp.UniqueImagesSent and enforce MaxImagesPerTask")
		}
	})

	// Fix #5: Engine cross-target fallback triggers ResetToColdSummary before Turn 2 commit.
	t.Run("engine_cross_target_cold_reanchor", func(t *testing.T) {
		primKey := PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://prim.test/v1", Model: "m-prim"}
		fbKey := PlannerTargetKey{Protocol: "anthropic", Endpoint: "https://fb.test/v1", Model: "claude-fb"}
		mp := &mockPrefixPlanner{target: primKey}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			switch i {
			case 0:
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}}, ExtraContent: json.RawMessage(`{"sig":"PRIM_ONLY"}`)}, PrefixCallMeta{Target: primKey, RawAssistantText: `{"prim":"PRIM_ONLY"}`}, nil
			case 1:
				// Simulate CooldownRouter switching to fbKey.
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 30, Y: 30}}}, PrefixCallMeta{Target: fbKey, AnthropicBlocksRaw: []json.RawMessage{json.RawMessage(`{"type":"tool_use","id":"t_fb","name":"desktop_action","input":{"kind":"click","x":30,"y":30}}`)}}, nil
			default:
				return PlanDecision{Done: true, Summary: "done on fb"}, PrefixCallMeta{Target: fbKey}, nil
			}
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-reanchor", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{}, Proposer: &fakePrefixProposer{}, Planner: mp,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		res, err := eng.Run(context.Background(), "t-reanchor", "Switch target", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v", res.Status, err)
		}
		if res.Metrics.PrefixCompactions < 1 {
			t.Fatalf("expected ResetToColdSummary to bump PrefixCompactions, got %+v", res.Metrics)
		}
		t2Raw := toJSON(mp.prefixCalls[2].PrefixTurns)
		if strings.Contains(t2Raw, "PRIM_ONLY") {
			t.Fatalf("fallback history leaked primary raw payload: %s", t2Raw)
		}
		if mp.prefixCalls[2].TargetKey != fbKey {
			t.Fatalf("expected active target updated to fbKey, got %+v", mp.prefixCalls[2].TargetKey)
		}
	})

	// Fix #6: Full sensitive-observation redaction across user & assistant turns (OpenAI + Anthropic).
	t.Run("full_sensitive_redaction_user_and_assistant", func(t *testing.T) {
		sensImg := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: sensImg, ActiveWindow: domain.WindowIdentity{WindowID: "w-s", AppID: "com.pw", Title: "SECRET_VAULT_TITLE", SensitiveApp: true, Integrity: domain.IntegrityMedium}},
			{EncodedJPEG: sensImg, ActiveWindow: domain.WindowIdentity{WindowID: "w-s", AppID: "com.pw", Title: "SECRET_VAULT_TITLE", SensitiveApp: true, Integrity: domain.IntegrityMedium}},
		}}
		anthKey := PlannerTargetKey{Protocol: "anthropic", Endpoint: "https://api.anthropic.com/v1/messages", Model: "claude-sonnet-4-5"}
		mp := &mockPrefixPlanner{target: anthKey}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{
					Action: &domain.Action{Kind: domain.ActionText, Text: "SUPER_SECRET_PASSWORD"},
				}, PrefixCallMeta{
					Target: anthKey,
					AnthropicBlocksRaw: []json.RawMessage{
						json.RawMessage(`{"type":"thinking","thinking":"SECRET_THOUGHT","signature":"sig"}`),
						json.RawMessage(`{"type":"tool_use","id":"toolu_sens_1","name":"desktop_action","input":{"kind":"text","text":"SUPER_SECRET_PASSWORD"}}`),
					},
				}, nil
			}
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: anthKey}, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-sens-full", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			AllowSensitiveTargets: true,
			InterStepSettleDelay:  -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		res, err := eng.Run(context.Background(), "t-sens-full", "Check vault", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		histRaw := toJSON(mp.prefixCalls[1].PrefixTurns)
		for _, pt := range mp.prefixCalls[1].PrefixTurns {
			if pt.Protocol != nil {
				for _, rm := range pt.Protocol.AnthropicBlocksRaw {
					histRaw += "\n" + string(rm)
				}
			}
		}
		for _, check := range []struct {
			label string
			val   string
		}{
			{"window_title", "SECRET_VAULT_TITLE"},
			{"action_text", "SUPER_SECRET_PASSWORD"},
			{"thought", "SECRET_THOUGHT"},
		} {
			if strings.Contains(histRaw, check.val) {
				t.Fatalf("sensitive field %q leaked into PrefixTurns (len=%d)", check.label, len(histRaw))
			}
		}
		if !strings.Contains(histRaw, "sensitive target frame and screen context omitted") || !strings.Contains(histRaw, `"redacted":"sensitive_target"`) {
			t.Fatalf("expected redacted user and tool_use placeholders (len=%d)", len(histRaw))
		}
		// Ensure Anthropic tool_use ID preserved so pairing stays valid.
		if mp.prefixCalls[1].PrefixTurns[2].Protocol == nil || mp.prefixCalls[1].PrefixTurns[2].Protocol.ToolUseID != "toolu_sens_1" {
			t.Fatalf("expected redacted tool_use id preserved (has_protocol=%t len=%d)", mp.prefixCalls[1].PrefixTurns[2].Protocol != nil, len(histRaw))
		}
	})

	// Fix #8: Multi-turn HTTP 413 on Turn 1 (no historical images) shrinks JPEG & records failed attempt wire bytes.
	t.Run("turn1_413_shrinks_active_jpeg_and_records_failed_bytes", func(t *testing.T) {
		bigImg := makeNoisyTestJPEG(t, 240, 180)
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: bigImg, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
		}}
		mp := &mockPrefixPlanner{}
		var seenLens []int
		mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			seenLens = append(seenLens, len(req.Observation.EncodedJPEG))
			if i == 0 {
				return PlanDecision{}, PrefixCallMeta{WireImageBytes: base64EncodedBytes(int64(len(bigImg))), ImagesInWire: 1, Target: mp.TargetKey()}, ErrPayloadTooLarge
			}
			return PlanDecision{Done: true, Summary: "ok shrunk"}, PrefixCallMeta{WireImageBytes: base64EncodedBytes(int64(len(req.Observation.EncodedJPEG))), ImagesInWire: 1, Target: mp.TargetKey()}, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-413-t1", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			ReflectMode: config.PlannerReflectOff,
		})
		res, err := eng.Run(context.Background(), "t-413-t1", "Shrink active", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if len(seenLens) != 2 || seenLens[1] >= seenLens[0] {
			t.Fatalf("expected active JPEG shrunk on Turn 1 413 retry, got lengths %v", seenLens)
		}
		wantTotal := base64EncodedBytes(int64(seenLens[0])) + base64EncodedBytes(int64(seenLens[1]))
		if res.Metrics.TotalImageBytesSent != wantTotal {
			t.Fatalf("expected TotalImageBytesSent=%d (including failed 413 attempt), got %d", wantTotal, res.Metrics.TotalImageBytesSent)
		}
	})

	// Fix #12: OutcomeVerified fresh post-action frame capture for ReflectMode=always,
	// and done_gate seq increment.
	t.Run("outcome_verified_captures_fresh_frame_and_done_gate_bumps_seq", func(t *testing.T) {
		preImg := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 10, G: 10, B: 10, A: 255})
		postImg := makeSolidTestJPEG(t, 120, 90, color.RGBA{R: 10, G: 200, B: 10, A: 255})
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: preImg, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "Pre", Integrity: domain.IntegrityMedium}},
			{EncodedJPEG: postImg, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "Post", Integrity: domain.IntegrityMedium}},
		}}
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			switch i {
			case 0:
				return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}}}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			case 1:
				return PlanDecision{Done: true, Summary: "try 1"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			default:
				if req.StepSeq <= mp.prefixCalls[1].StepSeq {
					t.Errorf("expected done_gate rejection to increment seq (%d -> %d)", mp.prefixCalls[1].StepSeq, req.StepSeq)
				}
				return PlanDecision{Done: true, Summary: "try 2"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
		}
		var sawFreshPostFrame bool
		doneGateCalls := 0
		mp.onReflect = func(_ int, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			if req.TriggerReason == "always" {
				sawFreshPostFrame = bytes.Equal(req.Observation.EncodedJPEG, postImg)
				return ReflectDecision{GoalSatisfied: false, ShouldContinue: true}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			doneGateCalls++
			if doneGateCalls == 1 {
				return ReflectDecision{GoalSatisfied: false, ShouldContinue: true, FailureDiagnosis: "wait"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
			return ReflectDecision{GoalSatisfied: true, ShouldContinue: false}, PrefixCallMeta{Target: mp.TargetKey()}, nil
		}
		eng, _ := NewEngine(Config{
			SessionID: "s-fresh", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectAlways,
		})
		res, err := eng.Run(context.Background(), "t-fresh", "Click then verify", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if !sawFreshPostFrame {
			t.Fatal("OutcomeVerified ReflectMode=always must capture fresh post-action frame instead of stale pre-action screenshot")
		}
	})
}
