package broker

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/platform/observe"
)

func TestV0715UndoLastActionLIFOAndReversibleMatrix(t *testing.T) {
	exec := &fakeExecutor{}
	activeWinID := "win-1"
	activePID := 42
	activeSensitive := false
	verifier := func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
		return domain.ObservationSnapshot{
			ObservationID:   p.ObservationID,
			SessionID:       p.SessionID,
			Epoch:           p.Epoch,
			DisplayRevision: 1,
			TargetRevision:  1,
			CapturedAt:      time.Now(),
			ActiveWindow: domain.WindowIdentity{
				WindowID:             activeWinID,
				PID:                  activePID,
				ProcessStartUnixNano: 1000,
				AppID:                "com.example.editor",
				Title:                "Notes",
				Bounds:               domain.Rect{X: 0, Y: 0, Width: 1200, Height: 900},
				Integrity:            domain.IntegrityMedium,
				SensitiveApp:         activeSensitive,
			},
		}, nil
	}

	b, err := NewSafetyBroker(Config{
		SessionID:       "sess-undo",
		Executor:        exec,
		Verifier:        verifier,
		ApprovalSink:    func(ApprovalPrompt) {},
		Quiet:           NewQuietPeriodGuard(QuietPeriodConfig{}),
		RelaxedApproval: true,
	})
	if err != nil {
		t.Fatalf("NewSafetyBroker: %v", err)
	}
	b.SetTakeoverMonitorHealthy(true)
	if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
		t.Fatalf("AcquireWriteLease: %v", err)
	}

	// Empty journal.
	if resp := b.UndoLastAction(context.Background()); resp.Status != "empty" {
		t.Fatalf("expected empty, got %+v", resp)
	}

	// 1. Reversible scroll.
	if _, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-undo",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "scroll-1",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-1",
		Action: domain.Action{
			Kind:           domain.ActionScroll,
			TargetWindowID: "win-1",
			TargetPoint:    domain.Point{X: 300, Y: 400},
			DeltaX:         2,
			DeltaY:         -5,
			Summary:        "Scroll down",
		},
	}); err != nil {
		t.Fatalf("Propose scroll: %v", err)
	}

	// 2. Irreversible click MUST block skipping over scroll-1 underneath.
	if _, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-undo",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "click-1",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-2",
		Action: domain.Action{
			Kind:           domain.ActionClick,
			TargetWindowID: "win-1",
			TargetPoint:    domain.Point{X: 200, Y: 200},
			Summary:        "Click Save",
		},
	}); err != nil {
		t.Fatalf("Propose click: %v", err)
	}

	execBefore := exec.count()
	if resp := b.UndoLastAction(context.Background()); resp.Status != "irreversible" {
		t.Fatalf("expected irreversible on click-1 without skipping to scroll-1, got %+v", resp)
	}
	if exec.count() != execBefore {
		t.Fatal("irreversible undo must not execute anything")
	}
	// Repeating Undo still hits click-1 on top.
	if resp := b.UndoLastAction(context.Background()); resp.Status != "irreversible" {
		t.Fatalf("expected second undo to remain irreversible, got %+v", resp)
	}

	// 3. Reversible scroll on top pops cleanly and does not push itself back onto journal.
	if _, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-undo",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "scroll-2",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-3",
		Action: domain.Action{
			Kind:           domain.ActionScroll,
			TargetWindowID: "win-1",
			TargetPoint:    domain.Point{X: 300, Y: 400},
			DeltaX:         1,
			DeltaY:         3,
			Summary:        "Scroll up",
		},
	}); err != nil {
		t.Fatalf("Propose scroll-2: %v", err)
	}
	undoResp := b.UndoLastAction(context.Background())
	if undoResp.Status != "undone" || undoResp.UndoneKind != string(domain.ActionScroll) {
		t.Fatalf("expected scroll-2 undone, got %+v", undoResp)
	}
	inv := exec.lastAction()
	if inv.Kind != domain.ActionScroll || inv.DeltaX != -1 || inv.DeltaY != -3 || inv.TargetWindowID != "win-1" {
		t.Fatalf("unexpected inverse scroll action: %+v", inv)
	}
	if av := b.LastActionVisual(); av == nil || av.BadgeText != "Undo" {
		t.Fatalf("expected Undo action visual feedback, got %+v", av)
	}
	// Next undo must hit click-1 underneath.
	if resp := b.UndoLastAction(context.Background()); resp.Status != "irreversible" {
		t.Fatalf("expected click-1 underneath after scroll-2 undone, got %+v", resp)
	}

	// 4. Reversible ActionText must NOT leak raw text and must fail closed if active window changed.
	if _, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-undo",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "text-1",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-4",
		Action: domain.Action{
			Kind:           domain.ActionText,
			TargetWindowID: "win-1",
			Text:           "top-secret-draft",
			Summary:        "top-secret-draft",
		},
	}); err != nil {
		t.Fatalf("Propose text-1: %v", err)
	}
	// Window switched -> MUST NOT fire Cmd/Ctrl+Z into win-2!
	activeWinID = "win-2"
	execBefore = exec.count()
	switchedResp := b.UndoLastAction(context.Background())
	if switchedResp.Status != "irreversible" || switchedResp.UndoneKind != string(domain.ActionText) {
		t.Fatalf("expected window-switched text undo to fail closed as irreversible, got %+v", switchedResp)
	}
	if exec.count() != execBefore {
		t.Fatal("must not fire undo hotkey into switched window")
	}

	// Window stays same -> fires OS undo hotkey and does not leak raw text in summary.
	activeWinID = "win-1"
	if _, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-undo",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "text-2",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-5",
		Action: domain.Action{
			Kind:           domain.ActionText,
			TargetWindowID: "win-1",
			Text:           "never-leak-me",
			Summary:        "never-leak-me",
		},
	}); err != nil {
		t.Fatalf("Propose text-2: %v", err)
	}
	textUndo := b.UndoLastAction(context.Background())
	wantKeys := []string{"ctrl", "z"}
	if runtime.GOOS == "darwin" {
		wantKeys = []string{"cmd", "z"}
	}
	if textUndo.Status != "undone" || textUndo.UndoneSummary != "Type text" {
		t.Fatalf("unexpected text undo response: %+v", textUndo)
	}
	if !slices.Equal(exec.lastAction().Keys, wantKeys) || exec.lastAction().TargetWindowID != "win-1" {
		t.Fatalf("unexpected text inverse action: %+v (want keys %v)", exec.lastAction(), wantKeys)
	}

	// 5. Epoch revocation clears journal.
	if _, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-undo",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "scroll-3",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-6",
		Action: domain.Action{
			Kind:           domain.ActionScroll,
			TargetWindowID: "win-1",
			TargetPoint:    domain.Point{X: 300, Y: 400},
			DeltaY:         4,
		},
	}); err != nil {
		t.Fatalf("Propose scroll-3: %v", err)
	}
	b.HandleTakeover(domain.RevokeEscTerminate, "stop")
	if b.journal.Len() != 0 {
		t.Fatalf("expected journal cleared on epoch change, got %d", b.journal.Len())
	}
	if resp := b.UndoLastAction(context.Background()); resp.Status != "empty" {
		t.Fatalf("expected empty after takeover, got %+v", resp)
	}

	// 6. Fail closed when readOnlyLocked or monitor unhealthy or draining.
	b.SetReadOnlyLocked(true)
	if resp := b.UndoLastAction(context.Background()); resp.Status != "failed" {
		t.Fatalf("expected failed when readOnlyLocked, got %+v", resp)
	}
	b.SetReadOnlyLocked(false)
	b.SetTakeoverMonitorHealthy(false)
	if resp := b.UndoLastAction(context.Background()); resp.Status != "failed" {
		t.Fatalf("expected failed when monitor unhealthy, got %+v", resp)
	}
	b.SetTakeoverMonitorHealthy(true)
	b.draining.Store(true)
	if resp := b.UndoLastAction(context.Background()); resp.Status != "failed" {
		t.Fatalf("expected failed when draining, got %+v", resp)
	}
	b.draining.Store(false)

	// 7. Fail closed while another dispatch is holding dispatchMu.
	b.dispatchMu.Lock()
	busyResp := b.UndoLastAction(context.Background())
	b.dispatchMu.Unlock()
	if busyResp.Status != "failed" {
		t.Fatalf("expected failed while dispatchMu busy, got %+v", busyResp)
	}

	// 8. Verify active window becoming sensitive blocks undo hotkey in non-full_auto.
	b.journal.Record(JournalEntry{
		ActionID:   "text-sens",
		Epoch:      b.CurrentEpoch(),
		Kind:       domain.ActionText,
		Summary:    "Type text",
		Reversible: true,
		InverseAction: &domain.Action{
			Kind:           domain.ActionHotkey,
			TargetWindowID: "win-1",
			TargetPID:      42,
			Keys:           wantKeys,
		},
	})
	activeSensitive = true
	if resp := b.UndoLastAction(context.Background()); resp.Status != "irreversible" {
		t.Fatalf("expected sensitive window to refuse undo, got %+v", resp)
	}
}

