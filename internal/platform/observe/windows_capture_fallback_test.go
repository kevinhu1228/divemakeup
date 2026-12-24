package observe

import (
	"errors"
	"image"
	"image/color"
	"testing"
)

func TestNormalizeWindowsCaptureBackend(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "auto"},
		{"auto", "auto"},
		{"  AUTO ", "auto"},
		{"gdi", "gdi"},
		{" GDI\n", "gdi"},
		{"dxgi", "dxgi"},
		{"DXGI", "dxgi"},
		{"unknown", "auto"},
	}
	for _, tc := range cases {
		if got := normalizeWindowsCaptureBackend(tc.in); got != tc.want {
			t.Fatalf("normalizeWindowsCaptureBackend(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsRGBAAllBlack(t *testing.T) {
	if !isRGBAAllBlack(nil) {
		t.Fatal("nil image must be treated as all-black")
	}
	if !isRGBAAllBlack(image.NewRGBA(image.Rect(0, 0, 0, 0))) {
		t.Fatal("empty image must be treated as all-black")
	}

	black := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for i := 0; i < len(black.Pix); i += 4 {
		black.Pix[i] = 2
		black.Pix[i+1] = 1
		black.Pix[i+2] = 0
		black.Pix[i+3] = 255
	}
	if !isRGBAAllBlack(black) {
		t.Fatal("image with RGB <= 2 everywhere must be detected as all-black")
	}

	// Non-zero pixel at center sample (offset image bounds included).
	bright := image.NewRGBA(image.Rect(10, 20, 650, 380))
	cx := 10 + 320
	cy := 20 + 180
	for y := cy - 30; y < cy+30; y++ {
		for x := cx - 30; x < cx+30; x++ {
			bright.SetRGBA(x, y, color.RGBA{R: 3, G: 0, B: 0, A: 255})
		}
	}
	if isRGBAAllBlack(bright) {
		t.Fatal("image with non-black region must NOT be detected as all-black")
	}

	// Tiny 1x1 non-black image.
	tiny := image.NewRGBA(image.Rect(0, 0, 1, 1))
	tiny.SetRGBA(0, 0, color.RGBA{R: 0, G: 0, B: 10, A: 255})
	if isRGBAAllBlack(tiny) {
		t.Fatal("1x1 non-black image must NOT be detected as all-black")
	}
}

func TestWindowsCaptureFallbackDecisions(t *testing.T) {
	black := image.NewRGBA(image.Rect(0, 0, 100, 100))
	bright := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for i := 0; i < len(bright.Pix); i += 4 {
		bright.Pix[i] = 200
		bright.Pix[i+1] = 180
		bright.Pix[i+2] = 160
		bright.Pix[i+3] = 255
	}

	if !shouldForceGDICapture("gdi", false) {
		t.Fatal("gdi mode must force GDI even when unlatched")
	}
	if shouldForceGDICapture("dxgi", true) {
		t.Fatal("dxgi mode must ignore latch")
	}
	if !shouldForceGDICapture("auto", true) {
		t.Fatal("auto mode must force GDI once latched")
	}
	if shouldForceGDICapture("auto", false) {
		t.Fatal("auto mode must try DXGI before latching")
	}

	if !shouldTryGDIAfterDXGI("auto", black) {
		t.Fatal("auto mode must try GDI when DXGI returns all-black image")
	}
	if shouldTryGDIAfterDXGI("auto", bright) {
		t.Fatal("auto mode must not try GDI when DXGI returns non-black image")
	}
	if shouldTryGDIAfterDXGI("dxgi", black) {
		t.Fatal("dxgi mode must not fall back to GDI on all-black image")
	}

	if !shouldAcceptGDIFallback(bright, nil) {
		t.Fatal("non-black GDI frame with nil error must be accepted")
	}
	if shouldAcceptGDIFallback(black, nil) {
		t.Fatal("all-black GDI frame must NOT trigger fallback latch")
	}
	if shouldAcceptGDIFallback(bright, errors.New("gdi failed")) {
		t.Fatal("GDI error must NOT trigger fallback latch")
	}
	if shouldAcceptGDIFallback(nil, nil) {
		t.Fatal("nil GDI image must NOT trigger fallback latch")
	}

	if !shouldFallbackToGDIOnDXGIError("auto") {
		t.Fatal("auto mode must allow GDI fallback on DXGI error")
	}
	if !shouldFallbackToGDIOnDXGIError("gdi") {
		t.Fatal("gdi mode must allow GDI fallback")
	}
	if shouldFallbackToGDIOnDXGIError("dxgi") {
		t.Fatal("dxgi mode must return DXGI error directly instead of falling back to GDI")
	}
}

func TestRecordDXGIBlackHitLatchThreshold(t *testing.T) {
	streaks := make(map[string]int)
	latched := make(map[string]bool)
	const key = `\\.\display1`

	n, isLatched := recordDXGIBlackHit(streaks, latched, key)
	if n != 1 || isLatched || latched[key] {
		t.Fatalf("first hit should not latch: n=%d isLatched=%v latched=%v", n, isLatched, latched[key])
	}

	// Simulate a non-black DXGI frame resetting the streak.
	delete(streaks, key)

	n, isLatched = recordDXGIBlackHit(streaks, latched, key)
	if n != 1 || isLatched || latched[key] {
		t.Fatalf("hit after reset should be streak=1 and not latch: n=%d isLatched=%v latched=%v", n, isLatched, latched[key])
	}

	n, isLatched = recordDXGIBlackHit(streaks, latched, key)
	if n != 2 || !isLatched || !latched[key] {
		t.Fatalf("second consecutive hit must latch: n=%d isLatched=%v latched=%v", n, isLatched, latched[key])
	}
}
