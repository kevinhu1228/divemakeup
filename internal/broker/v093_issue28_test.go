package broker

import (
	"context"
	"errors"
	"image"
	"image/color"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

func TestP1_2DragMouseButtonValidationAndHoldTracking(t *testing.T) {
	for _, btn := range []string{"right", "middle", "button4", "button5"} {
		err := validateActionSyntax(domain.Action{
			Kind:        domain.ActionDrag,
			TargetPoint: domain.Point{X: 10, Y: 10},
			EndPoint:    domain.Point{X: 50, Y: 50},
			MouseButton: btn,
		})
		if !errors.Is(err, ErrUnsupportedAction) {
			t.Fatalf("ActionDrag with MouseButton=%q expected ErrUnsupportedAction, got %v", btn, err)
		}
	}
	for _, btn := range []string{"", "left"} {
		err := validateActionSyntax(domain.Action{
			Kind:        domain.ActionDrag,
			TargetPoint: domain.Point{X: 10, Y: 10},
			EndPoint:    domain.Point{X: 50, Y: 50},
			MouseButton: btn,
			Hold:        true,
		})
		if err != nil {
			t.Fatalf("ActionDrag with MouseButton=%q unexpected error: %v", btn, err)
		}
	}
	if got := effectiveHoldMouseButton(domain.Action{Kind: domain.ActionDrag, MouseButton: "right", Hold: true}); got != "left" {
		t.Fatalf("effectiveHoldMouseButton(ActionDrag, hold=true, right) = %q, want left", got)
	}
	if got := effectiveHoldMouseButton(domain.Action{Kind: domain.ActionDrag, MouseButton: "", Hold: true}); got != "left" {
		t.Fatalf("effectiveHoldMouseButton(ActionDrag, hold=true, empty) = %q, want left", got)
	}
}

func TestIssue28ADaemonApprovalPointerEdgeAuth(t *testing.T) {
	sockPath := shortActionVisualSockPath(t)

	selfPeer := ipc.PeerIdentity{BinaryPath: os.Args[0], PID: os.Getpid()}
	var mu sync.Mutex
	var edges []bool
	var latestPrompt ApprovalPrompt

	d, err := NewDaemon(DaemonConfig{
		SocketPath:    sockPath,
		PeerInspector: func(_ net.Conn) (ipc.PeerIdentity, error) { return selfPeer, nil },
		BrokerConfig: Config{
			SessionID: "sess-pe",
			Executor:  &fakeExecutor{},
			Verifier: func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
				obs := desktopObs(p.Epoch, 1, 1, domain.WindowIdentity{
					WindowID:             "w1",
					PID:                  123,
					ProcessStartUnixNano: 1,
					AppID:                "com.example.app",
					Bounds:               domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
					Integrity:            domain.IntegrityMedium,
				}, nil)
				obs.SessionID = p.SessionID
				return obs, nil
			},
		},
		OnApprovalPointerEdge: func(pressed bool) {
			mu.Lock()
			edges = append(edges, pressed)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewDaemon: %v", err)
	}
	defer d.Close()
	d.Broker().SetTakeoverMonitorHealthy(true)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rtSecret, _ := d.Authenticator().RegisterPrincipal("rt-pe", domain.RoleRuntime, selfPeer)
	uiSecret, _ := d.Authenticator().RegisterPrincipal("ui-pe", domain.RoleUI, selfPeer)
	appSecret, _ := d.Authenticator().RegisterPrincipal("app-pe", domain.RoleApproval, selfPeer)

	rtClient, err := ipc.Dial(ctx, sockPath, "rt-pe", rtSecret)
	if err != nil {
		t.Fatalf("dial rt: %v", err)
	}
	defer rtClient.Close()
	uiClient, err := ipc.Dial(ctx, sockPath, "ui-pe", uiSecret)
	if err != nil {
		t.Fatalf("dial ui: %v", err)
	}
	defer uiClient.Close()
	appClient, err := ipc.Dial(ctx, sockPath, "app-pe", appSecret)
	if err != nil {
		t.Fatalf("dial app: %v", err)
	}
	defer appClient.Close()
	if err := appClient.SubscribeApproval(ctx); err != nil {
		t.Fatalf("SubscribeApproval: %v", err)
	}

	if err := rtClient.Call(ctx, ipc.MsgLeaseAcquire, ipc.LeaseRequest{SessionID: "sess-pe"}, nil); err != nil {
		t.Fatalf("lease acquire: %v", err)
	}
	var propResp ipc.ProposalResponse
	if err := rtClient.Call(ctx, ipc.MsgActionProposal, ipc.ProposalRequest{
		Proposal: domain.ActionProposal{
			SessionID:       "sess-pe",
			Epoch:           d.Broker().CurrentEpoch(),
			ActionID:        "act-pe-1",
			DisplayRevision: 1,
			TargetRevision:  1,
			Action:          domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
		},
	}, &propResp); err != nil {
		t.Fatalf("proposal: %v", err)
	}
	select {
	case ch := <-appClient.Challenges():
		latestPrompt = ApprovalPrompt{ChallengeID: ch.ChallengeID, Epoch: ch.Epoch}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for approval challenge")
	}

	// Non-approval role denied.
	if err := uiClient.Call(ctx, ipc.MsgApprovalPointerEdge, ipc.ApprovalPointerEdgePayload{
		ChallengeID: latestPrompt.ChallengeID,
		Epoch:       latestPrompt.Epoch,
		Pressed:     true,
	}, nil); err == nil {
		t.Fatal("RoleUI must be denied MsgApprovalPointerEdge")
	}

	// Wrong challenge ID denied without invoking callback.
	if err := appClient.Call(ctx, ipc.MsgApprovalPointerEdge, ipc.ApprovalPointerEdgePayload{
		ChallengeID: "wrong-challenge",
		Epoch:       latestPrompt.Epoch,
		Pressed:     true,
	}, nil); err == nil || !strings.Contains(err.Error(), ErrInvalidApproval.Error()) {
		t.Fatalf("wrong challenge expected ErrInvalidApproval, got %v", err)
	}

	// Valid active challenge from RoleApproval succeeds and invokes callback in order.
	for _, pressed := range []bool{true, false} {
		if err := appClient.Call(ctx, ipc.MsgApprovalPointerEdge, ipc.ApprovalPointerEdgePayload{
			ChallengeID: latestPrompt.ChallengeID,
			Epoch:       latestPrompt.Epoch,
			Pressed:     pressed,
		}, nil); err != nil {
			t.Fatalf("MsgApprovalPointerEdge(%v): %v", pressed, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(edges) != 2 || !edges[0] || edges[1] {
		t.Fatalf("expected edges [true false], got %v", edges)
	}
}

func TestIssue28BSubmitApprovalRejectAndReadOnlyDuringUnhealthyMonitor(t *testing.T) {
	var nowMu sync.Mutex
	now := time.Now()
	nowFn := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	exec := &fakeExecutor{}
	rec := telemetry.NewRecorder(64)
	var latest ApprovalPrompt
	b, err := NewSafetyBroker(Config{
		SessionID: "sess-28b",
		Executor:  exec,
		Verifier: func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
			obs := desktopObs(p.Epoch, 1, 1, domain.WindowIdentity{
				WindowID:             "w1",
				PID:                  123,
				ProcessStartUnixNano: 1,
				AppID:                "com.example.app",
				Bounds:               domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
				Integrity:            domain.IntegrityMedium,
			}, nil)
			obs.SessionID = p.SessionID
			obs.CapturedAt = nowFn()
			return obs, nil
		},
		ApprovalSink: func(p ApprovalPrompt) { latest = p },
		Telemetry:    rec,
		NowFn:        nowFn,
	})
	if err != nil {
		t.Fatalf("NewSafetyBroker: %v", err)
	}
	b.SetTakeoverMonitorHealthy(true)
	if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
		t.Fatalf("AcquireWriteLease: %v", err)
	}

	propose := func(id string) {
		t.Helper()
		res, err := b.Propose(context.Background(), domain.ActionProposal{
			SessionID:       "sess-28b",
			Epoch:           b.CurrentEpoch(),
			PrincipalID:     "rt-1",
			PrincipalRole:   domain.RoleRuntime,
			ActionID:        id,
			DisplayRevision: 1,
			TargetRevision:  1,
			Action:          domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
		})
		if err != nil || !res.ApprovalRequired {
			t.Fatalf("Propose(%s) expected approval required, got res=%+v err=%v", id, res, err)
		}
	}

	// 1. User reject succeeds and consumes challenge even when monitorHealthy is false.
	propose("act-reject-unhealthy")
	b.monitorHealthy.Store(false)
	rejRes, rejErr := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
		ChallengeID:    latest.ChallengeID,
		ChallengeNonce: latest.ChallengeNonce,
		Epoch:          latest.Epoch,
		Approved:       false,
	})
	if rejErr != nil || rejRes.Outcome != domain.OutcomeRejected {
		t.Fatalf("reject while unhealthy must succeed cleanly, got res=%+v err=%v", rejRes, rejErr)
	}
	if b.HasPendingChallenge(latest.ChallengeID, latest.Epoch) {
		t.Fatal("rejected challenge must be consumed")
	}

	// 2. Invalid nonce returns ErrInvalidApproval even when stopping/unhealthy.
	b.monitorHealthy.Store(true)
	propose("act-bad-nonce")
	b.stopping.Store(true)
	if _, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
		ChallengeID:    latest.ChallengeID,
		ChallengeNonce: strings.Repeat("0", len(latest.ChallengeNonce)),
		Epoch:          latest.Epoch,
		Approved:       false,
	}); !errors.Is(err, ErrInvalidApproval) {
		t.Fatalf("bad nonce while stopping must return ErrInvalidApproval, got %v", err)
	}
	// Reject with real nonce while stopping=true also closes cleanly.
	if rejRes, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
		ChallengeID:    latest.ChallengeID,
		ChallengeNonce: latest.ChallengeNonce,
		Epoch:          latest.Epoch,
		Approved:       false,
	}); err != nil || rejRes.Outcome != domain.OutcomeRejected {
		t.Fatalf("reject while stopping must succeed cleanly, got res=%+v err=%v", rejRes, err)
	}
	b.stopping.Store(false)

	// 3. Approve while unhealthy and challenge still valid -> ErrMonitorUnhealthy, leaving challenge unconsumed.
	b.monitorHealthy.Store(true)
	propose("act-approve-unhealthy")
	b.monitorHealthy.Store(false)
	if _, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
		ChallengeID:    latest.ChallengeID,
		ChallengeNonce: latest.ChallengeNonce,
		Epoch:          latest.Epoch,
		Approved:       true,
	}); !errors.Is(err, ErrMonitorUnhealthy) {
		t.Fatalf("approve valid challenge while unhealthy must return ErrMonitorUnhealthy, got %v", err)
	}
	if !b.HasPendingChallenge(latest.ChallengeID, latest.Epoch) {
		t.Fatal("valid challenge must remain unconsumed after ErrMonitorUnhealthy")
	}
	// Expire it while still unhealthy -> consumes challenge and returns ErrInvalidApproval.
	advance(2 * time.Minute)
	if _, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
		ChallengeID:    latest.ChallengeID,
		ChallengeNonce: latest.ChallengeNonce,
		Epoch:          latest.Epoch,
		Approved:       true,
	}); !errors.Is(err, ErrInvalidApproval) {
		t.Fatalf("approve expired challenge while unhealthy must return ErrInvalidApproval, got %v", err)
	}
	if b.HasPendingChallenge(latest.ChallengeID, latest.Epoch) {
		t.Fatal("expired challenge must be consumed")
	}

	// 4. Switching to read_only succeeds even while unhealthy.
	b.monitorHealthy.Store(true)
	propose("act-readonly-unhealthy")
	b.monitorHealthy.Store(false)
	roRes, roErr := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
		ChallengeID:    latest.ChallengeID,
		ChallengeNonce: latest.ChallengeNonce,
		Epoch:          latest.Epoch,
		Approved:       false,
		SetSafetyMode:  "read_only",
	})
	if roErr != nil || roRes.Outcome != domain.OutcomeRejected || !b.IsReadOnlyLocked() {
		t.Fatalf("read_only while unhealthy failed: res=%+v err=%v locked=%v", roRes, roErr, b.IsReadOnlyLocked())
	}

	// 5. Verify failDispatch emits sanitized action_dispatch_rejected telemetry.
	b.SetReadOnlyLocked(false)
	b.monitorHealthy.Store(true)
	if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
		t.Fatalf("re-acquire write lease: %v", err)
	}
	if err := b.SetApprovalTier(ApprovalTierFullAuto); err != nil {
		t.Fatalf("SetApprovalTier: %v", err)
	}
	var callNum int
	b.verifier = func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
		callNum++
		if callNum == 2 {
			return domain.ObservationSnapshot{}, errors.New("window disappeared")
		}
		obs := desktopObs(p.Epoch, 1, 1, domain.WindowIdentity{
			WindowID:             "w1",
			PID:                  123,
			ProcessStartUnixNano: 1,
			AppID:                "com.example.app",
			Bounds:               domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
			Integrity:            domain.IntegrityMedium,
		}, nil)
		obs.SessionID = p.SessionID
		obs.CapturedAt = nowFn()
		return obs, nil
	}
	if _, err := b.Propose(context.Background(), domain.ActionProposal{
		SessionID:       "sess-28b",
		Epoch:           b.CurrentEpoch(),
		PrincipalID:     "rt-1",
		PrincipalRole:   domain.RoleRuntime,
		ActionID:        "act-dispatch-reject-log",
		DisplayRevision: 1,
		TargetRevision:  1,
		Action:          domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 100, Y: 100}},
	}); err == nil {
		t.Fatal("expected dispatch rejection when verifier fails on second call")
	}
	foundLog := false
	for _, ev := range rec.Records() {
		if ev.Event == "action_dispatch_rejected" {
			foundLog = true
			break
		}
	}
	if !foundLog {
		t.Fatalf("expected action_dispatch_rejected telemetry event, got %+v", rec.Records())
	}
}

