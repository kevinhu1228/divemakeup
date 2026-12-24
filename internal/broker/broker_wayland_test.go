package broker

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
)

func waylandDesktopPseudoWin() domain.WindowIdentity {
	return domain.WindowIdentity{
		WindowID:             "wayland-desktop",
		AppID:                "wayland-compositor",
		PID:                  0,
		ProcessStartUnixNano: 0,
		Bounds:               domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
		Integrity:            domain.IntegrityMedium,
	}
}

func newWaylandTestBroker(t *testing.T, tier ApprovalTier, obsFn func() domain.ObservationSnapshot) (*SafetyBroker, *fakeExecutor, chan ApprovalPrompt) {
	t.Helper()
	b, exec, prompts := newDesktopTestBroker(t, tier, obsFn)
	b.SetAllowWaylandDesktopPseudoWindow(true)
	return b, exec, prompts
}

func TestBrokerWaylandDesktopDisabledByDefault(t *testing.T) {
	ctx := context.Background()
	b, exec, _ := newDesktopTestBroker(t, ApprovalTierFullAuto, func() domain.ObservationSnapshot {
		return desktopObs(1, 1, 1, waylandDesktopPseudoWin(), nil)
	})
	_, err := b.Propose(ctx, domain.ActionProposal{
		SessionID:       "s-desktop",
		Epoch:           b.CurrentEpoch(),
		PrincipalID:     "rt-1",
		PrincipalRole:   domain.RoleRuntime,
		ActionID:        "wl-default-deny",
		DisplayRevision: 1,
		TargetRevision:  1,
		Action:          domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 200, Y: 300}},
	})
	if !errors.Is(err, ErrTargetVerification) {
		t.Fatalf("expected ErrTargetVerification when wayland-desktop pseudo-window is disabled by default, got %v", err)
	}
	if !strings.Contains(err.Error(), "incomplete active window identity") {
		t.Fatalf("expected incomplete active window identity error, got %q", err.Error())
	}
	if len(exec.executed) != 0 {
		t.Fatalf("executor must not run when wayland-desktop is disabled, got %+v", exec.executed)
	}
}

func TestBrokerWaylandDesktopAllowsNormalActions(t *testing.T) {
	ctx := context.Background()
	b, exec, _ := newWaylandTestBroker(t, ApprovalTierRelaxedSafe, func() domain.ObservationSnapshot {
		return desktopObs(1, 1, 1, waylandDesktopPseudoWin(), nil)
	})

	actions := []domain.Action{
		{Kind: domain.ActionOpenApp, Text: "Firefox"},
		{Kind: domain.ActionOpenURL, Text: "https://example.com"},
		{Kind: domain.ActionMove, TargetPoint: domain.Point{X: 200, Y: 300}},
		{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 200, Y: 300}},
		{Kind: domain.ActionDoubleClick, TargetPoint: domain.Point{X: 210, Y: 310}},
		{Kind: domain.ActionRightClick, TargetPoint: domain.Point{X: 220, Y: 320}},
		{Kind: domain.ActionDrag, TargetPoint: domain.Point{X: 100, Y: 100}, EndPoint: domain.Point{X: 400, Y: 400}},
		{Kind: domain.ActionScroll, TargetPoint: domain.Point{X: 500, Y: 500}, DeltaY: -120},
		{Kind: domain.ActionText, Text: "hello wayland"},
		{Kind: domain.ActionPress, Keys: []string{"enter"}},
		{Kind: domain.ActionHotkey, Keys: []string{"ctrl", "c"}},
		{Kind: domain.ActionRelease},
	}

	for i, act := range actions {
		res, err := b.Propose(ctx, domain.ActionProposal{
			SessionID:       "s-desktop",
			Epoch:           b.CurrentEpoch(),
			PrincipalID:     "rt-1",
			PrincipalRole:   domain.RoleRuntime,
			ActionID:        "wl-allow-" + string(rune('a'+i)),
			DisplayRevision: 1,
			TargetRevision:  1,
			Action:          act,
		})
		if err != nil || (res.Outcome != domain.OutcomeSubmitted && res.Outcome != domain.OutcomeVerified) {
			t.Fatalf("wayland action %q expected submitted/verified, got outcome=%v err=%v reason=%q", act.Kind, res.Outcome, err, res.Reason)
		}
	}

	// ActionRelease executes via InputLedger, all other 11 execute via Executor.
	if len(exec.executed) != len(actions)-1 {
		t.Fatalf("expected %d executed actions, got %d", len(actions)-1, len(exec.executed))
	}
	for _, got := range exec.executed {
		if got.TargetPID != 0 {
			t.Fatalf("expected TargetPID=0 for wayland-desktop action %q, got %d", got.Kind, got.TargetPID)
		}
	}
}

