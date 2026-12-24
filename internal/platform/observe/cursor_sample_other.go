//go:build !windows && !darwin

package observe

import "github.com/web-casa/divemakeup/internal/domain"

func samplePlatformSystemCursor() (SystemCursorSample, bool) {
	return SystemCursorSample{}, false
}

func currentPlatformCursorPoint() (domain.Point, bool) {
	return domain.Point{}, false
}
