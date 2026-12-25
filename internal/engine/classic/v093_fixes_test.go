package classic

import (
	"context"
	"image/color"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV093WireActionDragMouseButton(t *testing.T) {
	if _, err := ParsePlanJSON(`{"done":false,"action":{"kind":"drag","x":10,"y":10,"end_x":50,"end_y":50,"mouse_button":"right"}}`); err == nil {
		t.Fatal("expected parseWireAction to reject drag with mouse_button=right")
	}
	if _, err := ParsePlanJSON(`{"done":false,"action":{"kind":"drag","x":10,"y":10,"end_x":50,"end_y":50,"mouse_button":"middle"}}`); err == nil {
		t.Fatal("expected parseWireAction to reject drag with mouse_button=middle")
	}
	dec, err := ParsePlanJSON(`{"done":false,"action":{"kind":"drag","x":10,"y":10,"end_x":50,"end_y":50,"mouse_button":" LEFT "}}`)
	if err != nil {
		t.Fatalf("expected normalized LEFT mouse_button to succeed, got %v", err)
	}
	if dec.Action == nil || dec.Action.MouseButton != "left" {
		t.Fatalf("expected normalized mouse_button=left, got %+v", dec.Action)
	}
	if err := dec.Action.Validate(); err != nil {
		t.Fatalf("expected normalized drag action to pass Validate, got %v", err)
	}
}

func TestV093MapActionCropToFullDoesNotMutateWaypoints(t *testing.T) {
	zt := grounding.ZoomTransform{
		CropRect:     domain.Rect{X: 100, Y: 50, Width: 200, Height: 100},
		OutputWidth:  400,
		OutputHeight: 200,
		FullWidth:    800,
		FullHeight:   600,
	}

	orig := []domain.Point{{X: 20, Y: 40}, {X: 9999, Y: 9999}}
	origSnapshot := append([]domain.Point(nil), orig...)
	act := domain.Action{
		Kind:        domain.ActionDrag,
		TargetPoint: domain.Point{X: 10, Y: 10},
		EndPoint:    domain.Point{X: 100, Y: 100},
		Waypoints:   orig,
	}
	if err := mapActionCropToFull(&act, zt); err == nil {
		t.Fatal("expected error for out-of-bounds waypoint")
	}
	for i := range orig {
		if orig[i] != origSnapshot[i] {
			t.Fatalf("caller waypoints slice mutated on error at index %d: got %v want %v", i, orig[i], origSnapshot[i])
		}
	}

	okOrig := []domain.Point{{X: 20, Y: 40}, {X: 200, Y: 100}}
	okSnapshot := append([]domain.Point(nil), okOrig...)
	okAct := domain.Action{
		Kind:        domain.ActionDrag,
		TargetPoint: domain.Point{X: 10, Y: 10},
		EndPoint:    domain.Point{X: 300, Y: 150},
		Waypoints:   okOrig,
	}
	if err := mapActionCropToFull(&okAct, zt); err != nil {
		t.Fatalf("unexpected error mapping valid drag waypoints: %v", err)
	}
	for i := range okOrig {
		if okOrig[i] != okSnapshot[i] {
			t.Fatalf("caller waypoints slice mutated on success at index %d: got %v want %v", i, okOrig[i], okSnapshot[i])
		}
	}
}

func TestV093PlannerSawLiveCurrentFrameGuardsObservedTargetGrid(t *testing.T) {
	img := makeSolidTestJPEG(t, 128, 96, color.RGBA{R: 50, G: 120, B: 200, A: 255})
	win := domain.WindowIdentity{WindowID: "win-1", AppID: "com.test.app", Title: "App", Integrity: domain.IntegrityMedium, PID: 100}
	now := time.Now().UTC()

	// Case 1: ImagesInWire == 0 on prefix planner -> ObservedTargetGrid must NOT be attached.
	t.Run("zero_images_in_wire", func(t *testing.T) {
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{{
			EncodedJPEG:  img,
			CapturedAt:   now,
			ActiveWindow: win,
		}}}
		prop := &fakePrefixProposer{}
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{
					Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 40, Y: 40}, Summary: "click"},
				}, PrefixCallMeta{Target: mp.TargetKey(), ImagesInWire: 0}, nil
			}
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey(), ImagesInWire: 0}, nil
		}
		eng, err := NewEngine(Config{
			SessionID: "s-live-0", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: prop, Planner: mp,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := eng.Run(context.Background(), "t-live-0", "click once", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if len(prop.props) != 1 || prop.props[0].ObservedTargetGrid != "" || prop.props[0].ObservedAtUnixNano != 0 {
			t.Fatalf("expected empty ObservedTargetGrid when ImagesInWire=0, got grid=%q ts=%d", prop.props[0].ObservedTargetGrid, prop.props[0].ObservedAtUnixNano)
		}
	})

	// Case 2: ImagesInWire == 1 with live frame -> ObservedTargetGrid IS attached.
	t.Run("live_frame_in_wire", func(t *testing.T) {
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{{
			EncodedJPEG:  img,
			CapturedAt:   now,
			ActiveWindow: win,
		}}}
		prop := &fakePrefixProposer{}
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{
					Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 40, Y: 40}, Summary: "click"},
				}, PrefixCallMeta{Target: mp.TargetKey(), ImagesInWire: 1}, nil
			}
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey(), ImagesInWire: 1}, nil
		}
		eng, err := NewEngine(Config{
			SessionID: "s-live-1", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: prop, Planner: mp,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := eng.Run(context.Background(), "t-live-1", "click once", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if len(prop.props) != 1 || prop.props[0].ObservedTargetGrid == "" || prop.props[0].ObservedAtUnixNano != now.UnixNano() {
			t.Fatalf("expected ObservedTargetGrid attached for live frame, got grid=%q ts=%d", prop.props[0].ObservedTargetGrid, prop.props[0].ObservedAtUnixNano)
		}
	})

	// Case 3: Schema repair retry (planAttempt == 1 omits screenshot) -> ObservedTargetGrid must NOT be attached.
	t.Run("schema_retry_omits_screenshot", func(t *testing.T) {
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{{
			EncodedJPEG:  img,
			CapturedAt:   now,
			ActiveWindow: win,
		}}}
		prop := &fakePrefixProposer{}
		mp := &mockPrefixPlanner{}
		mp.onPlan = func(i int, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			switch i {
			case 0:
				// Missing action triggers inline schema repair retry.
				return PlanDecision{}, PrefixCallMeta{Target: mp.TargetKey(), ImagesInWire: 1}, nil
			case 1:
				return PlanDecision{
					Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 40, Y: 40}, Summary: "click"},
				}, PrefixCallMeta{Target: mp.TargetKey(), ImagesInWire: 0}, nil
			default:
				return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey(), ImagesInWire: 1}, nil
			}
		}
		eng, err := NewEngine(Config{
			SessionID: "s-live-retry", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: prop, Planner: mp,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := eng.Run(context.Background(), "t-live-retry", "click once", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if len(prop.props) != 1 || prop.props[0].ObservedTargetGrid != "" || prop.props[0].ObservedAtUnixNano != 0 {
			t.Fatalf("expected empty ObservedTargetGrid after screenshot-omitted schema retry, got grid=%q ts=%d", prop.props[0].ObservedTargetGrid, prop.props[0].ObservedAtUnixNano)
		}
	})
}

