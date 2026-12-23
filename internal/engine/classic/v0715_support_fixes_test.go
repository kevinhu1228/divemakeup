package classic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV0715PureWebStemsResolveOpenURLDirectly(t *testing.T) {
	cases := []struct {
		goal    string
		goos    string
		wantURL string
		wantApp string
	}{
		{"open Gmail", "darwin", "https://mail.google.com", ""},
		{"Open G mail!", "darwin", "https://mail.google.com", ""},
		{"打开谷歌邮箱", "darwin", "https://mail.google.com", ""},
		{"open YouTube", "darwin", "https://www.youtube.com", ""},
		{"open You Tube", "windows", "https://www.youtube.com", ""},
		{"open GitHub", "linux", "https://github.com", ""},
		{"open Google", "darwin", "https://www.google.com", ""},
		{"打开B站", "darwin", "https://www.bilibili.com", ""},
		{"open Google Docs", "darwin", "https://docs.google.com", ""},
		{"open Hacker News", "darwin", "https://news.ycombinator.com", ""},
		{"open Gmail in Safari", "darwin", "https://mail.google.com", "Safari"},
		{"用 Safari 打开 Gmail", "darwin", "https://mail.google.com", "Safari"},
		{"open Notion website", "darwin", "https://www.notion.so", ""},
	}
	for _, tc := range cases {
		act, _, ok := MatchDesktopMicroCommand(tc.goal, tc.goos)
		if !ok {
			t.Fatalf("MatchDesktopMicroCommand(%q, %q) did not match", tc.goal, tc.goos)
		}
		if act.Kind != domain.ActionOpenURL || act.Text != tc.wantURL || act.App != tc.wantApp {
			t.Fatalf("MatchDesktopMicroCommand(%q, %q) = %+v, want open_url %q app=%q", tc.goal, tc.goos, act, tc.wantURL, tc.wantApp)
		}
	}
}

type memStepPersistence struct {
	pending   []PendingStepIntent
	finalized map[string]domain.Outcome
}

func (m *memStepPersistence) RecordPendingStep(_ context.Context, intent PendingStepIntent) error {
	m.pending = append(m.pending, intent)
	return nil
}

func (m *memStepPersistence) FinalizeStep(_ context.Context, _, actionID string, outcome domain.Outcome, _ bool, _ float64) error {
	if m.finalized == nil {
		m.finalized = make(map[string]domain.Outcome)
	}
	m.finalized[actionID] = outcome
	return nil
}

func TestV0715HybridAndMissingLocalAppFallback(t *testing.T) {
	// 1. Hybrid app ("open Notion"): when local desktop app is NOT installed, automatically
	// recovers via https://www.notion.so with ZERO LLM calls and valid resumable checkpoint.
	llmCalls := 0
	plannerFailIfCalled := funcPlanner{fn: func(context.Context, PlanRequest) (PlanDecision, error) {
		llmCalls++
		return PlanDecision{}, errors.New("LLM must not be called for known hybrid web app fallback")
	}}
	stepsHybrid := &memStepPersistence{}
	propHybrid := &v078Proposer{
		onCall: func(_ int, p domain.ActionProposal) (domain.ActionResult, error) {
			if p.Action.Kind == domain.ActionOpenApp {
				err := errors.New(`darwin open_app failed for "Notion" [open_app_not_found]: exit status 1`)
				return domain.ActionResult{
					ActionID: p.ActionID,
					Epoch:    p.Epoch,
					Outcome:  domain.OutcomeFailed,
					Reason:   err.Error(),
				}, err
			}
			return domain.ActionResult{
				ActionID: p.ActionID,
				Epoch:    p.Epoch,
				Outcome:  domain.OutcomeVerified,
			}, nil
		},
	}
	engHybrid, err := NewEngine(Config{
		SessionID: "sess-v0715-hybrid",
		ShareMode: domain.ShareFollowActive,
		Observer:  &v078Obs{frames: [][]byte{{1}, {2}}},
		Proposer:  propHybrid,
		Planner:   plannerFailIfCalled,
		Steps:     stepsHybrid,
	})
	if err != nil {
		t.Fatalf("NewEngine hybrid: %v", err)
	}
	resH, err := engHybrid.Run(context.Background(), "t-hybrid", "open Notion", 1)
	if err != nil || resH.Status != RunCompleted || llmCalls != 0 {
		t.Fatalf("expected 0-LLM hybrid web fallback completion, got res=%+v llmCalls=%d err=%v", resH, llmCalls, err)
	}
	if len(propHybrid.actions) != 2 ||
		propHybrid.actions[0].Kind != domain.ActionOpenApp || propHybrid.actions[0].Text != "Notion" ||
		propHybrid.actions[1].Kind != domain.ActionOpenURL || propHybrid.actions[1].Text != "https://www.notion.so" {
		t.Fatalf("unexpected hybrid fallback actions: %+v", propHybrid.actions)
	}
	if stepsHybrid.finalized["t-hybrid-s001"] != domain.OutcomeFailed || stepsHybrid.finalized["t-hybrid-s002"] != domain.OutcomeVerified {
		t.Fatalf("unexpected step persistence states: %+v", stepsHybrid.finalized)
	}
	if vErr := resH.Checkpoint.ValidateForResume(); vErr != nil {
		t.Fatalf("expected valid checkpoint after hybrid recovery, got %v", vErr)
	}

	// 2. Arbitrary uninstalled app name ("open ProtonMail"): falls back seamlessly to Classic LLM Planner
	// with clear advisoryHint and full MaxSteps budget.
	var sawAdvisory string
	plannerStep := 0
	plannerRecover := funcPlanner{fn: func(_ context.Context, req PlanRequest) (PlanDecision, error) {
		plannerStep++
		if plannerStep == 1 {
			sawAdvisory = req.AdvisoryHint
			return PlanDecision{
				Summary: "Open ProtonMail web app",
				Action: &domain.Action{
					Kind:     domain.ActionOpenURL,
					Text:     "https://mail.proton.me",
					Summary:  "Open ProtonMail",
					BaseRisk: domain.RiskL1LowImpact,
				},
			}, nil
		}
		return PlanDecision{Done: true, Summary: "Opened ProtonMail"}, nil
	}}
	stepsUnk := &memStepPersistence{}
	propUnk := &v078Proposer{
		onCall: func(_ int, p domain.ActionProposal) (domain.ActionResult, error) {
			if p.Action.Kind == domain.ActionOpenApp {
				err := errors.New(`darwin open_app failed for "ProtonMail" [open_app_not_found]: exit status 1`)
				return domain.ActionResult{
					ActionID: p.ActionID,
					Epoch:    p.Epoch,
					Outcome:  domain.OutcomeFailed,
					Reason:   err.Error(),
				}, err
			}
			return domain.ActionResult{
				ActionID: p.ActionID,
				Epoch:    p.Epoch,
				Outcome:  domain.OutcomeVerified,
			}, nil
		},
	}
	engUnk, err := NewEngine(Config{
		SessionID: "sess-v0715-unk",
		ShareMode: domain.ShareFollowActive,
		MaxSteps:  2, // Without stepCeiling (+1 for 0-side-effect fast-path probe), MaxSteps=2 would hit RunPausedMaxSteps before Done=true!
		Observer:  &v078Obs{frames: [][]byte{{1}, {2}, {3}}},
		Proposer:  propUnk,
		Planner:   plannerRecover,
		Steps:     stepsUnk,
	})
	if err != nil {
		t.Fatalf("NewEngine unk: %v", err)
	}
	resU, err := engUnk.Run(context.Background(), "t-unk", "open ProtonMail", 1)
	if err != nil || resU.Status != RunCompleted {
		t.Fatalf("expected planner fallback completion for missing local app, got res=%+v err=%v", resU, err)
	}
	if !strings.Contains(sawAdvisory, `"ProtonMail"`) || !strings.Contains(sawAdvisory, "open_url") {
		t.Fatalf("expected missing-app advisory hint for planner, got %q", sawAdvisory)
	}
	if stepsUnk.finalized["t-unk-s001"] != domain.OutcomeFailed || stepsUnk.finalized["t-unk-s002"] != domain.OutcomeVerified {
		t.Fatalf("unexpected step persistence states: %+v", stepsUnk.finalized)
	}
}

