package classic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
)

type w1bRoundTripper func(*http.Request) (*http.Response, error)

func (f w1bRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAnthropicCompatPlannerKeylessLANAndUserInstructions(t *testing.T) {
	const lanURL = "http://192.168.1.50:11434/v1/messages"
	if _, err := NewAnthropicCompatPlanner(AnthropicCompatConfig{
		Endpoint:              lanURL,
		AllowLANPlaintextHTTP: false,
		Model:                 "claude-proxy",
	}); err == nil {
		t.Fatal("expected Anthropic planner to reject RFC1918 HTTP when AllowLANPlaintextHTTP=false")
	}
	if _, err := NewAnthropicCompatPlanner(AnthropicCompatConfig{
		Endpoint:              "http://example.com:8080/v1/messages",
		AllowLANPlaintextHTTP: true,
		Model:                 "claude-proxy",
	}); err == nil {
		t.Fatal("expected Anthropic planner to reject public HTTP even with AllowLANPlaintextHTTP=true")
	}

	var capturedBody []byte
	var capturedKey string
	cli := &http.Client{
		Transport: w1bRoundTripper(func(r *http.Request) (*http.Response, error) {
			capturedKey = r.Header.Get("x-api-key")
			capturedBody, _ = io.ReadAll(r.Body)
			resp := `{"content":[{"type":"tool_use","name":"finish_task","input":{"summary":"ok"}}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(resp))}, nil
		}),
	}
	secret := "sk-proj-1234567890abcdefghijklmnop"
	ap, err := NewAnthropicCompatPlanner(AnthropicCompatConfig{
		Endpoint:              lanURL,
		AllowLANPlaintextHTTP: true,
		Model:                 "claude-proxy",
		UserInstructions:      "Reply concisely. leaked=" + secret,
		HTTPClient:            cli,
	})
	if err != nil {
		t.Fatalf("NewAnthropicCompatPlanner LAN keyless failed: %v", err)
	}
	defer ap.Close()
	if _, err := ap.Plan(context.Background(), PlanRequest{TaskID: "t1", Prompt: "test", StepSeq: 1}); err != nil {
		t.Fatalf("Anthropic LAN keyless Plan failed: %v", err)
	}
	var capturedPayload struct {
		System string `json:"system"`
	}
	if err := json.Unmarshal(capturedBody, &capturedPayload); err != nil {
		t.Fatalf("unmarshal anthropic payload: %v", err)
	}
	if capturedKey != "" {
		t.Fatalf("expected empty x-api-key for keyless LAN, got %q", capturedKey)
	}
	if !strings.Contains(capturedPayload.System, "<user_preferences>") || !strings.Contains(capturedPayload.System, "Reply concisely.") {
		t.Fatalf("Anthropic system prompt missing formatted user_preferences: %s", capturedPayload.System)
	}
	if strings.Contains(capturedPayload.System, secret) {
		t.Fatalf("raw secret leaked into Anthropic system prompt: %s", capturedPayload.System)
	}

	// OpenAI compat and OpenAI Responses also append formatted user_preferences.
	var oaiBody, respBody []byte
	oaiCli := &http.Client{
		Transport: w1bRoundTripper(func(r *http.Request) (*http.Response, error) {
			oaiBody, _ = io.ReadAll(r.Body)
			resp := `{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"ok\"}"}}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(resp))}, nil
		}),
	}
	op, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:              "http://192.168.1.50:11434/v1/chat/completions",
		AllowLANPlaintextHTTP: true,
		Model:                 "qwen3:8b",
		UserInstructions:      "Use Chinese summaries.",
		HTTPClient:            oaiCli,
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatPlanner: %v", err)
	}
	defer op.Close()
	if _, err := op.Plan(context.Background(), PlanRequest{TaskID: "t2", Prompt: "test", StepSeq: 1}); err != nil {
		t.Fatalf("OpenAICompatPlanner Plan: %v", err)
	}
	var oaiPayload struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(oaiBody, &oaiPayload); err != nil || len(oaiPayload.Messages) == 0 {
		t.Fatalf("unmarshal openai payload: %v", err)
	}
	if !strings.Contains(oaiPayload.Messages[0].Content, "<user_preferences>") || !strings.Contains(oaiPayload.Messages[0].Content, "Use Chinese summaries.") {
		t.Fatalf("OpenAI compat system prompt missing user_preferences: %s", oaiPayload.Messages[0].Content)
	}

	respCli := &http.Client{
		Transport: w1bRoundTripper(func(r *http.Request) (*http.Response, error) {
			respBody, _ = io.ReadAll(r.Body)
			var payload map[string]any
			_ = json.Unmarshal(respBody, &payload)
			resp := `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":true,\"summary\":\"ok\"}"}]}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(resp))}, nil
		}),
	}
	rp, err := NewOpenAIResponsesPlanner(OpenAICompatConfig{
		Endpoint:              "http://192.168.1.50:11434/v1/responses",
		AllowLANPlaintextHTTP: true,
		Model:                 "gpt-local",
		UserInstructions:      "Prefer minimal steps.",
		HTTPClient:            respCli,
	})
	if err != nil {
		t.Fatalf("NewOpenAIResponsesPlanner: %v", err)
	}
	defer rp.Close()
	if _, err := rp.Plan(context.Background(), PlanRequest{TaskID: "t3", Prompt: "test", StepSeq: 1}); err != nil {
		t.Fatalf("OpenAIResponsesPlanner Plan: %v", err)
	}
	var respPayload struct {
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal(respBody, &respPayload); err != nil {
		t.Fatalf("unmarshal openai_responses payload: %v", err)
	}
	if !strings.Contains(respPayload.Instructions, "<user_preferences>") || !strings.Contains(respPayload.Instructions, "Prefer minimal steps.") {
		t.Fatalf("OpenAI Responses instructions missing user_preferences: %s", respPayload.Instructions)
	}
}

type w1bFrameObserver struct {
	step int
	same bool
}

func (o *w1bFrameObserver) Displays(context.Context) ([]domain.DisplayInfo, error) {
	return []domain.DisplayInfo{{ID: "main", IsPrimary: true, LogicalBounds: domain.Rect{Width: 400, Height: 300}, PhysicalBounds: domain.Rect{Width: 400, Height: 300}, ScaleFactor: 1}}, nil
}

func (o *w1bFrameObserver) ActiveWindow(context.Context, int) (domain.WindowIdentity, error) {
	return domain.WindowIdentity{
		WindowID:             "win-1",
		PID:                  10,
		ProcessStartUnixNano: 1,
		Integrity:            domain.IntegrityMedium,
		Title:                fmt.Sprintf("Progress %d", o.step),
		Bounds:               domain.Rect{Width: 400, Height: 300},
	}, nil
}

func (o *w1bFrameObserver) Capture(context.Context, ports.CaptureRequest) (domain.ObservationSnapshot, error) {
	img := image.NewRGBA(image.Rect(0, 0, 160, 120))
	fill := color.RGBA{R: 220, G: 220, B: 225, A: 255}
	for y := 0; y < 120; y++ {
		for x := 0; x < 160; x++ {
			img.SetRGBA(x, y, fill)
		}
	}
	if !o.same {
		// Move a bright block on each capture so interior perceptual digest genuinely advances.
		bx := (o.step * 17) % 120
		by := (o.step * 11) % 80
		for y := by; y < by+30; y++ {
			for x := bx; x < bx+30; x++ {
				img.SetRGBA(x, y, color.RGBA{R: uint8((o.step * 43) % 250), G: 60, B: 180, A: 255})
			}
		}
		o.step++
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	title := "Progress"
	if !o.same {
		title = fmt.Sprintf("Progress %d", o.step)
	}
	return domain.ObservationSnapshot{
		ObservationID: fmt.Sprintf("obs-%d", o.step),
		EncodedJPEG:   buf.Bytes(),
		ActiveWindow: domain.WindowIdentity{
			WindowID:             "win-1",
			PID:                  10,
			ProcessStartUnixNano: 1,
			Integrity:            domain.IntegrityMedium,
			Title:                title,
			Bounds:               domain.Rect{Width: 400, Height: 300},
		},
	}, nil
}

type w1bProposer struct {
	outcome domain.Outcome
}

func (p *w1bProposer) Propose(_ context.Context, prop domain.ActionProposal) (domain.ActionResult, error) {
	out := p.outcome
	if out == domain.OutcomeNotStarted {
		out = domain.OutcomeVerified
	}
	return domain.ActionResult{ActionID: prop.ActionID, Epoch: prop.Epoch, Outcome: out}, nil
}

type w1bSeqPlanner struct {
	calls int
}

func (p *w1bSeqPlanner) Name() string { return "w1b_seq_planner" }

func (p *w1bSeqPlanner) Plan(_ context.Context, _ PlanRequest) (PlanDecision, error) {
	p.calls++
	return PlanDecision{
		Summary: fmt.Sprintf("step %d", p.calls),
		Action: &domain.Action{
			Kind:        domain.ActionClick,
			TargetPoint: domain.Point{X: float64(10 + (p.calls*19)%300), Y: float64(10 + (p.calls*23)%200)},
			BaseRisk:    domain.RiskL1LowImpact,
		},
	}, nil
}

func TestDynamicStepExtensionOnVerifiedProgress(t *testing.T) {
	// (a) Steady verified progress extends past MaxSteps=4 up to hard cap 4+10=14.
	eng, err := NewEngine(Config{
		SessionID:            "s-ext-ok",
		ShareMode:            domain.ShareFollowActive,
		MaxSteps:             4,
		UnchangedScreenLimit: 3,
		Observer:             &w1bFrameObserver{same: false},
		Proposer:             &w1bProposer{outcome: domain.OutcomeVerified},
		Planner:              &w1bSeqPlanner{},
		InterStepSettleDelay: -1,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res, err := eng.Run(context.Background(), "task-ext", "do many steps", 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Status != RunPausedMaxSteps || res.StepsRun != 14 {
		t.Fatalf("expected extended hard cap StepsRun=14 with RunPausedMaxSteps, got status=%s steps=%d detail=%q", res.Status, res.StepsRun, res.Detail)
	}
	if !strings.Contains(res.Detail, "(14)") {
		t.Fatalf("RunPausedMaxSteps detail must report actual stepCeiling (14), got %q", res.Detail)
	}

	// (b) Unchanged screen does NOT extend past MaxSteps.
	engSame, err := NewEngine(Config{
		SessionID:            "s-ext-same",
		ShareMode:            domain.ShareFollowActive,
		MaxSteps:             2,
		UnchangedScreenLimit: 5,
		Observer:             &w1bFrameObserver{same: true},
		Proposer:             &w1bProposer{outcome: domain.OutcomeVerified},
		Planner:              &w1bSeqPlanner{},
		InterStepSettleDelay: -1,
	})
	if err != nil {
		t.Fatalf("NewEngine unchanged: %v", err)
	}
	resSame, err := engSame.Run(context.Background(), "task-same", "stalled task", 1)
	if err != nil {
		t.Fatalf("Run unchanged: %v", err)
	}
	if resSame.Status != RunPausedMaxSteps || resSame.StepsRun != 2 || !strings.Contains(resSame.Detail, "(2)") {
		t.Fatalf("unchanged screen must NOT extend past 2, got status=%s steps=%d detail=%q", resSame.Status, resSame.StepsRun, resSame.Detail)
	}

	// (c) Oscillating A-B-A-B actions do NOT extend past MaxSteps=4.
	oscPlanner := &w1bOscPlanner{}
	engOsc, err := NewEngine(Config{
		SessionID:            "s-ext-osc",
		ShareMode:            domain.ShareFollowActive,
		MaxSteps:             4,
		UnchangedScreenLimit: 5,
		Observer:             &w1bFrameObserver{same: false},
		Proposer:             &w1bProposer{outcome: domain.OutcomeVerified},
		Planner:              oscPlanner,
		InterStepSettleDelay: -1,
	})
	if err != nil {
		t.Fatalf("NewEngine osc: %v", err)
	}
	resOsc, err := engOsc.Run(context.Background(), "task-osc", "oscillating", 1)
	if err != nil {
		t.Fatalf("Run osc: %v", err)
	}
	if resOsc.Status != RunPausedMaxSteps || resOsc.StepsRun != 4 {
		t.Fatalf("oscillating steps must NOT extend past 4, got status=%s steps=%d detail=%q", resOsc.Status, resOsc.StepsRun, resOsc.Detail)
	}

	// (d) Unconfirmed L3/irreversible step does NOT extend past MaxSteps=2.
	engL3, err := NewEngine(Config{
		SessionID:            "s-ext-l3",
		ShareMode:            domain.ShareFollowActive,
		MaxSteps:             2,
		UnchangedScreenLimit: 5,
		Observer:             &w1bFrameObserver{same: false},
		Proposer:             &w1bL3UnconfirmedProposer{},
		Planner:              &w1bL3Planner{},
		InterStepSettleDelay: -1,
	})
	if err != nil {
		t.Fatalf("NewEngine l3: %v", err)
	}
	resL3, err := engL3.Run(context.Background(), "task-l3", "l3 unconfirmed", 1)
	if err != nil {
		t.Fatalf("Run l3: %v", err)
	}
	if resL3.Status != RunPausedMaxSteps || resL3.StepsRun != 2 {
		t.Fatalf("L3 unconfirmed step must NOT extend past 2, got status=%s steps=%d detail=%q", resL3.Status, resL3.StepsRun, resL3.Detail)
	}
}

type w1bOscPlanner struct{ n int }

func (p *w1bOscPlanner) Name() string { return "w1b_osc" }
func (p *w1bOscPlanner) Plan(_ context.Context, _ PlanRequest) (PlanDecision, error) {
	p.n++
	pt := domain.Point{X: 50, Y: 50}
	if p.n%2 == 0 {
		pt = domain.Point{X: 250, Y: 200}
	}
	return PlanDecision{Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: pt, BaseRisk: domain.RiskL1LowImpact}}, nil
}

type w1bL3Planner struct{ n int }

func (p *w1bL3Planner) Name() string { return "w1b_l3" }
func (p *w1bL3Planner) Plan(_ context.Context, _ PlanRequest) (PlanDecision, error) {
	p.n++
	return PlanDecision{
		Action: &domain.Action{
			Kind:         domain.ActionClick,
			TargetPoint:  domain.Point{X: float64(40 * p.n), Y: 80},
			BaseRisk:     domain.RiskL3HighRisk,
			Irreversible: true,
		},
	}, nil
}

type w1bL3UnconfirmedProposer struct{}

func (p *w1bL3UnconfirmedProposer) Propose(_ context.Context, prop domain.ActionProposal) (domain.ActionResult, error) {
	return domain.ActionResult{
		ActionID:            prop.ActionID,
		Epoch:               prop.Epoch,
		Outcome:             domain.OutcomeVerified,
		ProgressUnconfirmed: true,
	}, nil
}

type w1bScrollPlanner struct{ n int }

func (p *w1bScrollPlanner) Name() string { return "w1b_scroll_planner" }
func (p *w1bScrollPlanner) Plan(_ context.Context, _ PlanRequest) (PlanDecision, error) {
	p.n++
	return PlanDecision{
		Summary: fmt.Sprintf("scroll %d", p.n),
		Action: &domain.Action{
			Kind:     domain.ActionScroll,
			DeltaY:   -240,
			BaseRisk: domain.RiskL1LowImpact,
		},
	}, nil
}

type w1bInspectAfterProgressPlanner struct{ n int }

func (p *w1bInspectAfterProgressPlanner) Name() string { return "w1b_inspect_after_progress" }
func (p *w1bInspectAfterProgressPlanner) Plan(_ context.Context, _ PlanRequest) (PlanDecision, error) {
	p.n++
	if p.n == 2 {
		return PlanDecision{
			Summary:    "zoom inspect",
			InspectROI: &domain.Rect{X: 10, Y: 10, Width: 80, Height: 60},
		}, nil
	}
	return PlanDecision{
		Summary: fmt.Sprintf("click %d", p.n),
		Action: &domain.Action{
			Kind:        domain.ActionClick,
			TargetPoint: domain.Point{X: float64(10 + (p.n*19)%300), Y: float64(10 + (p.n*23)%200)},
			BaseRisk:    domain.RiskL1LowImpact,
		},
	}, nil
}

func TestDynamicStepExtensionSubmittedPostVerifierExAndSoftUnchanged(t *testing.T) {
	// (a) Real OutcomeSubmitted + PostVerifierEx(OK) with genuine frame/digest changes MUST extend MaxSteps=4 -> 14.
	eng, err := NewEngine(Config{
		SessionID:            "s-ext-submitted-ok",
		ShareMode:            domain.ShareFollowActive,
		MaxSteps:             4,
		UnchangedScreenLimit: 3,
		Observer:             &w1bFrameObserver{same: false},
		Proposer:             &w1bProposer{outcome: domain.OutcomeSubmitted},
		Planner:              &w1bSeqPlanner{},
		PostVerifierEx: func(_ context.Context, before, after domain.ObservationSnapshot, _ domain.Action) PostVerifyResult {
			return PostVerifyResult{OK: true, Detail: "verified frame change", LatestSnapshot: &after}
		},
		InterStepSettleDelay: -1,
	})
	if err != nil {
		t.Fatalf("NewEngine submitted ok: %v", err)
	}
	res, err := eng.Run(context.Background(), "task-ext-submitted", "submitted progress", 1)
	if err != nil {
		t.Fatalf("Run submitted ok: %v", err)
	}
	if res.Status != RunPausedMaxSteps || res.StepsRun != 14 {
		t.Fatalf("OutcomeSubmitted + PostVerifierEx(OK) must extend MaxSteps=4 to 14, got status=%s steps=%d detail=%q", res.Status, res.StepsRun, res.Detail)
	}

	// (b) Non-click SoftUnchanged (ActionScroll) must NOT mark Verified=true or extend stepCeiling,
	// and must trip RunPausedUnchangedScreen after consecutive soft-unchanged scrolls.
	engScroll, err := NewEngine(Config{
		SessionID:            "s-ext-scroll-soft",
		ShareMode:            domain.ShareFollowActive,
		MaxSteps:             4,
		UnchangedScreenLimit: 2,
		Observer:             &w1bFrameObserver{same: false},
		Proposer:             &w1bProposer{outcome: domain.OutcomeSubmitted},
		Planner:              &w1bScrollPlanner{},
		PostVerifierEx: func(_ context.Context, _, after domain.ObservationSnapshot, _ domain.Action) PostVerifyResult {
			return PostVerifyResult{OK: true, SoftUnchanged: true, Detail: "no directional shift", LatestSnapshot: &after}
		},
		InterStepSettleDelay: -1,
	})
	if err != nil {
		t.Fatalf("NewEngine scroll soft: %v", err)
	}
	resScroll, err := engScroll.Run(context.Background(), "task-scroll-soft", "scroll stall", 1)
	if err != nil {
		t.Fatalf("Run scroll soft: %v", err)
	}
	if resScroll.Status != RunPausedUnchangedScreen || resScroll.StepsRun != 2 {
		t.Fatalf("soft-unchanged scroll must pause unchanged at 2 steps, got status=%s steps=%d detail=%q", resScroll.Status, resScroll.StepsRun, resScroll.Detail)
	}
	for _, entry := range resScroll.Transcript {
		if entry.Verified {
			t.Fatalf("soft-unchanged scroll step %d must NOT be marked Verified=true: %+v", entry.Seq, entry)
		}
		if entry.Outcome == outcomeSubmittedNoVisualDelta {
			t.Fatalf("soft-unchanged scroll step %d must NOT emit click-only %q: %+v", entry.Seq, outcomeSubmittedNoVisualDelta, entry)
		}
		if entry.Outcome != outcomeSubmittedSoftUnchanged {
			t.Fatalf("soft-unchanged scroll step %d outcome = %q, want %q", entry.Seq, entry.Outcome, outcomeSubmittedSoftUnchanged)
		}
	}
	if err := resScroll.Checkpoint.ValidateForResume(); err != nil {
		t.Fatalf("soft-unchanged scroll checkpoint must pass ValidateForResume, got %v", err)
	}
	badSoftVerified := resScroll.Checkpoint
	badSoftVerified.Transcript = []StepTranscript{{Seq: 1, ActionID: "s1", ActionKind: "scroll", Outcome: outcomeSubmittedSoftUnchanged, Verified: true}}
	if !errors.Is(badSoftVerified.ValidateForResume(), ErrCheckpointAmbiguousPending) {
		t.Fatal("submitted_soft_unchanged with Verified=true MUST fail closed")
	}
	badSoftClick := resScroll.Checkpoint
	badSoftClick.Transcript = []StepTranscript{{Seq: 1, ActionID: "s1", ActionKind: "click", Outcome: outcomeSubmittedSoftUnchanged, Verified: false}}
	if !errors.Is(badSoftClick.ValidateForResume(), ErrCheckpointAmbiguousPending) {
		t.Fatal("submitted_soft_unchanged with non-scroll ActionKind MUST fail closed")
	}
	badSoftZeroCount := resScroll.Checkpoint
	badSoftZeroCount.ConsecutiveUnchanged = 0
	if !errors.Is(badSoftZeroCount.ValidateForResume(), ErrCheckpointAmbiguousPending) {
		t.Fatal("submitted_soft_unchanged tail with ConsecutiveUnchanged=0 MUST fail closed")
	}

	// (c) Read-only inspect step on step 2 (final base step) MUST clear lastStepWasVerifiedProgress
	// so it cannot inherit step 1's progress and extend MaxSteps=2.
	engInsp, err := NewEngine(Config{
		SessionID:            "s-ext-inspect-stale",
		ShareMode:            domain.ShareFollowActive,
		MaxSteps:             2,
		UnchangedScreenLimit: 3,
		Observer:             &w1bFrameObserver{same: false},
		Proposer:             &w1bProposer{outcome: domain.OutcomeSubmitted},
		Planner:              &w1bInspectAfterProgressPlanner{},
		PostVerifierEx: func(_ context.Context, _, after domain.ObservationSnapshot, _ domain.Action) PostVerifyResult {
			return PostVerifyResult{OK: true, Detail: "verified frame change", LatestSnapshot: &after}
		},
		InterStepSettleDelay: -1,
	})
	if err != nil {
		t.Fatalf("NewEngine inspect stale: %v", err)
	}
	resInsp, err := engInsp.Run(context.Background(), "task-inspect-stale", "inspect after progress", 1)
	if err != nil {
		t.Fatalf("Run inspect stale: %v", err)
	}
	if resInsp.Status != RunPausedMaxSteps || resInsp.StepsRun != 2 {
		t.Fatalf("inspect turn must clear stale progress and NOT extend MaxSteps=2, got status=%s steps=%d detail=%q", resInsp.Status, resInsp.StepsRun, resInsp.Detail)
	}
}

type w1bScrollThenClickBatchPlanner struct {
	calls int
}

func (p *w1bScrollThenClickBatchPlanner) Name() string { return "w1b_scroll_then_click_batch" }

func (p *w1bScrollThenClickBatchPlanner) Plan(_ context.Context, _ PlanRequest) (PlanDecision, error) {
	p.calls++
	if p.calls == 1 {
		actions := []domain.Action{
			{
				Kind:        domain.ActionScroll,
				TargetPoint: domain.Point{X: 300, Y: 300},
				DeltaY:      -360,
				BaseRisk:    domain.RiskL1LowImpact,
			},
			{
				Kind:        domain.ActionClick,
				TargetPoint: domain.Point{X: 220, Y: 180},
				BaseRisk:    domain.RiskL1LowImpact,
			},
		}
		first := actions[0]
		return PlanDecision{
			Action:  &first,
			Actions: actions,
			Summary: "scroll then click",
		}, nil
	}
	return PlanDecision{Done: true, Summary: "done"}, nil
}

func TestScrollSoftUnchangedBreaksMicroBatchBeforeSubsequentClick(t *testing.T) {
	var dispatched []domain.ActionKind
	proposer := &w1bProposer{outcome: domain.OutcomeSubmitted}
	eng, err := NewEngine(Config{
		SessionID:            "s-batch-scroll-break",
		ShareMode:            domain.ShareFollowActive,
		MaxSteps:             4,
		UnchangedScreenLimit: 3,
		Observer:             &w1bFrameObserver{same: false},
		Proposer:             &recordingProposer{inner: proposer, onPropose: func(a domain.Action) { dispatched = append(dispatched, a.Kind) }},
		Planner:              &w1bScrollThenClickBatchPlanner{},
		PostVerifierEx: func(_ context.Context, _, after domain.ObservationSnapshot, act domain.Action) PostVerifyResult {
			if act.Kind == domain.ActionScroll {
				return PostVerifyResult{OK: true, SoftUnchanged: true, Detail: "no directional shift", LatestSnapshot: &after}
			}
			return PostVerifyResult{OK: true, Detail: "ok", LatestSnapshot: &after}
		},
		InterStepSettleDelay: -1,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res, err := eng.Run(context.Background(), "task-scroll-batch", "scroll then click", 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Status != RunCompleted {
		t.Fatalf("expected RunCompleted after re-plan, got %s (%s)", res.Status, res.Detail)
	}
	if len(dispatched) != 1 || dispatched[0] != domain.ActionScroll {
		t.Fatalf("scroll SoftUnchanged MUST break micro-batch before click, dispatched=%v", dispatched)
	}
}

type recordingProposer struct {
	inner     ports.ActionProposer
	onPropose func(domain.Action)
}

func (r *recordingProposer) Propose(ctx context.Context, prop domain.ActionProposal) (domain.ActionResult, error) {
	if r.onPropose != nil {
		r.onPropose(prop.Action)
	}
	return r.inner.Propose(ctx, prop)
}