func TestV093RescaleNormalized1000MultiTileAndRotated(t *testing.T) {
	usePhys := domain.DesktopUsesPhysicalCoords(runtime.GOOS)
	boundsFor := func(t domain.DisplayTransform) domain.Rect {
		if usePhys {
			return t.PhysicalBounds
		}
		return t.LogicalBounds
	}

	// Multi-tile side-by-side layout: 1000x500 + 1000x500 encoded into 2000x500.
	tile1 := domain.DisplayTransform{
		DisplayID:      "d1",
		Authorized:     true,
		TileRect:       domain.Rect{X: 0, Y: 0, Width: 1000, Height: 500},
		CropRect:       domain.Rect{X: 0, Y: 0, Width: 1000, Height: 500},
		LogicalBounds:  domain.Rect{X: 0, Y: 0, Width: 1000, Height: 500},
		PhysicalBounds: domain.Rect{X: 0, Y: 0, Width: 1000, Height: 500},
		ScaleFactor:    1.0,
	}
	tile2 := domain.DisplayTransform{
		DisplayID:      "d2",
		Authorized:     true,
		TileRect:       domain.Rect{X: 1000, Y: 0, Width: 1000, Height: 500},
		CropRect:       domain.Rect{X: 0, Y: 0, Width: 1000, Height: 500},
		LogicalBounds:  domain.Rect{X: 1000, Y: 0, Width: 1000, Height: 500},
		PhysicalBounds: domain.Rect{X: 1000, Y: 0, Width: 1000, Height: 500},
		ScaleFactor:    1.0,
	}
	multiLayout := domain.CompositionLayout{
		TopologyRevision: 1,
		EncodedSize:      domain.Size{Width: 2000, Height: 500},
		Tiles:            []domain.DisplayTransform{tile1, tile2},
	}
	if err := multiLayout.Validate(); err != nil {
		t.Fatalf("multiLayout fixture invalid: %v", err)
	}
	origWPs := []domain.Point{{X: 250, Y: 500}}
	dec := PlanDecision{
		Action: &domain.Action{
			Kind:        domain.ActionDrag,
			TargetPoint: domain.Point{X: 750, Y: 500}, // px=1500, py=250 -> tile d2
			EndPoint:    domain.Point{X: 250, Y: 500}, // px=500, py=250 -> tile d1
			Waypoints:   origWPs,
		},
	}
	if err := rescaleNormalized1000Decision(&dec, PlanRequest{
		Observation: domain.ObservationSnapshot{Layout: multiLayout},
	}, nil); err != nil {
		t.Fatalf("unexpected multi-tile rescale error: %v", err)
	}
	if dec.Action.DisplayID != "d2" {
		t.Fatalf("expected DisplayID=d2 from TargetPoint mapping, got %q", dec.Action.DisplayID)
	}
	b2 := boundsFor(tile2)
	if math.Abs(dec.Action.TargetPoint.X-(b2.X+500)) > 1 || math.Abs(dec.Action.TargetPoint.Y-(b2.Y+250)) > 1 {
		t.Fatalf("unexpected multi-tile TargetPoint: %+v", dec.Action.TargetPoint)
	}
	if math.Abs(dec.Action.EndPoint.X-500) > 1 || math.Abs(dec.Action.EndPoint.Y-250) > 1 {
		t.Fatalf("unexpected multi-tile EndPoint: %+v", dec.Action.EndPoint)
	}
	if origWPs[0].X != 250 || dec.Action.Waypoints[0].X != 500 {
		t.Fatalf("expected fresh mapped waypoints without mutating original: orig=%v mapped=%v", origWPs, dec.Action.Waypoints)
	}

	// Single rotated tile (90 degrees).
	rotTile := domain.DisplayTransform{
		DisplayID:          "rot",
		Authorized:         true,
		UnrotatedPanelSize: domain.Size{Width: 1000, Height: 500},
		TileRect:           domain.Rect{X: 0, Y: 0, Width: 1000, Height: 500},
		CropRect:           domain.Rect{X: 0, Y: 0, Width: 1000, Height: 500},
		LogicalBounds:      domain.Rect{X: 0, Y: 0, Width: 500, Height: 1000},
		PhysicalBounds:     domain.Rect{X: 0, Y: 0, Width: 500, Height: 1000},
		ScaleFactor:        1.0,
		RotationDegrees:    90,
	}
	rotLayout := domain.CompositionLayout{
		TopologyRevision: 2,
		EncodedSize:      domain.Size{Width: 1000, Height: 500},
		Tiles:            []domain.DisplayTransform{rotTile},
	}
	rotDec := PlanDecision{
		Action: &domain.Action{
			Kind:        domain.ActionClick,
			TargetPoint: domain.Point{X: 200, Y: 200}, // px=200, py=100
		},
	}
	expectedMapped, err := rotLayout.MapModelPoint(domain.Point{X: 200, Y: 100})
	if err != nil {
		t.Fatalf("MapModelPoint fixture invalid: %v", err)
	}
	wantPt := expectedMapped.DesktopLogical
	if usePhys {
		wantPt = expectedMapped.DesktopPhysical
	}
	if err := rescaleNormalized1000Decision(&rotDec, PlanRequest{
		Observation: domain.ObservationSnapshot{Layout: rotLayout},
	}, nil); err != nil {
		t.Fatalf("unexpected rotated rescale error: %v", err)
	}
	if rotDec.Action.DisplayID != "rot" || rotDec.Action.TargetPoint != wantPt {
		t.Fatalf("rotated mapping mismatch: got disp=%q pt=%+v want disp=rot pt=%+v", rotDec.Action.DisplayID, rotDec.Action.TargetPoint, wantPt)
	}

	// Gap between two tiles must fail closed rather than leaving raw 0..1000 coords.
	gapTile1 := tile1
	gapTile1.TileRect = domain.Rect{X: 0, Y: 0, Width: 900, Height: 500}
	gapTile2 := tile2
	gapTile2.TileRect = domain.Rect{X: 1100, Y: 0, Width: 900, Height: 500}
	gapLayout := domain.CompositionLayout{
		TopologyRevision: 3,
		EncodedSize:      domain.Size{Width: 2000, Height: 500},
		Tiles:            []domain.DisplayTransform{gapTile1, gapTile2},
	}
	gapDec := PlanDecision{
		Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 500, Y: 500}},
	}
	if err := rescaleNormalized1000Decision(&gapDec, PlanRequest{
		Observation: domain.ObservationSnapshot{Layout: gapLayout},
	}, nil); err == nil {
		t.Fatal("expected gap point between tiles to fail closed with error")
	}
}

