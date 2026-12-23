package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/classic"
	"github.com/web-casa/divemakeup/internal/ipc"
)

func TestV0715RealtimeModelRemapForHTTPPlanner(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	store, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// User accidentally enters WebSocket-only "gemini-4-live" into L3 HTTP Planner on Google's OpenAI-compat endpoint.
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderGemini
	cfg.Planner.Enabled = true
	cfg.Planner.Protocol = config.CustomProtocolOpenAI
	cfg.Planner.BaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"
	cfg.Planner.Model = "gemini-4-live"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	sec := config.NewMemorySecretStore()
	_ = sec.Set(config.SecretKeyGeminiAPIKey, []byte("AIzaSyTestKey123456"))

	res, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath: cfgPath,
		Secrets:    sec,
	})
	if err != nil {
		t.Fatalf("resolveClassicPlannerSettings: %v", err)
	}
	defer config.ZeroBytes(res.APIKey)

	if res.Model != "gemini-3.5-flash-lite" || res.RemappedFromModel != "gemini-4-live" {
		t.Fatalf("expected gemini-4-live -> gemini-3.5-flash-lite remap, got model=%q from=%q", res.Model, res.RemappedFromModel)
	}

	// Also verify OpenAI & Qwen WebSocket-only model remapping on official HTTP planner endpoints.
	if m, from := remapRealtimeOnlyHTTPPlannerModel("https://api.openai.com/v1/chat/completions", "gpt-realtime-2.1"); m != "gpt-4o" || from != "gpt-realtime-2.1" {
		t.Fatalf("unexpected OpenAI realtime remap: m=%q from=%q", m, from)
	}
	if m, from := remapRealtimeOnlyHTTPPlannerModel("https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions", "qwen3.8-omni-flash-realtime"); m != "qwen3.5-plus" || from != "qwen3.8-omni-flash-realtime" {
		t.Fatalf("unexpected Qwen realtime remap: m=%q from=%q", m, from)
	}
	// Normal HTTP models remain untouched.
	if m, from := remapRealtimeOnlyHTTPPlannerModel("https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", "gemini-3.8-flash"); m != "gemini-3.8-flash" || from != "" {
		t.Fatalf("unexpected remap of valid HTTP model: m=%q from=%q", m, from)
	}
}