func TestBrokerWaylandDesktopFailClosedGuards(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name    string
		win     domain.WindowIdentity
		mod     *domain.WindowIdentity
		lock    bool
		act     domain.Action
		wantErr error
		wantMsg string
	}{
		{
			name: "lockscreen",
			win: domain.WindowIdentity{
				WindowID:  "lockscreen",
				Integrity: domain.IntegritySystem,
			},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "OS lockscreen",
		},
		{
			name: "secure_input_full_auto",
			win: domain.WindowIdentity{
				WindowID:      "wayland-desktop",
				AppID:         "wayland-compositor",
				Bounds:        domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
				Integrity:     domain.IntegrityMedium,
				IsSecureInput: true,
			},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "OS lockscreen",
		},
		{
			name: "sensitive_app_full_auto",
			win: domain.WindowIdentity{
				WindowID:     "wayland-desktop",
				AppID:        "wayland-compositor",
				Bounds:       domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
				Integrity:    domain.IntegrityMedium,
				SensitiveApp: true,
			},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "sensitive or locked Wayland desktop state",
		},
		{
			name: "system_integrity",
			win: domain.WindowIdentity{
				WindowID:  "wayland-desktop",
				AppID:     "wayland-compositor",
				Bounds:    domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
				Integrity: domain.IntegritySystem,
			},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "sensitive or locked Wayland desktop state",
		},
		{
			name: "wrong_app_id",
			win: domain.WindowIdentity{
				WindowID:  "wayland-desktop",
				AppID:     "other-app",
				Bounds:    domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
				Integrity: domain.IntegrityMedium,
			},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "incomplete active window identity",
		},
		{
			name: "invalid_bounds",
			win: domain.WindowIdentity{
				WindowID:  "wayland-desktop",
				AppID:     "wayland-compositor",
				Bounds:    domain.Rect{X: 0, Y: 0, Width: 0, Height: 1080},
				Integrity: domain.IntegrityMedium,
			},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "invalid bounds",
		},
		{
			name:    "top_modal_present",
			win:     waylandDesktopPseudoWin(),
			mod:     &domain.WindowIdentity{WindowID: "modal-1", PID: 900, IsModal: true},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "modal",
		},
		{
			name:    "window_lock_click",
			win:     waylandDesktopPseudoWin(),
			lock:    true,
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrWindowLockFocusDrifted,
		},
		{
			name:    "window_lock_open_url",
			win:     waylandDesktopPseudoWin(),
			lock:    true,
			act:     domain.Action{Kind: domain.ActionOpenURL, Text: "https://example.com"},
			wantErr: ErrWindowLockActionOutsideScope,
		},
		{
			name:    "out_of_bounds_click",
			win:     waylandDesktopPseudoWin(),
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 2500, Y: 200}},
			wantErr: ErrTargetVerification,
			wantMsg: "outside verified active window bounds",
		},
		{
			name:    "target_window_id_mismatch",
			win:     waylandDesktopPseudoWin(),
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}, TargetWindowID: "other-win"},
			wantErr: ErrTargetVerification,
			wantMsg: "does not match requested target window",
		},
		{
			name:    "empty_window_id_incomplete",
			win:     domain.WindowIdentity{WindowID: "", PID: 0, Integrity: domain.IntegrityMedium},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "incomplete active window identity",
		},
		{
			name:    "regular_app_pid_zero_incomplete",
			win:     domain.WindowIdentity{WindowID: "firefox-1", PID: 0, Integrity: domain.IntegrityMedium},
			act:     domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
			wantErr: ErrTargetVerification,
			wantMsg: "incomplete active window identity",
		},
		{
			name:    "focus_window_rejected",
			win:     waylandDesktopPseudoWin(),
			act:     domain.Action{Kind: domain.ActionFocusWindow, TargetWindowID: "wayland-desktop"},
			wantErr: ErrTargetVerification,
			wantMsg: "incomplete focus target window identity",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, exec, _ := newWaylandTestBroker(t, ApprovalTierFullAuto, func() domain.ObservationSnapshot {
				return desktopObs(1, 1, 1, tc.win, tc.mod)
			})
			if tc.lock {
				if _, err := b.SetWindowLock(ctx, true); err != nil {
					t.Fatalf("SetWindowLock: %v", err)
				}
			}
			_, err := b.Propose(ctx, domain.ActionProposal{
				SessionID:       "s-desktop",
				Epoch:           b.CurrentEpoch(),
				PrincipalID:     "rt-1",
				PrincipalRole:   domain.RoleRuntime,
				ActionID:        "wl-blk-" + tc.name,
				DisplayRevision: 1,
				TargetRevision:  1,
				Action:          tc.act,
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected error %v, got %v", tc.wantErr, err)
			}
			if tc.wantMsg != "" && !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("expected error containing %q, got %q", tc.wantMsg, err.Error())
			}
			if len(exec.executed) != 0 {
				t.Fatalf("executor must not run for %s, got %+v", tc.name, exec.executed)
			}
		})
	}
}

