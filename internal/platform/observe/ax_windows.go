//go:build windows

package observe

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	winGWLStyle         = ^uintptr(15) // -16 (GWL_STYLE)
	winESPassword       = 0x0020
	winMaxChildElements = 96
)

var (
	procEnumChildWindowsPhase2 = modUser32Phase2.NewProc("EnumChildWindows")
	procGetParentPhase2        = modUser32Phase2.NewProc("GetParent")
	procGetClassNameWPhase2    = modUser32Phase2.NewProc("GetClassNameW")
	procGetWindowLongWPhase2   = modUser32Phase2.NewProc("GetWindowLongW")
	procIsWindowEnabledPhase2  = modUser32Phase2.NewProc("IsWindowEnabled")
	procGetGUIThreadInfoPhase2 = modUser32Phase2.NewProc("GetGUIThreadInfo")

	enumChildMu   sync.RWMutex
	enumChildID   atomic.Uintptr
	enumChildFns  = make(map[uintptr]func(hwnd uintptr) bool)
	enumChildProc = syscall.NewCallback(enumChildThunk)
)

func enumChildThunk(hwnd, lParam uintptr) uintptr {
	enumChildMu.RLock()
	fn := enumChildFns[lParam]
	enumChildMu.RUnlock()
	if fn != nil && !fn(hwnd) {
		return 0
	}
	return 1
}

func runEnumChildWindows(parent uintptr, fn func(hwnd uintptr) bool) {
	id := enumChildID.Add(1)
	if id == 0 {
		id = enumChildID.Add(1)
	}
	enumChildMu.Lock()
	enumChildFns[id] = fn
	enumChildMu.Unlock()
	defer func() {
		enumChildMu.Lock()
		delete(enumChildFns, id)
		enumChildMu.Unlock()
	}()
	_, _, _ = procEnumChildWindowsPhase2.Call(parent, enumChildProc, id)
}

type winGUIThreadInfo struct {
	cbSize        uint32
	flags         uint32
	hwndActive    uintptr
	hwndFocus     uintptr
	hwndCapture   uintptr
	hwndMenuOwner uintptr
	hwndMoveSize  uintptr
	hwndCaret     uintptr
	rcCaret       winRect
}

func focusedChildHWNDForRoot(targetRoot uintptr) uintptr {
	if targetRoot == 0 || procGetGUIThreadInfoPhase2.Find() != nil {
		return 0
	}
	tid, _, _ := procGetWindowThreadProcessId.Call(targetRoot, 0)
	if tid == 0 {
		return 0
	}
	var gti winGUIThreadInfo
	gti.cbSize = uint32(unsafe.Sizeof(gti))
	if ok, _, _ := procGetGUIThreadInfoPhase2.Call(tid, uintptr(unsafe.Pointer(&gti))); ok == 0 {
		return 0
	}
	return gti.hwndFocus
}

func isWindowsPasswordClass(cls string, style uintptr) bool {
	lower := strings.ToLower(strings.TrimSpace(cls))
	isEdit := strings.Contains(lower, "edit") || strings.Contains(lower, "richedit")
	if isEdit && (style&winESPassword) != 0 {
		return true
	}
	return strings.Contains(lower, "password") || strings.Contains(lower, "credential")
}

// IsAccessibilityTrusted returns true on Windows where read-only Win32/UIA observation requires no TCC grant.
func IsAccessibilityTrusted() bool {
	return true
}

