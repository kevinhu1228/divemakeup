package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/privacy"
	"github.com/web-casa/divemakeup/internal/uiclient"
)

func TestV0715SensitivePauseSubReasonsAndDiagnosticsZeroPII(t *testing.T) {
	pol := privacy.DefaultPolicy()

	cases := []struct {
		name     string
		win      domain.WindowIdentity
		wantCode string
		wantEN   string
	}{
		{
			name:     "secure_input_active",
			win:      domain.WindowIdentity{WindowID: "1", AppID: "Finder", Title: "SECRET-DOC-NAME", IsSecureInput: true},
			wantCode: "secure_input_active",
			wantEN:   "Secure Input",
		},
		{
			name:     "terminal_protected",
			win:      domain.WindowIdentity{WindowID: "2", AppID: "iTerm2", Title: "ssh root@secret-host"},
			wantCode: "terminal_protected",
			wantEN:   "Protect Terminals",
		},
		{
			name:     "browser_auth_or_payment_matched",
			win:      domain.WindowIdentity{WindowID: "3", AppID: "Safari", Title: "Sign in - Google Accounts (alice@secret.example)"},
			wantCode: "browser_auth_or_payment_matched",
			wantEN:   "sign-in",
		},
		{
			name:     "password_manager_matched",
			win:      domain.WindowIdentity{WindowID: "4", AppID: "1Password", Title: "Private Vault"},
			wantCode: "password_manager_matched",
			wantEN:   "password manager",
		},
	}

	for _, tc := range cases {
		cls := pol.ClassifyBlockingWindows(tc.win, nil)
		if !cls.Matched || cls.ReasonCode != tc.wantCode {
			t.Fatalf("%s: ClassifyBlockingWindows = %+v, want %q", tc.name, cls, tc.wantCode)
		}
		err := privacy.NewSensitiveBlockError(cls.Category, cls.ReasonCode)
		if !errors.Is(err, privacy.ErrCaptureBlockedSensitive) {
			t.Fatalf("%s: SensitiveBlockError must unwrap ErrCaptureBlockedSensitive", tc.name)
		}
		if got := privacy.SensitiveReasonCodeFromError(err); got != tc.wantCode {
			t.Fatalf("%s: SensitiveReasonCodeFromError = %q, want %q", tc.name, got, tc.wantCode)
		}

		iss := control.ClassifyError(err)
		if iss.Code != control.IssueSensitiveWindowPaused || iss.SubReason != tc.wantCode {
			t.Fatalf("%s: ClassifyError = %+v, want sub=%q", tc.name, iss, tc.wantCode)
		}
		if !strings.Contains(iss.Summary("en"), tc.wantEN) {
			t.Fatalf("%s: unexpected EN summary %q (want substring %q)", tc.name, iss.Summary("en"), tc.wantEN)
		}
		for _, lang := range []string{"zh", "zh-TW", "en", "ja", "de", "ko", "es", "fr"} {
			sum := iss.Summary(lang)
			if strings.TrimSpace(sum) == "" {
				t.Fatalf("%s: empty summary for locale %s", tc.name, lang)
			}
			for _, forbidden := range []string{"SECRET-DOC-NAME", "secret-host", "alice@secret.example", "Private Vault"} {
				if strings.Contains(sum, forbidden) {
					t.Fatalf("%s (%s): PII window title leaked into Issue summary: %q", tc.name, lang, sum)
				}
			}
		}
	}

	// Self-Check Row 3 warns on OS Secure Input across all 8 locales without leaking window title.
	for _, lang := range []Language{LangZH, LangZHTW, LangEN, LangJA, LangDE, LangKO, LangES, LangFR} {
		rep := RunSelfCheck5(context.Background(), SelfCheckDeps{
			Lang:           lang,
			ExecModeActive: true,
			ActiveWindowFn: func(context.Context) (domain.WindowIdentity, error) {
				return domain.WindowIdentity{
					WindowID:      "99",
					PID:           500,
					AppID:         "Finder",
					Title:         "TOP-SECRET-FILENAME",
					IsSecureInput: true,
					Integrity:     domain.IntegrityMedium,
				}, nil
			},
		})
		if len(rep.Rows) < 3 || rep.Rows[2].Status != SelfCheckWarn {
			t.Fatalf("lang=%s: expected SelfCheckWarn on IsSecureInput, got %+v", lang, rep.Rows)
		}
		if strings.Contains(rep.Rows[2].Detail, "TOP-SECRET-FILENAME") {
			t.Fatalf("lang=%s: raw title leaked into self-check row: %q", lang, rep.Rows[2].Detail)
		}
	}

	// SanitizedSupportReport accepts ONLY allowlisted non-PII safety pause codes.
	sup := BuildSanitizedSupportReport(config.DefaultConfig(), control.PermissionSnapshot{}, 1, nil, []string{"sensitive_window_paused"})
	sup.SetLastSafetyPauseReason("secure_input_active")
	if sup.LastSafetyPauseReason != "secure_input_active" || len(sup.RecentErrorCodes) != 1 {
		t.Fatalf("expected allowlisted LastSafetyPauseReason & RecentErrorCodes, got %+v", sup)
	}
	sup.SetLastSafetyPauseReason("Sign in - alice@secret.example")
	if sup.LastSafetyPauseReason != "" {
		t.Fatalf("free-text safety pause reason must be rejected fail-closed, got %q", sup.LastSafetyPauseReason)
	}
}

