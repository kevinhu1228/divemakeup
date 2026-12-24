package observe

import (
	"image"
	"strings"
)

const (
	winCaptureBackendAuto = "auto"
	winCaptureBackendGDI  = "gdi"
	winCaptureBackendDXGI = "dxgi"

	winBlackSampleCols      = 20
	winBlackSampleRows      = 12
	winBlackThreshold       = 2
	dxgiBlackLatchThreshold = 2
)

// normalizeWindowsCaptureBackend parses DIVE_WIN_CAPTURE_BACKEND ("auto", "gdi", or "dxgi").
// Any empty or unrecognized value defaults safely to "auto".
func normalizeWindowsCaptureBackend(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case winCaptureBackendGDI:
		return winCaptureBackendGDI
	case winCaptureBackendDXGI:
		return winCaptureBackendDXGI
	default:
		return winCaptureBackendAuto
	}
}

// isRGBAAllBlack grid-samples up to 20x12 pixels across img and returns true when img is nil,
// empty, or 100% of sampled pixels have R<=2 && G<=2 && B<=2.
func isRGBAAllBlack(img *image.RGBA) bool {
	if img == nil {
		return true
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return true
	}
	cols := min(winBlackSampleCols, w)
	rows := min(winBlackSampleRows, h)
	for ry := 0; ry < rows; ry++ {
		y := b.Min.Y + ((2*ry+1)*h)/(2*rows)
		for rx := 0; rx < cols; rx++ {
			x := b.Min.X + ((2*rx+1)*w)/(2*cols)
			off := img.PixOffset(x, y)
			if img.Pix[off] > winBlackThreshold ||
				img.Pix[off+1] > winBlackThreshold ||
				img.Pix[off+2] > winBlackThreshold {
				return false
			}
		}
	}
	return true
}

func shouldForceGDICapture(mode string, latched bool) bool {
	switch mode {
	case winCaptureBackendGDI:
		return true
	case winCaptureBackendDXGI:
		return false
	default:
		return latched
	}
}

func shouldTryGDIAfterDXGI(mode string, dxgiImg *image.RGBA) bool {
	return mode != winCaptureBackendDXGI && isRGBAAllBlack(dxgiImg)
}

func shouldAcceptGDIFallback(gdiImg *image.RGBA, gdiErr error) bool {
	return gdiErr == nil && gdiImg != nil && !isRGBAAllBlack(gdiImg)
}

func shouldFallbackToGDIOnDXGIError(mode string) bool {
	return mode != winCaptureBackendDXGI
}

// recordDXGIBlackHit increments the consecutive DXGI-black/GDI-non-black streak for key
// and latches fallback once dxgiBlackLatchThreshold consecutive hits are observed.
func recordDXGIBlackHit(streaks map[string]int, latched map[string]bool, key string) (int, bool) {
	streaks[key]++
	if streaks[key] >= dxgiBlackLatchThreshold {
		latched[key] = true
		return streaks[key], true
	}
	return streaks[key], false
}