// SnapshotUIElements enumerates visible non-cloaked child UI controls for pid using strictly read-only
// Win32 queries inside a bounded worker (ADR-0005). Password edit controls (ES_PASSWORD) are marked
// Sensitive=true and their text content is NEVER read.
func SnapshotUIElements(ctx context.Context, runner *BoundedAXRunner, pid int) (AXSnapshot, error) {
	if pid <= 0 {
		return AXSnapshot{PID: pid, CapturedAt: time.Now()}, nil
	}
	if runner == nil {
		runner = NewBoundedAXRunner(2, 400*time.Millisecond)
	}
	return runner.Run(ctx, func() (AXSnapshot, error) {
		snap := AXSnapshot{
			PID:        pid,
			CapturedAt: time.Now(),
			Elements:   make([]UIElement, 0, 32),
		}
		var targetRoot uintptr
		fg, _, _ := procGetForegroundWindow.Call()
		if fg != 0 && windowPID(fg) == pid && !IsWindowCloaked(fg) {
			targetRoot = fg
		} else {
			runEnumWindows(func(hwnd uintptr) bool {
				vis, _, _ := procIsWindowVisible.Call(hwnd)
				if vis == 0 || IsWindowCloaked(hwnd) {
					return true
				}
				if windowPID(hwnd) == pid {
					targetRoot = hwnd
					return false
				}
				return true
			})
		}
		if targetRoot == 0 {
			return snap, nil
		}
		focusedHWND := focusedChildHWNDForRoot(targetRoot)

		// Read root window title via already-bound read-only GetWindowTextW and propagate
		// ancestor sensitivity + secret-redacted ParentTitle to child controls (Codex P1-8).
		var rootTitleBuf [128]uint16
		_, _, _ = procGetWindowTextW.Call(targetRoot, uintptr(unsafe.Pointer(&rootTitleBuf[0])), uintptr(len(rootTitleBuf)))
		rawRootTitle := strings.TrimSpace(windows.UTF16ToString(rootTitleBuf[:]))
		rootSensitive := IsSensitiveAXContext("", rawRootTitle)
		parentTitle := ""
		if !rootSensitive {
			parentTitle = SanitizeAXLabel(rawRootTitle)
		}

		// Walk up nearest named intermediate ancestor via read-only GetParent (capped at 8 hops)
		// to populate container ParentTitle AND propagate intermediate sensitive containers (Pi Shard 2 P2-2).
		resolveNearestParent := func(child uintptr) (pTitle string, ancSensitive bool) {
			if rootSensitive {
				return "", true
			}
			cur := child
			for hop := 0; hop < 8; hop++ {
				p, _, _ := procGetParentPhase2.Call(cur)
				if p == 0 || p == cur {
					break
				}
				var pClsBuf [128]uint16
				pClsLen, _, _ := procGetClassNameWPhase2.Call(p, uintptr(unsafe.Pointer(&pClsBuf[0])), uintptr(len(pClsBuf)))
				pCls := ""
				if pClsLen > 0 {
					pCls = windows.UTF16ToString(pClsBuf[:pClsLen])
				}
				var pTitleBuf [128]uint16
				_, _, _ = procGetWindowTextW.Call(p, uintptr(unsafe.Pointer(&pTitleBuf[0])), uintptr(len(pTitleBuf)))
				rawP := strings.TrimSpace(windows.UTF16ToString(pTitleBuf[:]))
				if IsSensitiveAXContext(pCls, rawP) {
					return "", true
				}
				if pTitle == "" && rawP != "" {
					pTitle = SanitizeAXLabel(rawP)
				}
				if p == targetRoot {
					break
				}
				cur = p
			}
			if pTitle == "" {
				pTitle = parentTitle
			}
			return pTitle, false
		}

		// Populate non-sensitive FocusedElement metadata only when the desktop is not secure
		// and neither root, ancestor, nor focused control is sensitive/password-protected.
		// NOTE: Reading SelectedText on Windows via UIA TextPattern/ValuePattern requires
		// allowlisting ole32.dll/oleaut32.dll/UIAutomationCore.dll COM APIs in
		// scripts/check_readonly_ast.go (SendMessageW is forbidden), so SelectedText stays empty here.
		if focusedHWND != 0 && !rootSensitive {
			if secure, _ := isSecureInputDesktop(); !secure {
				var fRC winRect
				if ok, _, _ := procGetWindowRect.Call(focusedHWND, uintptr(unsafe.Pointer(&fRC))); ok != 0 && fRC.Right > fRC.Left && fRC.Bottom > fRC.Top {
					var fClsBuf [128]uint16
					fClsLen, _, _ := procGetClassNameWPhase2.Call(focusedHWND, uintptr(unsafe.Pointer(&fClsBuf[0])), uintptr(len(fClsBuf)))
					fCls := ""
					if fClsLen > 0 {
						fCls = windows.UTF16ToString(fClsBuf[:fClsLen])
					}
					fStyle, _, _ := procGetWindowLongWPhase2.Call(focusedHWND, winGWLStyle)
					fLowerCls := strings.ToLower(fCls)
					fIsEdit := strings.Contains(fLowerCls, "edit") || strings.Contains(fLowerCls, "richedit")
					fAncParent, fAncSensitive := resolveNearestParent(focusedHWND)
					if !fAncSensitive && !isWindowsPasswordClass(fCls, fStyle) {
						fName := ""
						fSensitive := false
						if !fIsEdit {
							var fTitleBuf [128]uint16
							_, _, _ = procGetWindowTextW.Call(focusedHWND, uintptr(unsafe.Pointer(&fTitleBuf[0])), uintptr(len(fTitleBuf)))
							rawFName := strings.TrimSpace(windows.UTF16ToString(fTitleBuf[:]))
							if IsSensitiveAXContext(fCls, rawFName) {
								fSensitive = true
							} else {
								fName = SanitizeAXLabelWithLimit(rawFName, MaxAXNameRunes)
							}
						}
						if !fSensitive {
							fEn, _, _ := procIsWindowEnabledPhase2.Call(focusedHWND)
							snap.FocusedElement = &AXElement{
								ID:          fmt.Sprintf("win-%x", uint64(focusedHWND)),
								Role:        fCls,
								Name:        fName,
								ParentTitle: fAncParent,
								Bounds: domain.Rect{
									X:      float64(fRC.Left),
									Y:      float64(fRC.Top),
									Width:  float64(fRC.Right - fRC.Left),
									Height: float64(fRC.Bottom - fRC.Top),
								},
								Enabled:   fEn != 0,
								Focused:   true,
								Sensitive: false,
							}
						}
					}
				}
			}
		}

		runEnumChildWindows(targetRoot, func(child uintptr) bool {
			if len(snap.Elements) >= winMaxChildElements {
				snap.Truncated = true
				return false
			}
			vis, _, _ := procIsWindowVisible.Call(child)
			if vis == 0 || IsWindowCloaked(child) {
				return true
			}
			var rc winRect
			if ok, _, _ := procGetWindowRect.Call(child, uintptr(unsafe.Pointer(&rc))); ok == 0 {
				return true
			}
			if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
				return true
			}
			var clsBuf [128]uint16
			clsLen, _, _ := procGetClassNameWPhase2.Call(child, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
			cls := ""
			if clsLen > 0 {
				cls = windows.UTF16ToString(clsBuf[:clsLen])
			}
			style, _, _ := procGetWindowLongWPhase2.Call(child, winGWLStyle)
			lowerCls := strings.ToLower(cls)
			isEdit := strings.Contains(lowerCls, "edit") || strings.Contains(lowerCls, "richedit")
			ancParent, ancSensitive := resolveNearestParent(child)
			sensitive := rootSensitive || ancSensitive || isWindowsPasswordClass(cls, style)

			name := ""
			elemParent := ""
			// Never read text inside edit/password controls or sensitive parent containers/windows.
			if !sensitive && !isEdit {
				var titleBuf [128]uint16
				_, _, _ = procGetWindowTextW.Call(child, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
				rawName := strings.TrimSpace(windows.UTF16ToString(titleBuf[:]))
				if IsSensitiveAXContext(cls, rawName) {
					sensitive = true
				} else {
					name = SanitizeAXLabelWithLimit(rawName, MaxAXNameRunes)
					elemParent = ancParent
				}
			}
			en, _, _ := procIsWindowEnabledPhase2.Call(child)
			snap.Elements = append(snap.Elements, UIElement{
				ID:          fmt.Sprintf("win-%x", uint64(child)),
				Role:        cls,
				Name:        name,
				ParentTitle: elemParent,
				Bounds: domain.Rect{
					X:      float64(rc.Left),
					Y:      float64(rc.Top),
					Width:  float64(rc.Right - rc.Left),
					Height: float64(rc.Bottom - rc.Top),
				},
				Enabled:   en != 0 && !sensitive,
				Focused:   focusedHWND != 0 && child == focusedHWND,
				Sensitive: sensitive,
			})
			return true
		})
		return snap, nil
	})
}
