package observe

import (
	"image"
	"image/draw"
)

// dxgiFrameCache caches a deep copy of the last non-black DXGI frame so static desktop
// AcquireNextFrame timeouts (DXGI_ERROR_WAIT_TIMEOUT) stay on the DXGI backend instead of
// falling back to GDI BitBlt and causing cross-backend patch drift.
type dxgiFrameCache struct {
	lastFrame *image.RGBA
}

func cloneDXGIFrame(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	if b.Empty() {
		return nil
	}
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)
	return dst
}

// store caches a deep copy of img only when img is non-nil, non-empty, and non-black.
// All-black frames are never written to the cache (and clear any prior frame so #30 black
// fallback logic continues to trigger instead of returning a stale pre-black frame).
func (c *dxgiFrameCache) store(img *image.RGBA) bool {
	if c == nil {
		return false
	}
	if img == nil || img.Bounds().Empty() || isRGBAAllBlack(img) {
		c.lastFrame = nil
		return false
	}
	c.lastFrame = cloneDXGIFrame(img)
	return c.lastFrame != nil
}

// getOnTimeout returns a deep copy of lastFrame if present and matching expectedW x expectedH.
// Dimension mismatches clear lastFrame immediately and return (nil, false).
func (c *dxgiFrameCache) getOnTimeout(expectedW, expectedH int) (*image.RGBA, bool) {
	if c == nil || c.lastFrame == nil {
		return nil, false
	}
	b := c.lastFrame.Bounds()
	if expectedW <= 0 || expectedH <= 0 || b.Dx() != expectedW || b.Dy() != expectedH {
		c.lastFrame = nil
		return nil, false
	}
	return cloneDXGIFrame(c.lastFrame), true
}

func (c *dxgiFrameCache) clear() {
	if c == nil {
		return
	}
	c.lastFrame = nil
}

// onFrameAcquired classifies a successful AcquireNextFrame call using MSDN's
// DXGI_OUTDUPL_FRAME_INFO.LastPresentTime contract:
//   - lastPresentTime == 0: pointer-only update (desktop image did NOT change). Preserve
//     lastFrame and return a deep copy when warm (or nil when cold) with hasDesktopUpdate=false.
//   - lastPresentTime != 0: real desktop update arrived. Clear lastFrame immediately before
//     fallible texture mapping so a failed read + GDI fallback can never resurrect a stale frame.
func (c *dxgiFrameCache) onFrameAcquired(lastPresentTime int64, expectedW, expectedH int) (cached *image.RGBA, hasDesktopUpdate bool) {
	if lastPresentTime == 0 {
		img, ok := c.getOnTimeout(expectedW, expectedH)
		if ok {
			return img, false
		}
		return nil, false
	}
	c.clear()
	return nil, true
}
