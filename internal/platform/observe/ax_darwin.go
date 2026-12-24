//go:build darwin

package observe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	darwinAppServicesPath = "/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices"
	kAXValueCGPointType   = 1
	kAXValueCGSizeType    = 2
	axMaxDepth            = 5
	axWebMaxDepth         = 12
	axMaxVisits           = 260
	axMaxElements         = 96
)

var (
	darwinAXOnce            sync.Once
	darwinAXLoadErr         error
	axIsProcessTrusted      func() bool
	axCreateApplication     func(pid int32) uintptr
	axSetMessagingTimeout   func(element uintptr, timeoutInSeconds float32) int32
	axCopyAttributeValue    func(element uintptr, attribute uintptr, value *uintptr) int32
	axCopyElementAtPosition func(application uintptr, x float32, y float32, element *uintptr) int32
	axValueGetValue         func(value uintptr, valueType int32, valuePtr unsafe.Pointer) bool
	darwinAXCFRelease       func(cf uintptr)
	darwinAXCFArrayCount    func(arr uintptr) int64
	darwinAXCFArrayAt       func(arr uintptr, idx int64) uintptr
	darwinAXCFStrCreate     func(alloc uintptr, cstr *byte, encoding uint32) uintptr
	darwinAXCFStrGetCStr    func(str uintptr, buf *byte, maxLen int64, encoding uint32) bool
	darwinAXCFGetTypeID     func(cf uintptr) uintptr
	darwinAXCFBoolTypeID    func() uintptr
	darwinAXCFBoolValue     func(b uintptr) bool
	darwinAXCFNumTypeID     func() uintptr
	darwinAXCFNumValue      func(num uintptr, numType int32, valuePtr unsafe.Pointer) bool
)

func loadDarwinAX() error {
	darwinAXOnce.Do(func() {
		lib, err := purego.Dlopen(darwinAppServicesPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinAXLoadErr = err
			return
		}
		cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinAXLoadErr = err
			return
		}
		darwinAXLoadErr = errors.Join(
			registerLibFuncSafe(&axIsProcessTrusted, lib, "AXIsProcessTrusted"),
			registerLibFuncSafe(&axCreateApplication, lib, "AXUIElementCreateApplication"),
			registerLibFuncSafe(&axSetMessagingTimeout, lib, "AXUIElementSetMessagingTimeout"),
			registerLibFuncSafe(&axCopyAttributeValue, lib, "AXUIElementCopyAttributeValue"),
			registerLibFuncSafe(&axCopyElementAtPosition, lib, "AXUIElementCopyElementAtPosition"),
			registerLibFuncSafe(&axValueGetValue, lib, "AXValueGetValue"),
			registerLibFuncSafe(&darwinAXCFRelease, cfLib, "CFRelease"),
			registerLibFuncSafe(&darwinAXCFArrayCount, cfLib, "CFArrayGetCount"),
			registerLibFuncSafe(&darwinAXCFArrayAt, cfLib, "CFArrayGetValueAtIndex"),
			registerLibFuncSafe(&darwinAXCFStrCreate, cfLib, "CFStringCreateWithCString"),
			registerLibFuncSafe(&darwinAXCFStrGetCStr, cfLib, "CFStringGetCString"),
			registerLibFuncSafe(&darwinAXCFGetTypeID, cfLib, "CFGetTypeID"),
			registerLibFuncSafe(&darwinAXCFBoolTypeID, cfLib, "CFBooleanGetTypeID"),
			registerLibFuncSafe(&darwinAXCFBoolValue, cfLib, "CFBooleanGetValue"),
			registerLibFuncSafe(&darwinAXCFNumTypeID, cfLib, "CFNumberGetTypeID"),
			registerLibFuncSafe(&darwinAXCFNumValue, cfLib, "CFNumberGetValue"),
		)
	})
	return darwinAXLoadErr
}

// IsAccessibilityTrusted checks macOS Accessibility TCC status read-only (never triggers a prompt in M1; ADR-0005).
func IsAccessibilityTrusted() bool {
	if err := loadDarwinAX(); err != nil || axIsProcessTrusted == nil {
		return false
	}
	return axIsProcessTrusted()
}

func makeCFString(s string) uintptr {
	b := append([]byte(s), 0)
	return darwinAXCFStrCreate(0, &b[0], kCFStringEncodingUTF8)
}

func isDarwinSecureEventInputActive() bool {
	if err := globalDarwinSyms.init(); err != nil || globalDarwinSyms.isSecureEventInputEnabled == nil {
		return true // fail-closed when secure-input state cannot be verified
	}
	return globalDarwinSyms.isSecureEventInputEnabled()
}