func TestV0715ClassicPlannerProviderLabelsNeverMislabelOrLeakHost(t *testing.T) {
	cases := []struct {
		endpoint string
		proto    config.CustomProtocol
		want     string
	}{
		{"https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", config.CustomProtocolOpenAI, "gemini"},
		{"https://api.deepseek.com/v1/chat/completions", config.CustomProtocolOpenAI, "deepseek"},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions", config.CustomProtocolOpenAI, "qwen"},
		{"https://openrouter.ai/api/v1/chat/completions", config.CustomProtocolOpenAI, "openrouter"},
		{"https://opencode.ai/inference/go/v1/chat/completions", config.CustomProtocolOpenAI, "opencode_go"},
		{"https://ark.cn-beijing.volces.com/api/v3/chat/completions", config.CustomProtocolOpenAI, "volcengine_ark"},
		{"https://api.openai.com/v1/chat/completions", config.CustomProtocolOpenAI, "openai"},
		{"https://api.openai.com/v1/responses", config.CustomProtocolOpenAIResponses, "openai_responses"},
		{"https://api.anthropic.com/v1/messages", config.CustomProtocolAnthropic, "anthropic"},
		{"http://127.0.0.1:11434/v1/chat/completions", config.CustomProtocolOpenAI, "local"},
		{"https://secret-gateway.corp-internal.example/v1/chat/completions", config.CustomProtocolOpenAI, "openai_compat"},
	}
	for _, tc := range cases {
		got := classicPlannerProviderLabel(tc.endpoint, tc.proto)
		if got != tc.want {
			t.Fatalf("classicPlannerProviderLabel(%q, %q) = %q, want %q", tc.endpoint, tc.proto, got, tc.want)
		}
		if strings.Contains(got, "corp-internal") || strings.Contains(got, "secret-gateway") {
			t.Fatalf("custom hostname leaked into provider label: %q", got)
		}
	}

	// End-to-end loopback HTTP 404 reports "classic local: HTTP 404" instead of "classic openai: HTTP 404".
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"model not found"}}`))
	}))
	defer srv.Close()

	p, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint: srv.URL + "/v1/chat/completions",
		Model:    "missing-model",
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatPlanner: %v", err)
	}
	defer p.Close()

	_, pErr := p.Plan(context.Background(), PlanRequest{TaskID: "t-404", Prompt: "test", StepSeq: 1})
	if pErr == nil || pErr.Error() != "classic local: HTTP 404" {
		t.Fatalf("expected 'classic local: HTTP 404', got %v", pErr)
	}
}
