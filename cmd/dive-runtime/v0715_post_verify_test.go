package main

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV0715SpinnerOnlyPatchTriggersResampleInsteadOfFalsePositive(t *testing.T) {
	// Use a 1024x768 frame matching real desktop proportions so a subtle 10x10 spinner tick
	// inside the click center does NOT trip the global 8x8 tile average delta.
	const w, h = 1024, 768
	const cx, cy = 512, 384
	baseFrame := makePostVerifyJPEG(t, w, h, nil)
	spinnerFrame := makePostVerifyJPEG(t, w, h, func(img *image.RGBA) {
		// Draw a 10x10 spinner ring (60 pixels, subtle luma shift >= 12) strictly within +-18px.
		for y := cy - 5; y < cy+5; y++ {
			for x := cx - 5; x < cx+5; x++ {
				if x == cx-5 || x == cx+4 || y == cy-5 || y == cy+4 {
					img.SetRGBA(x, y, color.RGBA{R: 205, G: 205, B: 215, A: 255})
				}
			}
		}
	})
	completedFrame := makePostVerifyJPEG(t, w, h, func(img *image.RGBA) {
		// Full button label/chrome update spanning > 18px from click center.
		for y := cy - 12; y < cy+12; y++ {
			for x := cx - 40; x < cx+40; x++ {
				img.SetRGBA(x, y, color.RGBA{R: 37, G: 99, B: 235, A: 255})
			}
		}
	})

	before := basePostVerifyObs(baseFrame)
	afterSpinner := basePostVerifyObs(spinnerFrame)
	afterDone := basePostVerifyObs(completedFrame)
	clickAct := domain.Action{
		Kind:        domain.ActionClick,
		TargetPoint: domain.Point{X: cx, Y: cy},
		BaseRisk:    domain.RiskL1LowImpact,
	}

	// 1. Direct verifier rejects tiny isolated spinner tick with postVerifyNoChangeDetail.
	if ok, reason := verifyClassicPostActionWithPolicy(before, afterSpinner, clickAct, true); ok || reason != postVerifyNoChangeDetail {
		t.Fatalf("tiny isolated spinner patch must return postVerifyNoChangeDetail, got ok=%v reason=%q", ok, reason)
	}

	// 2. runClassicPostVerifierEx performs resample and succeeds once the real button change lands.
	captures := 0
	pvRes := runClassicPostVerifierEx(
		context.Background(),
		before,
		afterSpinner,
		clickAct,
		nil,
		nil,
		func(context.Context) (domain.ObservationSnapshot, error) {
			captures++
			return afterDone, nil
		},
		time.Millisecond,
		time.Millisecond,
	)
	if captures != 1 || !pvRes.OK || pvRes.LatestSnapshot == nil {
		t.Fatalf("expected 1 resample completing OK after spinner resolved, got captures=%d pvRes=%+v", captures, pvRes)
	}

	// 3. If spinner is still the only change after resample, returns SoftUnchanged=true.
	pvStuck := runClassicPostVerifierEx(
		context.Background(),
		before,
		afterSpinner,
		clickAct,
		nil,
		nil,
		func(context.Context) (domain.ObservationSnapshot, error) {
			return afterSpinner, nil
		},
		time.Millisecond,
		time.Millisecond,
	)
	if pvStuck.OK || !pvStuck.SoftUnchanged {
		t.Fatalf("persistent spinner-only frame must return SoftUnchanged=true, got %+v", pvStuck)
	}

	// 4. Drag action is NOT treated as a click spinner tick.
	dragAct := domain.Action{
		Kind:        domain.ActionDrag,
		TargetPoint: domain.Point{X: cx, Y: cy},
		EndPoint:    domain.Point{X: cx + 10, Y: cy},
	}
	if ok, _ := verifyClassicPostActionWithPolicy(before, afterSpinner, dragAct, true); !ok {
		t.Fatal("non-click drag action must not be suppressed by spinner-only heuristic")
	}

	// 5. Additional pixels in surrounding [18..64px] button label ring -> real change, verifies true!
	spinnerPlusLabel := makePostVerifyJPEG(t, w, h, func(img *image.RGBA) {
		for y := cy - 5; y < cy+5; y++ {
			for x := cx - 5; x < cx+5; x++ {
				if x == cx-5 || x == cx+4 || y == cy-5 || y == cy+4 {
					img.SetRGBA(x, y, color.RGBA{R: 205, G: 205, B: 215, A: 255})
				}
			}
		}
		for y := cy - 2; y < cy+2; y++ {
			for x := cx + 22; x < cx+28; x++ {
				img.SetRGBA(x, y, color.RGBA{R: 180, G: 180, B: 190, A: 255})
			}
		}
	})
	if ok, _ := verifyClassicPostActionWithPolicy(before, basePostVerifyObs(spinnerPlusLabel), clickAct, true); !ok {
		t.Fatal("spinner accompanied by change in surrounding [18..64px] ring must verify true")
	}
}