type interruptableMockProvider struct {
	*stubNonCustomProvider
	evCh chan realtime.Event
}

func (p *interruptableMockProvider) Events() <-chan realtime.Event { return p.evCh }

func TestV0715GeminiResponseInterruptedDoesNotTriggerFalseDisconnectBanner(t *testing.T) {
	evCh := make(chan realtime.Event, 8)
	prov := &interruptableMockProvider{
		stubNonCustomProvider: newStubNonCustomProvider("gemini"),
		evCh:                  evCh,
	}
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderGemini
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-gem-intr",
		Epoch:           1,
		PinnedDisplayID: "disp-main",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	epochs := domain.NewEpochController()
	state := control.NewStateMachine(epochs.Current())
	var errCount int
	var mu sync.Mutex
	eng, err := tutor.NewTutorEngine(tutor.Options{
		Policy:   pol,
		Provider: prov,
		Epochs:   epochs,
		State:    state,
		Callbacks: tutor.Callbacks{
			OnError: func(error) {
				mu.Lock()
				errCount++
				mu.Unlock()
			},
		},
	})
	if err != nil {
		t.Fatalf("NewTutorEngine: %v", err)
	}
	if err := eng.Start(context.Background()); err != nil {
		t.Fatalf("eng.Start: %v", err)
	}
	defer func() { _ = eng.Close() }()

	evCh <- realtime.Event{
		Kind:       realtime.EventError,
		SessionID:  "sess-gem-intr",
		Epoch:      epochs.Current(),
		TurnID:     "turn-1",
		ReasonCode: "response_interrupted",
		Err:        errors.New("gemini: server interrupted response"),
	}
	time.Sleep(40 * time.Millisecond)

	mu.Lock()
	gotErrs := errCount
	mu.Unlock()
	if gotErrs != 0 {
		t.Fatalf("expected 0 OnError calls for response_interrupted, got %d", gotErrs)
	}
}

func TestV0715FailedExecTaskPreservesSanitizedDetailInHonestNotice(t *testing.T) {
	stub := &stubExecTaskClient{}
	app, disp, _, _ := newV078SkydiveTestApp(t, stub)
	app.setExecMode(true, "")
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          config.DefaultConfig(),
		SessionID:       "s-fail-detail",
		Epoch:           app.Epochs.Current(),
		PinnedDisplayID: "disp-main",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	var notices []string
	var nMu sync.Mutex
	eng, err := tutor.NewTutorEngine(tutor.Options{
		Policy:   pol,
		Provider: newStubNonCustomProvider("mock"),
		Epochs:   app.Core.epochs,
		State:    app.Core.state,
		Overlay:  app.Core.overlays,
		Callbacks: tutor.Callbacks{
			OnHonestActionNotice: func(n string) {
				nMu.Lock()
				notices = append(notices, n)
				nMu.Unlock()
			},
		},
	})
	if err != nil {
		t.Fatalf("NewTutorEngine: %v", err)
	}
	app.Core.opMu.Lock()
	app.Core.activeEngine = eng
	app.Core.activePolicy = &pol
	app.Core.opMu.Unlock()

	app.Core.BeginPendingAction("job-404")
	app.execTaskMu.Lock()
	app.execTaskGen = 21
	app.execTaskJobID = "job-404"
	app.execTaskMu.Unlock()
	app.applyExecTaskStatusForGen(21, uiclient.ExecTaskStatus{
		JobID:  "job-404",
		State:  "failed",
		Detail: "classic gemini: HTTP 404",
	})
	flushUIDispatcher(disp, WindowRoleQuickInput)

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		nMu.Lock()
		n := len(notices)
		nMu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	nMu.Lock()
	got := append([]string(nil), notices...)
	nMu.Unlock()
	if len(got) == 0 || !strings.Contains(got[0], "classic gemini: HTTP 404") {
		t.Fatalf("expected sanitized failure detail preserved in honest notice, got %v", got)
	}
}