func TestBrokerWaylandDesktopApprovalReVerification(t *testing.T) {
	ctx := context.Background()
	approver := approverPrincipal()

	t.Run("matching_wayland_desktop_passes", func(t *testing.T) {
		b, exec, prompts := newWaylandTestBroker(t, ApprovalTierStrict, func() domain.ObservationSnapshot {
			return desktopObs(1, 1, 1, waylandDesktopPseudoWin(), nil)
		})
		res, err := b.Propose(ctx, domain.ActionProposal{
			SessionID:       "s-desktop",
			Epoch:           b.CurrentEpoch(),
			PrincipalID:     "rt-1",
			PrincipalRole:   domain.RoleRuntime,
			ActionID:        "wl-appr-ok",
			DisplayRevision: 1,
			TargetRevision:  1,
			Action:          domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 300, Y: 400}},
		})
		if err != nil || !res.ApprovalRequired {
			t.Fatalf("expected approval required, got res=%+v err=%v", res, err)
		}
		prompt := <-prompts
		subRes, subErr := b.SubmitApproval(ctx, approver, ApprovalSubmission{
			ChallengeID:    prompt.ChallengeID,
			ChallengeNonce: prompt.ChallengeNonce,
			Epoch:          prompt.Epoch,
			Approved:       true,
		})
		if subErr != nil || (subRes.Outcome != domain.OutcomeSubmitted && subRes.Outcome != domain.OutcomeVerified) {
			t.Fatalf("expected wayland approval dispatch to succeed, got res=%+v err=%v", subRes, subErr)
		}
		if len(exec.executed) != 1 || exec.executed[0].TargetPID != 0 {
			t.Fatalf("expected 1 executed click with TargetPID=0, got %+v", exec.executed)
		}
	})

	t.Run("switch_to_real_window_fails_approval", func(t *testing.T) {
		var mu sync.Mutex
		win := waylandDesktopPseudoWin()
		b, exec, prompts := newWaylandTestBroker(t, ApprovalTierStrict, func() domain.ObservationSnapshot {
			mu.Lock()
			w := win
			mu.Unlock()
			return desktopObs(1, 1, 1, w, nil)
		})
		res, err := b.Propose(ctx, domain.ActionProposal{
			SessionID:       "s-desktop",
			Epoch:           b.CurrentEpoch(),
			PrincipalID:     "rt-1",
			PrincipalRole:   domain.RoleRuntime,
			ActionID:        "wl-appr-switch",
			DisplayRevision: 1,
			TargetRevision:  1,
			Action:          domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 300, Y: 400}},
		})
		if err != nil || !res.ApprovalRequired {
			t.Fatalf("expected approval required, got res=%+v err=%v", res, err)
		}
		prompt := <-prompts
		mu.Lock()
		win = domain.WindowIdentity{
			WindowID:             "real-win-1",
			PID:                  9876,
			ProcessStartUnixNano: 123456,
			Bounds:               domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
			Integrity:            domain.IntegrityMedium,
		}
		mu.Unlock()
		_, subErr := b.SubmitApproval(ctx, approver, ApprovalSubmission{
			ChallengeID:    prompt.ChallengeID,
			ChallengeNonce: prompt.ChallengeNonce,
			Epoch:          prompt.Epoch,
			Approved:       true,
		})
		if !errors.Is(subErr, ErrTargetVerification) {
			t.Fatalf("expected ErrTargetVerification when target switched from wayland-desktop to real window, got %v", subErr)
		}
		if len(exec.executed) != 0 {
			t.Fatalf("executor must not run after window switch, got %+v", exec.executed)
		}
	})
}