func TestIssue28DWaylandEmbeddedCursorPatchTolerance(t *testing.T) {
	makeBase := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 400, 300))
		for y := 0; y < 300; y++ {
			for x := 0; x < 400; x++ {
				img.SetRGBA(x, y, color.RGBA{R: 235, G: 235, B: 235, A: 255})
			}
		}
		return img
	}
	cloneImg := func(src *image.RGBA) *image.RGBA {
		dst := image.NewRGBA(src.Bounds())
		copy(dst.Pix, src.Pix)
		return dst
	}
	target := image.Pt(200, 150)
	before := makeBase()

	// (a) Simulated 24x24 arrow cursor entering patch away from 20x14 target core (~300 changed px > 0.8%).
	withCursor := cloneImg(before)
	cursorCount := 0
	for dy := 0; dy < 24; dy++ {
		w := dy + 1
		if w > 24 {
			w = 24
		}
		for dx := 0; dx < w; dx++ {
			withCursor.SetRGBA(110+dx, 120+dy, color.RGBA{R: 10, G: 10, B: 10, A: 255})
			cursorCount++
		}
	}
	if cursorCount <= 207 || cursorCount > 450 {
		t.Fatalf("test cursor pixel count %d outside expected (207, 450] range", cursorCount)
	}
	if matched, _, ratio, _ := patchMatchesWithOpts(before, withCursor, target, DefaultPatchChannelDelta, false); matched {
		t.Fatalf("strict mode (allowEmbeddedCursor=false) must reject embedded cursor (ratio=%.4f)", ratio)
	}
	if matched, _, ratio, detail := patchMatchesWithOpts(before, withCursor, target, DefaultPatchChannelDelta, true); !matched {
		t.Fatalf("wayland mode (allowEmbeddedCursor=true) must tolerate single embedded cursor (ratio=%.4f detail=%q)", ratio, detail)
	}

	// (b) Real UI dialog/text change (60x30 box) fails closed on Wayland.
	withDialog := cloneImg(before)
	for y := 105; y < 135; y++ {
		for x := 95; x < 155; x++ {
			withDialog.SetRGBA(x, y, color.RGBA{R: 30, G: 90, B: 200, A: 255})
		}
	}
	if matched, _, _, _ := patchMatchesWithOpts(before, withDialog, target, DefaultPatchChannelDelta, true); matched {
		t.Fatal("real UI dialog change must fail closed on Wayland")
	}

	// (c) Inner-core label swap at target (18x13 = 234px inside 20x14 core) fails closed on Wayland.
	withCoreSwap := cloneImg(before)
	for y := target.Y - 6; y <= target.Y+6; y++ {
		for x := target.X - 9; x <= target.X+8; x++ {
			withCoreSwap.SetRGBA(x, y, color.RGBA{R: 220, G: 40, B: 40, A: 255})
		}
	}
	if matched, _, ratio, detail := patchMatchesWithOpts(before, withCoreSwap, target, DefaultPatchChannelDelta, true); matched || !strings.Contains(detail, "core drifted") {
		t.Fatalf("inner-core swap must fail closed with core drift detail on Wayland, got matched=%v ratio=%.4f detail=%q", matched, ratio, detail)
	}

	// (d) Single cursor plus scattered extra changes exceeding 0.0015 remaining ratio fails closed.
	withCursorAndNoise := cloneImg(withCursor)
	for i := 0; i < 60; i++ {
		withCursorAndNoise.SetRGBA(260+i, 190, color.RGBA{R: 0, G: 180, B: 0, A: 255})
	}
	if matched, _, _, _ := patchMatchesWithOpts(before, withCursorAndNoise, target, DefaultPatchChannelDelta, true); matched {
		t.Fatal("cursor plus >0.15% extra changed pixels outside cursor window must fail closed on Wayland")
	}
}
