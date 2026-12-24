//go:build darwin

package observe

import (
	"sync"

	"github.com/ebitengine/purego"

	"github.com/web-casa/divemakeup/internal/domain"
)

type darwinCursorSyms struct {
	once               sync.Once
	ok                 bool
	cgEventCreate      func(source uintptr) uintptr
	cgEventGetLocation func(event uintptr) cgPoint
	cfRelease          func(cf uintptr)
}

var darwinCursor darwinCursorSyms

func (s *darwinCursorSyms) init() bool {
	s.once.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY)
		if err != nil || cg == 0 {
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY)
		if err != nil || cf == 0 {
			return
		}
		purego.RegisterLibFunc(&s.cgEventCreate, cg, "CGEventCreate")
		purego.RegisterLibFunc(&s.cgEventGetLocation, cg, "CGEventGetLocation")
		purego.RegisterLibFunc(&s.cfRelease, cf, "CFRelease")
		s.ok = s.cgEventCreate != nil && s.cgEventGetLocation != nil && s.cfRelease != nil
	})
	return s.ok
}

func samplePlatformSystemCursor() (SystemCursorSample, bool) {
	pt, ok := currentPlatformCursorPoint()
	if !ok {
		return SystemCursorSample{}, false
	}
	return SystemCursorSample{
		Position: pt,
		Visible:  true,
		Shape:    "arrow",
	}, true
}

func currentPlatformCursorPoint() (domain.Point, bool) {
	if !darwinCursor.init() {
		return domain.Point{}, false
	}
	ev := darwinCursor.cgEventCreate(0)
	if ev == 0 {
		return domain.Point{}, false
	}
	defer darwinCursor.cfRelease(ev)
	pt := darwinCursor.cgEventGetLocation(ev)
	p := domain.Point{X: pt.X, Y: pt.Y}
	if !p.Valid() {
		return domain.Point{}, false
	}
	return p, true
}