func readAXStringAttr(elem uintptr, attrName string) string {
	return readAXStringAttrBuf(elem, attrName, darwinMaxUTF8BufBytes)
}

func readAXStringAttrBuf(elem uintptr, attrName string, maxBufBytes int) string {
	if maxBufBytes <= 0 {
		maxBufBytes = darwinMaxUTF8BufBytes
	}
	attr := makeCFString(attrName)
	if attr == 0 {
		return ""
	}
	defer darwinAXCFRelease(attr)

	var val uintptr
	if axCopyAttributeValue(elem, attr, &val) != 0 || val == 0 {
		return ""
	}
	defer darwinAXCFRelease(val)

	buf := make([]byte, maxBufBytes)
	if darwinAXCFStrGetCStr(val, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) {
		for i, c := range buf {
			if c == 0 {
				return string(buf[:i])
			}
		}
	}
	return ""
}

func readAXBounds(elem uintptr) (domain.Rect, bool) {
	posAttr := makeCFString("AXPosition")
	sizeAttr := makeCFString("AXSize")
	if posAttr == 0 || sizeAttr == 0 {
		if posAttr != 0 {
			darwinAXCFRelease(posAttr)
		}
		if sizeAttr != 0 {
			darwinAXCFRelease(sizeAttr)
		}
		return domain.Rect{}, false
	}
	defer darwinAXCFRelease(posAttr)
	defer darwinAXCFRelease(sizeAttr)

	var posVal, sizeVal uintptr
	if axCopyAttributeValue(elem, posAttr, &posVal) != 0 || posVal == 0 {
		return domain.Rect{}, false
	}
	defer darwinAXCFRelease(posVal)
	if axCopyAttributeValue(elem, sizeAttr, &sizeVal) != 0 || sizeVal == 0 {
		return domain.Rect{}, false
	}
	defer darwinAXCFRelease(sizeVal)

	var pt cgPoint
	var sz cgSize
	if !axValueGetValue(posVal, kAXValueCGPointType, unsafe.Pointer(&pt)) {
		return domain.Rect{}, false
	}
	if !axValueGetValue(sizeVal, kAXValueCGSizeType, unsafe.Pointer(&sz)) {
		return domain.Rect{}, false
	}
	r := domain.Rect{X: pt.X, Y: pt.Y, Width: sz.Width, Height: sz.Height}
	return r, r.Valid()
}

func isSensitiveAXRole(role string) bool {
	lower := strings.ToLower(strings.TrimSpace(role))
	return lower == "axsecuretextfield" || strings.Contains(lower, "password") || strings.Contains(lower, "secure")
}

func isToggleAXRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "axcheckbox", "axradiobutton":
		return true
	default:
		return false
	}
}

func readAXBoolAttr(elem uintptr, attrName string) (bool, bool) {
	if axCopyAttributeValue == nil || darwinAXCFGetTypeID == nil || darwinAXCFBoolTypeID == nil || darwinAXCFBoolValue == nil {
		return false, false
	}
	attr := makeCFString(attrName)
	if attr == 0 {
		return false, false
	}
	defer darwinAXCFRelease(attr)

	var val uintptr
	if axCopyAttributeValue(elem, attr, &val) != 0 || val == 0 {
		return false, false
	}
	defer darwinAXCFRelease(val)

	if darwinAXCFGetTypeID(val) != darwinAXCFBoolTypeID() {
		return false, false
	}
	return darwinAXCFBoolValue(val), true
}

// readAXCheckedAttr reads boolean/integer AXValue strictly for checkbox/switch/radio controls.
// It NEVER reads AXValue on text fields or secure/password controls.
func readAXCheckedAttr(elem uintptr, role string) *bool {
	if !isToggleAXRole(role) || isSensitiveAXRole(role) || axCopyAttributeValue == nil || darwinAXCFGetTypeID == nil {
		return nil
	}
	attr := makeCFString("AXValue")
	if attr == 0 {
		return nil
	}
	defer darwinAXCFRelease(attr)

	var val uintptr
	if axCopyAttributeValue(elem, attr, &val) != 0 || val == 0 {
		return nil
	}
	defer darwinAXCFRelease(val)

	tid := darwinAXCFGetTypeID(val)
	if darwinAXCFBoolTypeID != nil && darwinAXCFBoolValue != nil && tid == darwinAXCFBoolTypeID() {
		v := darwinAXCFBoolValue(val)
		return &v
	}
	if darwinAXCFNumTypeID != nil && darwinAXCFNumValue != nil && tid == darwinAXCFNumTypeID() {
		var num int64
		const kCFNumberSInt64Type int32 = 4
		if darwinAXCFNumValue(val, kCFNumberSInt64Type, unsafe.Pointer(&num)) {
			if num == 0 {
				v := false
				return &v
			}
			if num == 1 {
				v := true
				return &v
			}
		}
	}
	return nil
}

