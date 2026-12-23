package media

import (
	"image"
	"image/color"
	"testing"
)

func buildSparseDocumentPage(w, h, shiftY int, bg, fg color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	// Draw distinct non-periodic subtle text-like bands with L1 contrast strictly between 24 and 105
	// so primary threshold (105) finds 0 anchors and sparse threshold (24) activates.
	bands := []struct {
		y, h   int
		x0, x1 int
	}{
		{y: 42, h: 10, x0: 40, x1: 310},
		{y: 86, h: 6, x0: 45, x1: 280},
		{y: 128, h: 14, x0: 40, x1: 340},
		{y: 184, h: 8, x0: 50, x1: 300},
		{y: 236, h: 18, x0: 40, x1: 320},
		{y: 294, h: 7, x0: 45, x1: 330},
		{y: 342, h: 12, x0: 55, x1: 295},
	}
	for _, b := range bands {
		for y := b.y + shiftY; y < b.y+b.h+shiftY; y++ {
			if y < 0 || y >= h {
				continue
			}
			for x := b.x0; x < b.x1; x++ {
				if x >= 0 && x < w {
					img.SetRGBA(x, y, fg)
				}
			}
		}
	}
	return img
}

func TestV0715SparseLowContrastPageScrollVerification(t *testing.T) {
	// Light sparse page: bg (250,250,250) vs fg (228,228,228) -> RGB L1 = 66 (>24, <105).
	lightBG := color.RGBA{R: 250, G: 250, B: 250, A: 255}
	lightFG := color.RGBA{R: 228, G: 228, B: 228, A: 255}
	beforeLight := buildSparseDocumentPage(400, 420, 0, lightBG, lightFG)
	afterLightDown := buildSparseDocumentPage(400, 420, -34, lightBG, lightFG)

	res := VerifyScrollDirection(beforeLight, afterLightDown, 200, 210, 0, -1)
	if res.Status != ScrollVerified || res.BestLagPx > -30 || res.BestLagPx < -38 {
		t.Fatalf("light sparse page scroll down expected ScrollVerified ~-34px, got %+v", res)
	}

	// Reversed light sparse scroll MUST return ScrollReversed.
	resRev := VerifyScrollDirection(beforeLight, afterLightDown, 200, 210, 0, 1)
	if resRev.Status != ScrollReversed || resRev.BestLagPx >= 0 {
		t.Fatalf("light sparse reversed scroll must return ScrollReversed, got %+v", resRev)
	}

	// Static light sparse page MUST return ScrollNoDirectionalShift.
	resStatic := VerifyScrollDirection(beforeLight, beforeLight, 200, 210, 0, -1)
	if resStatic.Status != ScrollNoDirectionalShift {
		t.Fatalf("light sparse static page must return ScrollNoDirectionalShift, got %+v", resStatic)
	}

	// Dark sparse page: bg (20,20,24) vs fg (36,36,40) -> RGB L1 = 48 (>24, <105).
	darkBG := color.RGBA{R: 20, G: 20, B: 24, A: 255}
	darkFG := color.RGBA{R: 36, G: 36, B: 40, A: 255}
	beforeDark := buildSparseDocumentPage(400, 420, 0, darkBG, darkFG)
	afterDarkUp := buildSparseDocumentPage(400, 420, 28, darkBG, darkFG)

	resDark := VerifyScrollDirection(beforeDark, afterDarkUp, 200, 210, 0, 1)
	if resDark.Status != ScrollVerified || resDark.BestLagPx < 24 || resDark.BestLagPx > 32 {
		t.Fatalf("dark sparse page scroll up expected ScrollVerified ~+28px, got %+v", resDark)
	}

	// Pure blank page remains ScrollInconclusiveLowContrast.
	blank := image.NewRGBA(image.Rect(0, 0, 400, 420))
	for y := 0; y < 420; y++ {
		for x := 0; x < 400; x++ {
			blank.SetRGBA(x, y, lightBG)
		}
	}
	resBlank := VerifyScrollDirection(blank, blank, 200, 210, 0, -1)
	if resBlank.Status != ScrollInconclusiveLowContrast {
		t.Fatalf("blank page must stay ScrollInconclusiveLowContrast, got %+v", resBlank)
	}
}