func TestV0715ReversibleHotkeyInverseMatrix(t *testing.T) {
	cases := []struct {
		name string
		keys []string
		goos string
		ok   bool
		want []string
	}{
		{"cmd_t", []string{"cmd", "t"}, "darwin", true, []string{"cmd", "w"}},
		{"ctrl_t", []string{"ctrl", "t"}, "windows", true, []string{"ctrl", "w"}},
		{"ctrl_tab", []string{"ctrl", "tab"}, "linux", true, []string{"ctrl", "shift", "tab"}},
		{"ctrl_shift_tab", []string{"ctrl", "shift", "tab"}, "windows", true, []string{"ctrl", "tab"}},
		{"cmd_bracketleft_sym", []string{"cmd", "["}, "darwin", true, []string{"cmd", "]"}},
		{"cmd_bracketleft_name", []string{"cmd", "bracketleft"}, "darwin", true, []string{"cmd", "]"}},
		{"cmd_bracketright_sym", []string{"cmd", "]"}, "darwin", true, []string{"cmd", "["}},
		{"cmd_bracketright_name", []string{"cmd", "bracketright"}, "darwin", true, []string{"cmd", "["}},
		{"alt_left", []string{"alt", "left"}, "windows", true, []string{"alt", "right"}},
		{"alt_right", []string{"alt", "right"}, "linux", true, []string{"alt", "left"}},
		{"cmd_shift_t_not_reversible", []string{"cmd", "shift", "t"}, "darwin", false, nil},
		{"cmd_q_not_reversible", []string{"cmd", "q"}, "darwin", false, nil},
		{"ctrl_v_not_reversible", []string{"ctrl", "v"}, "windows", false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, ok := reversibleHotkeyInverse(tc.keys, tc.goos)
			if ok != tc.ok || !slices.Equal(got, tc.want) {
				t.Fatalf("reversibleHotkeyInverse(%v, %s) = (%v, %v), want (%v, %v)", tc.keys, tc.goos, got, ok, tc.want, tc.ok)
			}
		})
	}

	// Sensitive or irreversible text must never be reversible.
	eSens := buildJournalEntry(domain.ActionProposal{
		ActionID: "p1",
		Epoch:    1,
		Action:   domain.Action{Kind: domain.ActionText, Text: "pw"},
	}, domain.WindowIdentity{WindowID: "w1", PID: 10}, true, "darwin", time.Now())
	if eSens.Reversible || eSens.InverseAction != nil {
		t.Fatalf("sensitive text entry must be irreversible: %+v", eSens)
	}
	eIrrev := buildJournalEntry(domain.ActionProposal{
		ActionID: "p2",
		Epoch:    1,
		Action:   domain.Action{Kind: domain.ActionScroll, DeltaY: 5, Irreversible: true},
	}, domain.WindowIdentity{WindowID: "w1", PID: 10}, false, "linux", time.Now())
	if eIrrev.Reversible || eIrrev.InverseAction != nil {
		t.Fatalf("irreversible scroll entry must stay irreversible: %+v", eIrrev)
	}

	// Browser vs non-browser hotkey inverse context check (Codex P1-5):
	// Safari Cmd+T IS reversible, whereas VS Code Ctrl+T MUST NOT record Ctrl+W!
	eBrowser := buildJournalEntry(domain.ActionProposal{
		ActionID: "p3",
		Epoch:    1,
		Action:   domain.Action{Kind: domain.ActionHotkey, Keys: []string{"cmd", "t"}},
	}, domain.WindowIdentity{WindowID: "w-safari", PID: 20, BundleID: "com.apple.Safari", AppID: "Safari"}, false, "darwin", time.Now())
	if !eBrowser.Reversible || eBrowser.InverseAction == nil || !slices.Equal(eBrowser.InverseAction.Keys, []string{"cmd", "w"}) {
		t.Fatalf("expected Safari Cmd+T to be reversible, got %+v", eBrowser)
	}
	eVSCode := buildJournalEntry(domain.ActionProposal{
		ActionID: "p4",
		Epoch:    1,
		Action:   domain.Action{Kind: domain.ActionHotkey, Keys: []string{"ctrl", "t"}},
	}, domain.WindowIdentity{WindowID: "w-code", PID: 21, AppID: "Code.exe"}, false, "windows", time.Now())
	if eVSCode.Reversible || eVSCode.InverseAction != nil {
		t.Fatalf("non-browser VS Code Ctrl+T must NOT record Ctrl+W inverse: %+v", eVSCode)
	}

	// Windows un-focused password control fallback in resolveVerifiedTargetFromElements.
	vtWinPwd := resolveVerifiedTargetFromElements(domain.Action{Kind: domain.ActionText, Text: "secret"}, []observe.UIElement{
		{ID: "win-1", Role: "PasswordBox", Sensitive: true, Focused: false},
	})
	if !vtWinPwd.TargetControlSensitive {
		t.Fatal("expected visible password control without toolkit focus bit to fail closed as sensitive")
	}
}