// SnapshotUIElements probes the foreground macOS application via read-only AXUIElement with
// mandatory AXUIElementSetMessagingTimeout (0.35s) inside a bounded worker (ADR-0005).
// Password/secure fields are flagged sensitive and text values (AXValue) are NEVER read.
func SnapshotUIElements(ctx context.Context, runner *BoundedAXRunner, pid int) (AXSnapshot, error) {
	if err := loadDarwinAX(); err != nil {
		return AXSnapshot{}, err
	}
	if !IsAccessibilityTrusted() {
		return AXSnapshot{}, ErrAccessibilityNotGranted
	}
	if pid <= 0 || pid == os.Getpid() {
		return AXSnapshot{PID: pid, CapturedAt: time.Now()}, nil
	}
	if runner == nil {
		runner = NewBoundedAXRunner(2, 400*time.Millisecond)
	}
	return runner.Run(ctx, func() (AXSnapshot, error) {
		app := axCreateApplication(int32(pid))
		if app == 0 {
			return AXSnapshot{PID: pid, CapturedAt: time.Now()}, nil
		}
		defer darwinAXCFRelease(app)
		// Enforce OS-level Mach IPC messaging timeout so hung apps cannot freeze this thread.
		_ = axSetMessagingTimeout(app, 0.35)

		snap := AXSnapshot{
			PID:        pid,
			CapturedAt: time.Now(),
			Elements:   make([]UIElement, 0, 32),
		}

		winAttr := makeCFString("AXFocusedWindow")
		if winAttr == 0 {
			return snap, nil
		}
		defer darwinAXCFRelease(winAttr)

		var rootWin uintptr
		if axCopyAttributeValue(app, winAttr, &rootWin) != 0 || rootWin == 0 {
			return snap, nil
		}
		defer darwinAXCFRelease(rootWin)

		childrenAttr := makeCFString("AXChildren")
		if childrenAttr == 0 {
			return snap, nil
		}
		defer darwinAXCFRelease(childrenAttr)

		rootBounds, rootBoundsValid := readAXBounds(rootWin)
		rawRootTitle := readAXStringAttr(rootWin, "AXTitle")
		rootSensitive := IsSensitiveAXContext("", rawRootTitle)
		secureInput := isDarwinSecureEventInputActive()
		visits := 0
		var sensitiveElems, webInteractive, chromeInteractive, otherElems []UIElement

		// Check AXFocusedUIElement directly so a focused password field deep in a complex page
		// is still flagged even if the bounded tree walk truncates before reaching it.
		// Only read focused element metadata & AXSelectedText when window is non-sensitive,
		// SecureEventInput is inactive, and the focused control itself is non-sensitive.
		if focusedAttr := makeCFString("AXFocusedUIElement"); focusedAttr != 0 {
			var focusedElem uintptr
			if axCopyAttributeValue(app, focusedAttr, &focusedElem) == 0 && focusedElem != 0 {
				fRole := readAXStringAttr(focusedElem, "AXRole")
				fSubrole := readAXStringAttr(focusedElem, "AXSubrole")
				fBounds, _ := readAXBounds(focusedElem)
				if isSensitiveAXRole(fRole) || isSensitiveAXRole(fSubrole) {
					effRole := fRole
					if isSensitiveAXRole(fSubrole) {
						effRole = fSubrole
					}
					sensitiveElems = append(sensitiveElems, UIElement{
						Role:      effRole,
						Bounds:    fBounds,
						Enabled:   false,
						Focused:   true,
						Sensitive: true,
					})
				} else if !rootSensitive && !secureInput {
					fName := readAXStringAttr(focusedElem, "AXTitle")
					if fName == "" {
						fName = readAXStringAttr(focusedElem, "AXDescription")
					}
					if !IsSensitiveAXContext(fRole, fName) && !IsSensitiveAXContext(fSubrole, fName) {
						snap.FocusedElement = &AXElement{
							ID:        fmt.Sprintf("ax-%d-focused", pid),
							Role:      fRole,
							Name:      SanitizeAXLabelWithLimit(fName, MaxAXNameRunes),
							Bounds:    fBounds,
							Enabled:   true,
							Focused:   true,
							Sensitive: false,
						}
						if rawSel := readAXStringAttrBuf(focusedElem, "AXSelectedText", 4096); rawSel != "" {
							snap.SelectedText = SanitizeAXSelectedText(rawSel)
						}
					}
				}
				darwinAXCFRelease(focusedElem)
			}
			darwinAXCFRelease(focusedAttr)
		}

		var walk func(elem uintptr, depth, maxDepth int, inWeb bool, parentTitle string, ancestorSensitive bool)
		walk = func(elem uintptr, depth, maxDepth int, inWeb bool, parentTitle string, ancestorSensitive bool) {
			if visits >= axMaxVisits {
				snap.Truncated = true
				return
			}
			if depth > maxDepth {
				snap.Truncated = true
				return
			}
			visits++

			role := readAXStringAttr(elem, "AXRole")
			subrole := readAXStringAttr(elem, "AXSubrole")
			if isSensitiveAXRole(subrole) {
				role = subrole
			}
			nextInWeb := inWeb || isWebAreaAXRole(role)
			nextMaxDepth := maxDepth
			if nextInWeb || isDeepAXContainerRole(role) {
				nextMaxDepth = max(nextMaxDepth, axWebMaxDepth)
			}

			sensitive := ancestorSensitive || isSensitiveAXRole(role) || isSensitiveAXRole(subrole)
			rawName := ""
			if !sensitive {
				rawName = readAXStringAttr(elem, "AXTitle")
				if rawName == "" {
					rawName = readAXStringAttr(elem, "AXDescription")
				}
				if IsSensitiveAXContext(role, rawName) {
					sensitive = true
					rawName = ""
				}
			}
			cleanName := ""
			cleanParent := ""
			if !sensitive {
				cleanName = SanitizeAXLabelWithLimit(rawName, MaxAXNameRunes)
				cleanParent = parentTitle
			}
			interactive := isInteractiveAXRole(role)
			focused := false
			if sensitive || interactive {
				if f, ok := readAXBoolAttr(elem, "AXFocused"); ok {
					focused = f
				}
			}
			var checked *bool
			if !sensitive && isToggleAXRole(role) {
				checked = readAXCheckedAttr(elem, role)
			}
			if bounds, ok := readAXBounds(elem); ok {
				if sensitive || interactive || cleanName != "" {
					el := UIElement{
						Role:        role,
						Name:        cleanName,
						ParentTitle: cleanParent,
						Bounds:      bounds,
						Enabled:     !sensitive,
						Focused:     focused,
						Sensitive:   sensitive,
						Checked:     checked,
					}
					switch {
					case sensitive:
						sensitiveElems = append(sensitiveElems, el)
					case interactive && axBoundsVisibleInWindow(bounds, rootBounds, rootBoundsValid):
						if nextInWeb {
							webInteractive = append(webInteractive, el)
						} else {
							chromeInteractive = append(chromeInteractive, el)
						}
					case cleanName != "" || strings.Contains(strings.ToLower(role), "button"):
						otherElems = append(otherElems, el)
					}
				}
			}
			if sensitive || depth >= nextMaxDepth || visits >= axMaxVisits {
				if !sensitive {
					if visits >= axMaxVisits {
						snap.Truncated = true
					} else if depth >= nextMaxDepth {
						var childArr uintptr
						if axCopyAttributeValue(elem, childrenAttr, &childArr) == 0 && childArr != 0 {
							if darwinAXCFArrayCount(childArr) > 0 {
								snap.Truncated = true
							}
							darwinAXCFRelease(childArr)
						}
					}
				}
				return
			}
			nextParent := cleanParent
			if cleanName != "" {
				nextParent = SanitizeAXLabel(rawName)
			}
			var arr uintptr
			if axCopyAttributeValue(elem, childrenAttr, &arr) != 0 || arr == 0 {
				return
			}
			defer darwinAXCFRelease(arr)
			n := darwinAXCFArrayCount(arr)
			for i := int64(0); i < n; i++ {
				if visits >= axMaxVisits {
					snap.Truncated = true
					break
				}
				child := darwinAXCFArrayAt(arr, i)
				if child != 0 {
					walk(child, depth+1, nextMaxDepth, nextInWeb, nextParent, sensitive)
				}
			}
		}

		walk(rootWin, 0, axMaxDepth, false, "", false)
		merged, mergedTruncated := mergePrioritizedAXElements(pid, axMaxElements, sensitiveElems, webInteractive, chromeInteractive, otherElems)
		snap.Elements = merged
		if mergedTruncated {
			snap.Truncated = true
		}
		return snap, nil
	})
}
