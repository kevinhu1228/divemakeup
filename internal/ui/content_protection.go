//go:build !qa_visible_for_blackbox

package ui

import (
	"runtime"
	"sync"

	"github.com/egoist/mygo"
)

// qaVisibleForBlackbox is strictly false in all default and release builds.
const qaVisibleForBlackbox = false

const maxWindowProtectionCacheEntries = 64

type windowProtectionLatch struct {
	mu    sync.Mutex
	state map[*mygo.Window]bool
}

func (l *windowProtectionLatch) shouldApply(w *mygo.Window, target bool) bool {
	if w == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.state == nil {
		l.state = make(map[*mygo.Window]bool)
	}
	if prev, ok := l.state[w]; ok && prev == target {
		return false
	}
	if _, exists := l.state[w]; !exists && len(l.state) >= maxWindowProtectionCacheEntries {
		clear(l.state)
	}
	l.state[w] = target
	return true
}

func (l *windowProtectionLatch) clearWindow(w *mygo.Window) {
	if w == nil {
		return
	}
	l.mu.Lock()
	delete(l.state, w)
	l.mu.Unlock()
}

var defaultWindowProtectionLatch windowProtectionLatch

// clearWindowProtectionCache drops cached protection state for a closed/recreated window.
func clearWindowProtectionCache(w *mygo.Window) {
	defaultWindowProtectionLatch.clearWindow(w)
}

// applyNormalWindowProtection configures content protection for normal user-facing windows
// (Control Center, Onboarding, LiveBar, IslandSheet/QuickInput, Sandbox, Replay):
//   - On macOS, Dive Makeup's own ScreenCaptureKit SCContentFilter already excludes Dive PIDs
//     separately from NSWindowSharingNone, while NSWindowSharingNone breaks macOS screen-sharing
//     demos and user/QA screenshots (Cmd+Shift+4). Therefore normal macOS windows stay visible
//     to external screen shares/screenshots when hideFromScreenShare == false, and enforce
//     SetContentProtection(true) whenever the user enables Privacy.HideWindowsFromScreenShare
//     ("Stealth mode").
//   - On Windows, normal windows enable WDA_EXCLUDEFROMCAPTURE when Stealth mode is active OR
//     when live capture is running so DXGI never captures Dive UI.
//   - A per-window state latch prevents redundant SetWindowDisplayAffinity calls that cause
//     layered HUD flicker on Windows 10 (DeskDive #274).
func applyNormalWindowProtection(w *mygo.Window, hideFromScreenShare bool, liveCaptureActive bool) {
	if w == nil {
		return
	}
	target := hideFromScreenShare || liveCaptureActive
	if runtime.GOOS == "darwin" {
		target = hideFromScreenShare
	}
	if !defaultWindowProtectionLatch.shouldApply(w, target) {
		return
	}
	w.SetContentProtection(target)
}

// applyOverlayWindowProtection configures content protection for transparent overlay windows.
// On macOS, SCContentFilter already excludes Dive PIDs natively; on Windows, overlays always
// enforce WDA_EXCLUDEFROMCAPTURE so DXGI never self-captures Dive annotations.
// A per-window state latch prevents redundant SetWindowDisplayAffinity calls (DeskDive #274).
func applyOverlayWindowProtection(w *mygo.Window, hideFromScreenShare bool) {
	if w == nil {
		return
	}
	target := true
	if runtime.GOOS == "darwin" {
		target = hideFromScreenShare
	}
	if !defaultWindowProtectionLatch.shouldApply(w, target) {
		return
	}
	w.SetContentProtection(target)
}