func TestV0715PasswordFieldAndUnderCursorLabelGuards(t *testing.T) {
	// Pure role/class helper.
	for _, role := range []string{"AXSecureTextField", "PasswordBox", "ROLE_PASSWORD_TEXT", "password_text", "password", "CredentialInput"} {
		if !IsPasswordElementRoleOrClass(role) {
			t.Fatalf("expected %q to be classified as password role/class", role)
		}
	}
	for _, role := range []string{"AXTextField", "AXButton", "Edit", "StaticText", ""} {
		if IsPasswordElementRoleOrClass(role) {
			t.Fatalf("expected %q NOT to be classified as password role/class", role)
		}
	}

	win := domain.WindowIdentity{
		WindowID:             "win-1",
		PID:                  42,
		ProcessStartUnixNano: 1000,
		AppID:                "com.example.app",
		Title:                "Account Settings",
		Bounds:               domain.Rect{X: 0, Y: 0, Width: 1000, Height: 800},
		Integrity:            domain.IntegrityMedium,
	}

	// 8-language under-cursor label guard escalates omitted summary in RelaxedSafe & Standard, not FullAuto.
	for _, label := range []string{"Delete account", "删除账户", "Pay now", "立即付款", "Send message", "发送邮件", "Run script"} {
		v := ClassifyTargetLabelFloor(domain.Action{Kind: domain.ActionClick, Summary: "Click button"}, label, win, ApprovalTierRelaxedSafe, false)
		if !v.HardFloor || !v.NeedsHand || !v.RequireApproval || v.EffectiveRisk != domain.RiskL3HighRisk {
			t.Fatalf("expected label %q to escalate hard floor in relaxed_safe, got %+v", label, v)
		}
		vAuto := ClassifyTargetLabelFloor(domain.Action{Kind: domain.ActionClick, Summary: "Click button"}, label, win, ApprovalTierFullAuto, false)
		if vAuto.RequireApproval || vAuto.HardFloor {
			t.Fatalf("expected full_auto to stay unrestricted for label %q, got %+v", label, vAuto)
		}
	}
	if vBenign := ClassifyTargetLabelFloor(domain.Action{Kind: domain.ActionClick, Summary: "Next"}, "Next step", win, ApprovalTierRelaxedSafe, false); vBenign.HardFloor {
		t.Fatalf("expected benign label not to escalate, got %+v", vBenign)
	}

	// End-to-end broker integration with AXSnapshotFn:
	// (a) focused password field escalates ActionText in RelaxedSafe AND redacts TypedEcho!
	// (b) unnamed/soft-summary click over "Delete Account" escalates in RelaxedSafe.
	// (c) FullAuto bypasses both prompts cleanly.
	var lastPrompt ApprovalPrompt
	var promptCount int
	var axElems []observe.UIElement
	exec := &fakeExecutor{}
	b, err := NewSafetyBroker(Config{
		SessionID:       "sess-guard",
		Executor:        exec,
		Verifier:        defaultVerifier(domain.ObservationSnapshot{}),
		ApprovalSink:    func(p ApprovalPrompt) { lastPrompt = p; promptCount++ },
		Quiet:           NewQuietPeriodGuard(QuietPeriodConfig{}),
		RelaxedApproval: true,
		AXSnapshotFn: func(_ context.Context, _ int) (observe.AXSnapshot, error) {
			return observe.AXSnapshot{Elements: axElems}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewSafetyBroker: %v", err)
	}
	b.SetTakeoverMonitorHealthy(true)
	if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
		t.Fatalf("AcquireWriteLease: %v", err)
	}

	axElems = []observe.UIElement{
		{ID: "pw-1", Role: "AXSecureTextField", Focused: true, Sensitive: true},
	}
	resPW, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-guard",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "pw-type-1",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-pw",
		Action:        domain.Action{Kind: domain.ActionText, Text: "hunter2", Summary: "Enter field"},
	})
	if err != nil || !resPW.ApprovalRequired || promptCount != 1 {
		t.Fatalf("expected password field ActionText to require physical approval, got res=%+v count=%d err=%v", resPW, promptCount, err)
	}
	if !lastPrompt.NeedsHand || !lastPrompt.SensitiveRedacted || lastPrompt.TypedEcho != "<redacted>" {
		t.Fatalf("expected NeedsHand + redacted TypedEcho for password field, got %+v", lastPrompt)
	}
	b.FailPendingChallenges("dismiss test password prompt")

	// Verify hit-test picks smallest-area containing element ("Delete Account" inside outer window group).
	axElems = []observe.UIElement{
		{ID: "grp", Role: "AXGroup", Name: "Settings Panel", Bounds: domain.Rect{X: 0, Y: 0, Width: 800, Height: 600}},
		{ID: "btn", Role: "AXButton", Name: "Delete Account", Bounds: domain.Rect{X: 100, Y: 100, Width: 120, Height: 40}},
	}
	resDel, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-guard",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "del-click-1",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-del",
		Action: domain.Action{
			Kind:        domain.ActionClick,
			TargetPoint: domain.Point{X: 150, Y: 120},
			Summary:     "Click primary button",
		},
	})
	if err != nil || !resDel.ApprovalRequired || promptCount != 2 || !lastPrompt.NeedsHand {
		t.Fatalf("expected under-cursor 'Delete Account' click to require approval, got res=%+v count=%d err=%v", resDel, promptCount, err)
	}
	b.FailPendingChallenges("dismiss test delete prompt")

	// FullAuto stays unrestricted for unattended VM operation.
	if err := b.SetApprovalTier(ApprovalTierFullAuto); err != nil {
		t.Fatalf("SetApprovalTier full_auto: %v", err)
	}
	resAuto, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:     "sess-guard",
		Epoch:         b.CurrentEpoch(),
		ActionID:      "auto-click-1",
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-auto",
		Action: domain.Action{
			Kind:        domain.ActionClick,
			TargetPoint: domain.Point{X: 150, Y: 120},
			Summary:     "Click primary button",
		},
	})
	if err != nil || resAuto.ApprovalRequired || resAuto.Outcome != domain.OutcomeVerified {
		t.Fatalf("expected full_auto click to execute without approval, got res=%+v err=%v", resAuto, err)
	}
}