func TestV093CooldownRouterRemainingImageBytesAndWaitMotion(t *testing.T) {
	img := makeSolidTestJPEG(t, 64, 64, color.RGBA{R: 100, G: 100, B: 220, A: 255})
	motion := makeSolidTestJPEG(t, 64, 64, color.RGBA{R: 220, G: 100, B: 100, A: 255})
	imgB64 := base64EncodedBytes(int64(len(img)))
	motionB64 := base64EncodedBytes(int64(len(motion)))

	k1 := PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://a.test/v1", Model: "m1"}
	k2 := PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://b.test/v1", Model: "m2"}
	callerTurns := []PrefixTurn{{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "hist", ImageJPEG: img}}
	attempt1Budget := imgB64*2 + motionB64
	var sawFallbackReq PrefixPlanRequest
	r, err := NewCooldownRouter(CooldownRouterConfig{
		Primary: PlannerRoute{Key: k1, Planner: &fakePrefixPlanner{
			name: "p1", key: k1,
			planFn: func(context.Context, PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				return PlanDecision{}, PrefixCallMeta{WireImageBytes: attempt1Budget, ImagesInWire: 3, Target: k1}, &PlannerHTTPError{Provider: "openai", StatusCode: 503}
			},
		}},
		Fallbacks: []PlannerRoute{{Key: k2, Planner: &fakePrefixPlanner{
			name: "p2", key: k2,
			planFn: func(_ context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				sawFallbackReq = req
				return PlanDecision{Done: true}, PrefixCallMeta{Target: k2}, nil
			},
		}}},
		MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Budget covers attempt 1 (hist + live + motion) but NOT fallback (remBytes becomes -1).
	_, meta, err := r.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest: PlanRequest{
			Observation:    domain.ObservationSnapshot{EncodedJPEG: img},
			WaitMotionJPEG: motion,
		},
		PrefixTurns:            callerTurns,
		TargetKey:              k1,
		MaxRemainingImageBytes: attempt1Budget,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !sawFallbackReq.OmitScreenshot || len(sawFallbackReq.Observation.EncodedJPEG) != 0 || len(sawFallbackReq.WaitMotionJPEG) != 0 {
		t.Fatalf("expected fallback images cleared when budget exhausted, got omit=%t enc=%d wm=%d",
			sawFallbackReq.OmitScreenshot, len(sawFallbackReq.Observation.EncodedJPEG), len(sawFallbackReq.WaitMotionJPEG))
	}
	if sawFallbackReq.MaxRemainingImageBytes != -1 || meta.WireImageBytes != attempt1Budget {
		t.Fatalf("expected rem=-1 and WireImageBytes=%d, got rem=%d wire=%d", attempt1Budget, sawFallbackReq.MaxRemainingImageBytes, meta.WireImageBytes)
	}
	if len(callerTurns[0].ImageJPEG) == 0 {
		t.Fatal("CooldownRouter must not mutate caller PrefixTurns")
	}

	// Same-target retry strips cloned PrefixTurns without mutating caller turns.
	var retryTurnImgLen int
	rRetry, err := NewCooldownRouter(CooldownRouterConfig{
		Primary: PlannerRoute{Key: k1, Planner: &fakePrefixPlanner{
			name: "p1", key: k1,
			planFn: func(_ context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				if retryTurnImgLen == 0 && len(req.PrefixTurns) > 0 {
					retryTurnImgLen = -1
					return PlanDecision{}, PrefixCallMeta{WireImageBytes: imgB64, ImagesInWire: 1, Target: k1}, &PlannerHTTPError{Provider: "openai", StatusCode: 503}
				}
				retryTurnImgLen = len(req.PrefixTurns[0].ImageJPEG)
				if !req.OmitScreenshot {
					t.Error("expected OmitScreenshot=true on retry after budget exhausted")
				}
				return PlanDecision{Done: true}, PrefixCallMeta{Target: k1}, nil
			},
		}},
		MaxRetries: 1,
		Sleep:      func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := rRetry.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest:            PlanRequest{Observation: domain.ObservationSnapshot{EncodedJPEG: img}},
		PrefixTurns:            callerTurns,
		TargetKey:              k1,
		MaxRemainingImageBytes: imgB64 * 2,
	}); err != nil {
		t.Fatalf("retry test failed: %v", err)
	}
	if retryTurnImgLen != 0 || len(callerTurns[0].ImageJPEG) == 0 {
		t.Fatalf("expected retry PrefixTurns stripped without mutating caller: retryLen=%d callerLen=%d", retryTurnImgLen, len(callerTurns[0].ImageJPEG))
	}

	// Single-turn fallback accounts WaitMotionJPEG in ImagesInWire and WireImageBytes.
	singleOnly := &legacyOnlyTestPlanner{}
	rSingle, err := NewCooldownRouter(CooldownRouterConfig{
		Primary: PlannerRoute{Key: k1, Planner: singleOnly},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, sMeta, err := rSingle.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest: PlanRequest{
			Observation:    domain.ObservationSnapshot{EncodedJPEG: img},
			WaitMotionJPEG: motion,
		},
		TargetKey: k1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sMeta.ImagesInWire != 2 || sMeta.WireImageBytes != imgB64+motionB64 {
		t.Fatalf("expected single-turn WaitMotion accounting images=2 bytes=%d, got images=%d bytes=%d", imgB64+motionB64, sMeta.ImagesInWire, sMeta.WireImageBytes)
	}
}

type legacyOnlyTestPlanner struct{}

func (l *legacyOnlyTestPlanner) Name() string { return "legacy" }
func (l *legacyOnlyTestPlanner) Plan(context.Context, PlanRequest) (PlanDecision, error) {
	return PlanDecision{Done: true, Summary: "done"}, nil
}

func TestV093CompactIfNeededWithCountAndEngine413BudgetAndSingleTurnMetrics(t *testing.T) {
	img1 := makeSolidTestJPEG(t, 64, 64, color.RGBA{R: 10, G: 20, B: 200, A: 255})
	img2 := makeSolidTestJPEG(t, 64, 64, color.RGBA{R: 200, G: 20, B: 10, A: 255})

	mem := NewSharedPrefixMemory("sys", PrefixMemoryConfig{
		MaxInputTokens:      32768,
		MaxInPrefixImages:   2,
		MaxWirePayloadBytes: 900 * 1024,
		Protocol:            string(config.CustomProtocolOpenAI),
	})
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "g"}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 1, Text: "s1", ImageJPEG: img1}, false)
	if !mem.CompactIfNeededWithCount(2, len(img2), 64, 64, false) {
		t.Fatal("expected CompactIfNeededWithCount(2, ...) to strip stored image when 1+2 > MaxInPrefixImages(2)")
	}
	imgs, _ := mem.InPrefixImageStats()
	if imgs != 0 {
		t.Fatalf("expected 0 images remaining after CompactIfNeededWithCount(2, ...), got %d", imgs)
	}

	// Engine 413 retry MUST re-run enforceWireImageBudget even when stripped > 0.
	t.Run("engine_413_reruns_budget_after_strip", func(t *testing.T) {
		b64Img1 := base64EncodedBytes(int64(len(img1)))
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: img1, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
			{EncodedJPEG: img2, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T2", Integrity: domain.IntegrityMedium}},
		}}
		mp := &mockPrefixPlanner{}
		var retryOmit bool
		var retryEncLen int
		mp.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			switch i {
			case 0:
				return PlanDecision{
					Action: &domain.Action{Kind: domain.ActionClick, TargetPoint: domain.Point{X: 10, Y: 10}, Summary: "s1"},
				}, PrefixCallMeta{WireImageBytes: b64Img1, ImagesInWire: 1, Target: mp.TargetKey()}, nil
			case 1:
				// First turn-2 call hits 413 and consumes remaining byte budget.
				return PlanDecision{}, PrefixCallMeta{WireImageBytes: b64Img1 * 2, ImagesInWire: 2, Target: mp.TargetKey()}, ErrPayloadTooLarge
			case 2:
				// 413 retry after strip MUST omit screenshot because budget is exhausted.
				retryOmit = req.OmitScreenshot
				retryEncLen = len(req.Observation.EncodedJPEG)
				if req.MaxRemainingImageBytes != -1 {
					t.Errorf("expected MaxRemainingImageBytes=-1 on 413 retry, got %d", req.MaxRemainingImageBytes)
				}
				return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			default:
				return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{Target: mp.TargetKey()}, nil
			}
		}
		eng, err := NewEngine(Config{
			SessionID: "s-413-bud", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: mp,
			MaxImageBytesPerTask: b64Img1 * 3,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := eng.Run(context.Background(), "t-413-bud", "do work", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		if !retryOmit || retryEncLen != 0 {
			t.Fatalf("expected 413 retry to omit screenshot after budget exhausted, got omit=%t encLen=%d", retryOmit, retryEncLen)
		}
	})

	// P2-3: !usePrefix mode calls syncMetrics() so Metrics & Checkpoint carry image counts/bytes.
	t.Run("single_turn_sync_metrics", func(t *testing.T) {
		obs := &fakePrefixObserver{frames: []domain.ObservationSnapshot{
			{EncodedJPEG: img1, ActiveWindow: domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T1", Integrity: domain.IntegrityMedium}},
		}}
		eng, err := NewEngine(Config{
			SessionID: "s-single-m", ShareMode: domain.ShareFollowActive,
			Observer: obs, Proposer: &fakePrefixProposer{}, Planner: &legacyOnlyTestPlanner{},
			MaxImagesPerTask: 5,
			ConversationMode: config.PlannerConversationSingleTurn,
			ReflectMode:      config.PlannerReflectOff,
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := eng.Run(context.Background(), "t-single-m", "finish", 1)
		if err != nil || res.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", res.Status, err, res.Detail)
		}
		wantB64 := base64EncodedBytes(int64(len(img1)))
		if res.Metrics == nil || res.Metrics.UniqueImagesSent != 1 || res.Metrics.TotalImageBytesSent != wantB64 {
			t.Fatalf("single_turn metrics mismatch: got %+v want unique=1 bytes=%d", res.Metrics, wantB64)
		}
		if res.Checkpoint.UniqueImagesSent != 1 || res.Checkpoint.TotalImageBytesSent != wantB64 {
			t.Fatalf("single_turn checkpoint mismatch: got unique=%d bytes=%d", res.Checkpoint.UniqueImagesSent, res.Checkpoint.TotalImageBytesSent)
		}
	})

	// P2-2: UniqueImagesSent counts WaitMotionJPEG hash when transmitted (ImagesInWire >= 2).
	t.Run("wait_motion_unique_image_and_cache_known_prompt_tokens", func(t *testing.T) {
		var m EngineMetrics
		recordPrefixCallMeta(&m, PrefixCallMeta{PromptTokens: 1000, CachedReadTokens: 600, CacheUsageKnown: true})
		recordPrefixCallMeta(&m, PrefixCallMeta{PromptTokens: 500, CacheUsageKnown: false})
		if m.PromptTokens != 1500 || m.CacheKnownPromptTokens != 1000 || m.CacheCallsKnown != 1 {
			t.Fatalf("CacheKnownPromptTokens mismatch: %+v", m)
		}

		// Also verify Engine drops WaitMotionJPEG when MaxInPrefixImages=1, and counts unique
		// WaitMotionJPEG hash when transmitted (MaxInPrefixImages=2, ImagesInWire=2).
		img3 := makeSolidTestJPEG(t, 64, 64, color.RGBA{R: 15, G: 220, B: 45, A: 255})
		img4 := makeSolidTestJPEG(t, 64, 64, color.RGBA{R: 220, G: 220, B: 15, A: 255})
		mkWaitFrames := func() []domain.ObservationSnapshot {
			win := domain.WindowIdentity{WindowID: "w1", AppID: "app", Title: "T", Integrity: domain.IntegrityMedium}
			return []domain.ObservationSnapshot{
				{EncodedJPEG: img1, ActiveWindow: win},
				{EncodedJPEG: img2, ActiveWindow: win},
				{EncodedJPEG: img3, ActiveWindow: win},
				{EncodedJPEG: img4, ActiveWindow: win},
			}
		}

		// Sub-case A: MaxInPrefixImages=1 drops WaitMotionJPEG so primary image fits.
		mpDrop := &mockPrefixPlanner{}
		var sawSecondWaitMotionLen int
		mpDrop.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{
					Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 420, BaseRisk: domain.RiskL0ReadOnly, Summary: "wait"},
				}, PrefixCallMeta{ImagesInWire: 1, Target: mpDrop.TargetKey()}, nil
			}
			sawSecondWaitMotionLen = len(req.WaitMotionJPEG)
			if len(req.Observation.EncodedJPEG) == 0 {
				t.Error("expected primary screenshot kept when WaitMotionJPEG dropped")
			}
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{ImagesInWire: 1, Target: mpDrop.TargetKey()}, nil
		}
		engDrop, err := NewEngine(Config{
			SessionID: "s-wm-drop", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{frames: mkWaitFrames()}, Proposer: &fakePrefixProposer{}, Planner: mpDrop,
			MaxInPrefixImages:    1,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		if err != nil {
			t.Fatal(err)
		}
		resDrop, err := engDrop.Run(context.Background(), "t-wm-drop", "wait then finish", 1)
		if err != nil || resDrop.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", resDrop.Status, err, resDrop.Detail)
		}
		if sawSecondWaitMotionLen != 0 {
			t.Fatalf("expected WaitMotionJPEG dropped when MaxInPrefixImages=1, got %d bytes", sawSecondWaitMotionLen)
		}

		// Sub-case B: MaxInPrefixImages=2 sends WaitMotionJPEG and counts its unique hash.
		mpSend := &mockPrefixPlanner{}
		var sentWM bool
		mpSend.onPlan = func(i int, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			if i == 0 {
				return PlanDecision{
					Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 420, BaseRisk: domain.RiskL0ReadOnly, Summary: "wait"},
				}, PrefixCallMeta{ImagesInWire: 1, Target: mpSend.TargetKey()}, nil
			}
			if len(req.WaitMotionJPEG) > 0 {
				sentWM = true
				return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{ImagesInWire: 2, Target: mpSend.TargetKey()}, nil
			}
			return PlanDecision{Done: true, Summary: "done"}, PrefixCallMeta{ImagesInWire: 1, Target: mpSend.TargetKey()}, nil
		}
		engSend, err := NewEngine(Config{
			SessionID: "s-wm-send", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{frames: mkWaitFrames()}, Proposer: &fakePrefixProposer{}, Planner: mpSend,
			MaxInPrefixImages:    2,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		if err != nil {
			t.Fatal(err)
		}
		resSend, err := engSend.Run(context.Background(), "t-wm-send", "wait then finish", 1)
		if err != nil || resSend.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", resSend.Status, err, resSend.Detail)
		}
		if !sentWM {
			t.Fatal("expected WaitMotionJPEG to be generated and delivered when MaxInPrefixImages=2")
		}
		if resSend.Metrics == nil || resSend.Metrics.UniqueImagesSent != 3 {
			t.Fatalf("expected UniqueImagesSent=3 (img1 + post-wait frame + WaitMotionJPEG), got %+v", resSend.Metrics)
		}

		// Sub-case C: !usePrefix drops WaitMotionJPEG when MaxImagesPerTask would be exceeded.
		singleStep := 0
		singlePlanner := &callbackLegacyPlanner{fn: func(_ context.Context, req PlanRequest) (PlanDecision, error) {
			singleStep++
			if singleStep == 1 {
				return PlanDecision{
					Action: &domain.Action{Kind: domain.ActionWait, WaitMS: 420, BaseRisk: domain.RiskL0ReadOnly, Summary: "wait"},
				}, nil
			}
			if len(req.WaitMotionJPEG) != 0 {
				t.Errorf("expected single_turn WaitMotionJPEG dropped at MaxImagesPerTask=2, got %d bytes", len(req.WaitMotionJPEG))
			}
			return PlanDecision{Done: true, Summary: "done"}, nil
		}}
		engSingleCap, err := NewEngine(Config{
			SessionID: "s-wm-single", ShareMode: domain.ShareFollowActive,
			Observer: &fakePrefixObserver{frames: mkWaitFrames()}, Proposer: &fakePrefixProposer{}, Planner: singlePlanner,
			MaxImagesPerTask:     2,
			ConversationMode:     config.PlannerConversationSingleTurn,
			InterStepSettleDelay: -1, PostScrollSettleDelay: -1,
			ReflectMode: config.PlannerReflectOff,
		})
		if err != nil {
			t.Fatal(err)
		}
		resSingleCap, err := engSingleCap.Run(context.Background(), "t-wm-single", "wait then finish", 1)
		if err != nil || resSingleCap.Status != RunCompleted {
			t.Fatalf("status=%s err=%v detail=%s", resSingleCap.Status, err, resSingleCap.Detail)
		}
		if resSingleCap.Metrics == nil || resSingleCap.Metrics.UniqueImagesSent != 2 {
			t.Fatalf("expected single_turn UniqueImagesSent=2 after dropping WaitMotionJPEG, got %+v", resSingleCap.Metrics)
		}
	})
}

type callbackLegacyPlanner struct {
	fn func(context.Context, PlanRequest) (PlanDecision, error)
}

func (c *callbackLegacyPlanner) Name() string { return "callback_legacy" }
func (c *callbackLegacyPlanner) Plan(ctx context.Context, req PlanRequest) (PlanDecision, error) {
	return c.fn(ctx, req)
}