func TestV0715IPCActionProposerReconcilesMissingLocalAppAndRecovers(t *testing.T) {
	sockDir, err := os.MkdirTemp("", "dv-rt715-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "b.sock")
	rtSecret := []byte("0123456789abcdef0123456789abcdef")

	auth := ipc.NewAuthenticator(30 * time.Second)
	if err := auth.RegisterPrincipalWithSecret("rt-v0715", domain.RoleRuntime, ipc.PeerIdentity{
		PID:        4242,
		BinaryPath: "/bin/dive-runtime",
	}, rtSecret); err != nil {
		t.Fatalf("RegisterPrincipalWithSecret: %v", err)
	}

	var mu sync.Mutex
	var executed []domain.Action
	actionOutcomes := make(map[string]ipc.ActionResultResponse)

	srv, err := ipc.NewServer(ipc.ServerConfig{
		SocketPath:    sockPath,
		Authenticator: auth,
		PeerInspector: func(net.Conn) (ipc.PeerIdentity, error) {
			return ipc.PeerIdentity{PID: 4242, BinaryPath: "/bin/dive-runtime"}, nil
		},
		Handler: func(_ context.Context, _ ipc.VerifiedPrincipal, msgType string, payload []byte) (any, error) {
			switch msgType {
			case ipc.MsgActionProposal:
				var req ipc.ProposalRequest
				if err := json.Unmarshal(payload, &req); err != nil {
					return nil, err
				}
				mu.Lock()
				executed = append(executed, req.Proposal.Action)
				if req.Proposal.Action.Kind == domain.ActionOpenApp {
					reason := `darwin open_app failed for "` + req.Proposal.Action.Text + `" [open_app_not_found]: exit status 1`
					actionOutcomes[req.Proposal.ActionID] = ipc.ActionResultResponse{
						ActionID: req.Proposal.ActionID,
						State:    "finished",
						Outcome:  domain.OutcomeFailed,
						Reason:   reason,
						Epoch:    req.Proposal.Epoch,
					}
					mu.Unlock()
					return nil, errors.New(reason)
				}
				res := domain.ActionResult{
					ActionID: req.Proposal.ActionID,
					Epoch:    req.Proposal.Epoch,
					Outcome:  domain.OutcomeSubmitted,
				}
				actionOutcomes[req.Proposal.ActionID] = ipc.ActionResultResponse{
					ActionID: req.Proposal.ActionID,
					State:    "finished",
					Outcome:  domain.OutcomeSubmitted,
					Epoch:    req.Proposal.Epoch,
				}
				mu.Unlock()
				return ipc.ProposalResponse{Result: res}, nil

			case ipc.MsgActionResult:
				var req ipc.ActionResultRequest
				if err := json.Unmarshal(payload, &req); err != nil {
					return nil, err
				}
				mu.Lock()
				ar, ok := actionOutcomes[req.ActionID]
				mu.Unlock()
				if !ok {
					return ipc.ActionResultResponse{ActionID: req.ActionID, State: "unknown", Epoch: 1}, nil
				}
				return ar, nil
			default:
				return nil, ipc.ErrForbiddenRole
			}
		},
	})
	if err != nil {
		t.Fatalf("ipc.NewServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rtClient, err := ipc.Dial(ctx, sockPath, "rt-v0715", rtSecret)
	if err != nil {
		t.Fatalf("ipc.Dial: %v", err)
	}
	defer func() { _ = rtClient.Close() }()

	proposer := &ipcActionProposer{client: rtClient}
	plannerCalls := 0
	eng, err := classic.NewEngine(classic.Config{
		SessionID:     "sess-ipc-v0715",
		PrincipalID:   "rt-v0715",
		PrincipalRole: domain.RoleRuntime,
		ShareMode:     domain.ShareFollowActive,
		Observer: &stubCLIObserver{
			win: domain.WindowIdentity{
				WindowID:  "win-1",
				PID:       101,
				AppID:     "Finder",
				Title:     "Finder",
				Bounds:    domain.Rect{X: 0, Y: 0, Width: 1280, Height: 800},
				Integrity: domain.IntegrityMedium,
			},
		},
		Proposer: proposer,
		Planner: classicPlannerFunc(func(_ context.Context, _ classic.PlanRequest) (classic.PlanDecision, error) {
			plannerCalls++
			if plannerCalls == 1 {
				return classic.PlanDecision{
					Summary: "Open ProtonMail in browser",
					Action: &domain.Action{
						Kind:     domain.ActionOpenURL,
						Text:     "https://mail.proton.me",
						Summary:  "Open ProtonMail",
						BaseRisk: domain.RiskL1LowImpact,
					},
				}, nil
			}
			return classic.PlanDecision{Done: true, Summary: "Opened ProtonMail"}, nil
		}),
		PostVerifier: func(context.Context, domain.ObservationSnapshot, domain.ObservationSnapshot, domain.Action) (bool, string) {
			return true, "ok"
		},
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	res, err := eng.Run(ctx, "task-ipc-1", "open ProtonMail", 1)
	if err != nil || res.Status != classic.RunCompleted {
		t.Fatalf("expected full IPC recovery from missing local app to planner open_url, got res=%+v err=%v", res, err)
	}
	mu.Lock()
	gotExec := append([]domain.Action(nil), executed...)
	mu.Unlock()
	if len(gotExec) != 2 ||
		gotExec[0].Kind != domain.ActionOpenApp ||
		gotExec[1].Kind != domain.ActionOpenURL || gotExec[1].Text != "https://mail.proton.me" {
		t.Fatalf("unexpected executed actions across IPC server: %+v", gotExec)
	}
}

type classicPlannerFunc func(context.Context, classic.PlanRequest) (classic.PlanDecision, error)

func (f classicPlannerFunc) Name() string { return "func" }
func (f classicPlannerFunc) Plan(ctx context.Context, req classic.PlanRequest) (classic.PlanDecision, error) {
	return f(ctx, req)
}