func TestV0715DaemonUndoLastActionIPC(t *testing.T) {
	sockDir, err := os.MkdirTemp("", "dv-bu715-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "b.sock")
	exec := &fakeExecutor{}
	d, err := NewDaemon(DaemonConfig{
		SocketPath: sock,
		BrokerConfig: Config{
			SessionID:       "sess-ipc-undo",
			Executor:        exec,
			Verifier:        defaultVerifier(domain.ObservationSnapshot{}),
			Quiet:           NewQuietPeriodGuard(QuietPeriodConfig{}),
			RelaxedApproval: true,
		},
		PeerInspector: func(net.Conn) (ipc.PeerIdentity, error) {
			return ipc.PeerIdentity{PID: 1234, BinaryPath: "/bin/fake"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewDaemon: %v", err)
	}
	defer func() { _ = d.Close() }()
	d.Broker().SetTakeoverMonitorHealthy(true)

	// Non-launcher role MUST be rejected.
	if _, err := d.handleIPC(context.Background(), ipc.VerifiedPrincipal{
		PrincipalID: "ui-1",
		Role:        domain.RoleUI,
		InstanceGen: 1,
	}, ipc.MsgUndoLastAction, nil); !errors.Is(err, ipc.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for RoleUI, got %v", err)
	}

	// Launcher role succeeds and returns UndoActionResponse JSON payload.
	rawOut, err := d.handleIPC(context.Background(), ipc.VerifiedPrincipal{
		PrincipalID: "launcher-1",
		Role:        domain.RoleLauncher,
		InstanceGen: 1,
	}, ipc.MsgUndoLastAction, nil)
	if err != nil {
		t.Fatalf("launcher MsgUndoLastAction failed: %v", err)
	}
	b, _ := json.Marshal(rawOut)
	var resp ipc.UndoActionResponse
	if err := json.Unmarshal(b, &resp); err != nil {
		t.Fatalf("unmarshal UndoActionResponse: %v", err)
	}
	if resp.Status != "empty" {
		t.Fatalf("expected empty undo status, got %+v", resp)
	}
}
