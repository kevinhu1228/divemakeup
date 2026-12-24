package observe

import (
	"image"
	"image/color"
	"testing"
)

func makeSolidDXGITestFrame(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestDXGIFrameCacheTimeoutDeepCopyAndGuards(t *testing.T) {
	var cache dxgiFrameCache

	// 1. Empty cache returns miss.
	if got, ok := cache.getOnTimeout(100, 60); ok || got != nil {
		t.Fatalf("empty cache must miss on timeout, got ok=%v img=%v", ok, got)
	}

	// 2. Non-black frame stores a deep copy and returns a deep copy on timeout.
	src := makeSolidDXGITestFrame(100, 60, color.RGBA{R: 120, G: 140, B: 160, A: 255})
	if !cache.store(src) {
		t.Fatal("non-black frame must be accepted into cache")
	}
	// Mutating caller's source image must NOT mutate cached frame.
	src.SetRGBA(50, 30, color.RGBA{R: 10, G: 20, B: 30, A: 255})

	hit1, ok := cache.getOnTimeout(100, 60)
	if !ok || hit1 == nil {
		t.Fatal("expected cache hit on matching dimensions")
	}
	if hit1 == src || hit1 == cache.lastFrame {
		t.Fatal("getOnTimeout must return an owned deep copy")
	}
	if got := hit1.RGBAAt(50, 30); got != (color.RGBA{R: 120, G: 140, B: 160, A: 255}) {
		t.Fatalf("cached pixel mutated via source: got %+v", got)
	}

	// Mutating returned timeout copy must NOT mutate cache for subsequent timeouts.
	hit1.SetRGBA(50, 30, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	hit2, ok := cache.getOnTimeout(100, 60)
	if !ok || hit2 == nil {
		t.Fatal("expected second cache hit on matching dimensions")
	}
	if hit2 == hit1 {
		t.Fatal("consecutive timeout hits must return distinct deep copies")
	}
	if got := hit2.RGBAAt(50, 30); got != (color.RGBA{R: 120, G: 140, B: 160, A: 255}) {
		t.Fatalf("cached pixel mutated via returned copy: got %+v", got)
	}

	// 3. All-black frame must NEVER be written to cache (and clears prior frame so #30 fallback stays intact).
	black := makeSolidDXGITestFrame(100, 60, color.RGBA{R: 0, G: 1, B: 2, A: 255})
	if cache.store(black) {
		t.Fatal("all-black frame must NOT be cached")
	}
	if cache.lastFrame != nil {
		t.Fatal("all-black frame must clear prior cache entry")
	}
	if got, ok := cache.getOnTimeout(100, 60); ok || got != nil {
		t.Fatalf("timeout after all-black frame must miss, got ok=%v img=%v", ok, got)
	}

	// 4. Dimension mismatch clears cache and returns miss.
	if !cache.store(makeSolidDXGITestFrame(100, 60, color.RGBA{R: 80, G: 90, B: 100, A: 255})) {
		t.Fatal("expected store success")
	}
	if got, ok := cache.getOnTimeout(120, 60); ok || got != nil {
		t.Fatalf("dimension mismatch must miss, got ok=%v img=%v", ok, got)
	}
	if cache.lastFrame != nil {
		t.Fatal("dimension mismatch must clear lastFrame")
	}

	// 5. Invalid expected dims and explicit clear() clear cache.
	if !cache.store(makeSolidDXGITestFrame(100, 60, color.RGBA{R: 80, G: 90, B: 100, A: 255})) {
		t.Fatal("expected store success")
	}
	if got, ok := cache.getOnTimeout(0, 60); ok || got != nil {
		t.Fatalf("non-positive expectedW must miss, got ok=%v img=%v", ok, got)
	}
	if cache.lastFrame != nil {
		t.Fatal("invalid expectedW must clear lastFrame")
	}

	if !cache.store(makeSolidDXGITestFrame(100, 60, color.RGBA{R: 80, G: 90, B: 100, A: 255})) {
		t.Fatal("expected store success")
	}
	cache.clear()
	if got, ok := cache.getOnTimeout(100, 60); ok || got != nil {
		t.Fatalf("cleared cache must miss, got ok=%v img=%v", ok, got)
	}
}

func TestDXGIFrameCacheClearedBeforeFallibleProcessingNoStaleResurrection(t *testing.T) {
	var cache dxgiFrameCache
	if !cache.store(makeSolidDXGITestFrame(100, 60, color.RGBA{R: 90, G: 110, B: 130, A: 255})) {
		t.Fatal("expected initial valid frame cached")
	}
	if got, ok := cache.getOnTimeout(100, 60); !ok || got == nil {
		t.Fatal("expected cache hit before new frame arrives")
	}
	// AcquireNextFrame returned hrOK && desktopRes != 0 -> immediately invalidate prior cached frame.
	cache.clear()
	// Subsequent format/copy processing failed (no cache.store call) -> GDI fallback returned that turn.
	// Next WAIT_TIMEOUT MUST miss instead of resurrecting the stale pre-change frame.
	if got, ok := cache.getOnTimeout(100, 60); ok || got != nil {
		t.Fatalf("stale frame resurrected on timeout after failed read: ok=%v img=%v", ok, got)
	}
}
