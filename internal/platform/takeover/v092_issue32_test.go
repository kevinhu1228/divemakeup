package takeover

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
)

func TestV092WindowsStrippedInjectedEventBoundaries(t *testing.T) {
	const (
		expectedTag uint64 = 0x51A7BEEF12345678
		wrongTag    uint64 = 0xDEADCAFE87654321
	)
	expectedDec := fmt.Sprintf("%d", expectedTag)
	expectedHex := fmt.Sprintf("%x", expectedTag)
	wrongDec := fmt.Sprintf("%d", wrongTag)
	wrongHex := fmt.Sprintf("%x", wrongTag)

	assertNoSecretLeak := func(t *testing.T, detail string) {
		t.Helper()
		lower := strings.ToLower(detail)
		for _, secret := range []string{expectedDec, expectedHex, wrongDec, wrongHex} {
			if strings.Contains(lower, secret) {
				t.Fatalf("takeover detail leaked sourceTag value: %q", detail)
			}
		}
	}

	var clockMu sync.Mutex
	now := time.Now()
	w := newWithRunner(&fakeRunner{}, Options{
		ExpectedSourceTag: expectedTag,
		NowFn: func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		},
	})
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	// 1. Armed + injected + !lowerILInjected + extraZero (sourceTag==0) MUST pass without takeover.
	w.SetAutomationActive(true)
	if sig, fired := w.processRawEvent(rawInputEvent{
		kind:      rawMouseWheel,
		sourceTag: 0,
		injected:  true,
		winFlags:  0x01,
		extraZero: true,
		detail:    "windows physical scroll wheel",
	}); fired {
		t.Fatalf("armed same-IL injected wheel with stripped ExtraInfo must not trigger takeover, got %+v", sig)
	}
	if sig, fired := w.processRawEvent(rawInputEvent{
		kind:      rawMouseClick,
		sourceTag: 0,
		injected:  true,
		winFlags:  0x01,
		extraZero: true,
		hasPoint:  true,
		point:     domain.Point{X: 123, Y: 456},
		detail:    "windows physical mouse click",
	}); fired {
		t.Fatalf("armed same-IL injected click with stripped ExtraInfo must not trigger takeover, got %+v", sig)
	}
	if w.IsMouseButtonHeld() {
		t.Fatal("exempted injected click must not mark physical mouse button held")
	}
	if sig, fired := w.processRawEvent(rawInputEvent{
		kind:      rawMouseButtonUp,
		sourceTag: 0,
		injected:  true,
		winFlags:  0x01,
		extraZero: true,
	}); fired {
		t.Fatalf("armed same-IL injected button up must not trigger takeover, got %+v", sig)
	}
	// 1b. Armed + same-IL injected + win32k 32-bit zero-extended dwExtraInfo (uint64(uint32(expectedTag))) MUST pass,
	// while mismatched 32-bit non-zero tag, lower-IL, or non-injected MUST reject.
	if sig, fired := w.processRawEvent(rawInputEvent{
		kind:      rawMouseClick,
		sourceTag: expectedTag & 0xFFFFFFFF,
		injected:  true,
		winFlags:  0x01,
		extraZero: false,
		hasPoint:  true,
		point:     domain.Point{X: 320, Y: 240},
		detail:    "windows physical mouse click",
	}); fired {
		t.Fatalf("armed same-IL injected click with win32k 32-bit truncated ExtraInfo must not trigger takeover, got %+v", sig)
	}
	if sig, fired := w.processRawEvent(rawInputEvent{
		kind:      rawMouseClick,
		sourceTag: wrongTag & 0xFFFFFFFF,
		injected:  true,
		winFlags:  0x01,
		extraZero: false,
		hasPoint:  true,
		point:     domain.Point{X: 320, Y: 240},
		detail:    "windows physical mouse click",
	}); !fired || sig.Reason != domain.RevokeHumanTakeover {
		t.Fatalf("armed injected click with wrong 32-bit ExtraInfo must trigger takeover, got fired=%v sig=%+v", fired, sig)
	}

	// 1c. Armed + same-IL injected + win32k 32-bit sign-extended dwExtraInfo MUST pass when bit 31 is set,
	// while mismatched low-32 or corrupted high-32 MUST reject.
	const signExtExpected uint64 = 0x51A7BEEF87654321
	wSign := newWithRunner(&fakeRunner{}, Options{ExpectedSourceTag: signExtExpected})
	wSign.SetAutomationActive(true)
	if sig, fired := wSign.processRawEvent(rawInputEvent{
		kind:      rawMouseClick,
		sourceTag: 0xFFFFFFFF87654321,
		injected:  true,
		winFlags:  0x01,
		extraZero: false,
		hasPoint:  true,
		point:     domain.Point{X: 320, Y: 240},
		detail:    "windows physical mouse click",
	}); fired {
		t.Fatalf("armed same-IL injected click with sign-extended 32-bit ExtraInfo must not trigger takeover, got %+v", sig)
	}
	if sig, fired := wSign.processRawEvent(rawInputEvent{
		kind:      rawMouseClick,
		sourceTag: 0xFFFFFFFF87654322,
		injected:  true,
		winFlags:  0x01,
		extraZero: false,
		hasPoint:  true,
		point:     domain.Point{X: 320, Y: 240},
		detail:    "windows physical mouse click",
	}); !fired || sig.Reason != domain.RevokeHumanTakeover {
		t.Fatalf("mismatched sign-extended 32-bit ExtraInfo must trigger takeover, got fired=%v sig=%+v", fired, sig)
	}
	if sig, fired := wSign.processRawEvent(rawInputEvent{
		kind:      rawMouseClick,
		sourceTag: 0xDEADBEEF87654321,
		injected:  true,
		winFlags:  0x01,
		extraZero: false,
		hasPoint:  true,
		point:     domain.Point{X: 320, Y: 240},
		detail:    "windows physical mouse click",
	}); !fired || sig.Reason != domain.RevokeHumanTakeover {
		t.Fatalf("corrupted high-32 ExtraInfo must trigger takeover, got fired=%v sig=%+v", fired, sig)
	}

	// Also exempted during post-automation grace window.
	w.SetAutomationActive(false)
	advance(200 * time.Millisecond)
	if sig, fired := w.processRawEvent(rawInputEvent{
		kind:      rawMouseWheel,
		sourceTag: 0,
		injected:  true,
		winFlags:  0x01,
		extraZero: true,
		detail:    "windows physical scroll wheel",
	}); fired {
		t.Fatalf("grace-window same-IL injected wheel must not trigger takeover, got %+v", sig)
	}

	// 2. Idle window (grace expired) MUST reject even injected + !lowerILInjected + extraZero.
	advance(1 * time.Second)
	sig, fired := w.processRawEvent(rawInputEvent{
		kind:      rawMouseWheel,
		sourceTag: 0,
		injected:  true,
		winFlags:  0x01,
		extraZero: true,
		detail:    "windows physical scroll wheel",
	})
	if !fired || sig.Reason != domain.RevokeHumanTakeover {
		t.Fatalf("idle injected wheel must trigger takeover, got fired=%v sig=%+v", fired, sig)
	}
	if !strings.Contains(sig.Detail, "flags=0x1") || !strings.Contains(sig.Detail, "extra=zero") || !strings.Contains(sig.Detail, "armed=false") {
		t.Fatalf("expected non-secret diagnostic flags in idle detail, got %q", sig.Detail)
	}
	assertNoSecretLeak(t, sig.Detail)

	// 3. Armed + lowerILInjected MUST reject (never trust lower-IL synthetic injection).
	w.SetAutomationActive(true)
	sig, fired = w.processRawEvent(rawInputEvent{
		kind:            rawMouseWheel,
		sourceTag:       0,
		injected:        true,
		lowerILInjected: true,
		winFlags:        0x03,
		extraZero:       true,
		detail:          "windows physical scroll wheel",
	})
	if !fired || sig.Reason != domain.RevokeHumanTakeover {
		t.Fatalf("lower-IL injected wheel must trigger takeover, got fired=%v sig=%+v", fired, sig)
	}
	if !strings.Contains(sig.Detail, "flags=0x3") || !strings.Contains(sig.Detail, "extra=zero") || !strings.Contains(sig.Detail, "armed=true") {
		t.Fatalf("expected non-secret diagnostic flags in lower-IL detail, got %q", sig.Detail)
	}
	assertNoSecretLeak(t, sig.Detail)

	// 4. Armed + non-zero wrong sourceTag MUST reject (both extraZero=false and inconsistent extraZero=true).
	for _, ez := range []bool{false, true} {
		sig, fired = w.processRawEvent(rawInputEvent{
			kind:      rawMouseWheel,
			sourceTag: wrongTag,
			injected:  true,
			winFlags:  0x01,
			extraZero: ez,
			detail:    "windows physical scroll wheel",
		})
		if !fired || sig.Reason != domain.RevokeHumanTakeover {
			t.Fatalf("wrong non-zero sourceTag (extraZero=%t) must trigger takeover, got fired=%v sig=%+v", ez, fired, sig)
		}
		assertNoSecretLeak(t, sig.Detail)
	}

	// Armed + physical (non-injected, extraZero) MUST still trigger takeover.
	sig, fired = w.processRawEvent(rawInputEvent{
		kind:      rawMouseWheel,
		sourceTag: 0,
		injected:  false,
		winFlags:  0x00,
		extraZero: true,
		detail:    "windows physical scroll wheel",
	})
	if !fired || sig.Reason != domain.RevokeHumanTakeover {
		t.Fatalf("physical non-injected wheel while armed must trigger takeover, got fired=%v sig=%+v", fired, sig)
	}
	if !strings.Contains(sig.Detail, "flags=0x0") || !strings.Contains(sig.Detail, "extra=zero") || !strings.Contains(sig.Detail, "armed=true") {
		t.Fatalf("expected non-secret diagnostic flags in physical detail, got %q", sig.Detail)
	}
	assertNoSecretLeak(t, sig.Detail)

	// 5. rawEscapeDown MUST NEVER be exempted (even armed + injected + !lowerILInjected + extraZero or matching tag).
	sig, fired = w.processRawEvent(rawInputEvent{
		kind:      rawEscapeDown,
		sourceTag: 0,
		injected:  true,
		winFlags:  0x10,
		extraZero: true,
		detail:    "windows Esc key",
	})
	if !fired || sig.Reason != domain.RevokeEscPause {
		t.Fatalf("rawEscapeDown with stripped injected flags must ALWAYS trigger RevokeEscPause, got fired=%v sig=%+v", fired, sig)
	}
	_, _ = w.processRawEvent(rawInputEvent{kind: rawEscapeUp})
	advance(2 * time.Second)
	sig, fired = w.processRawEvent(rawInputEvent{
		kind:      rawEscapeDown,
		sourceTag: expectedTag,
		injected:  true,
		winFlags:  0x10,
		extraZero: false,
		detail:    "windows Esc key",
	})
	if !fired || sig.Reason != domain.RevokeEscPause {
		t.Fatalf("rawEscapeDown with matching ExpectedSourceTag must ALWAYS trigger RevokeEscPause, got fired=%v sig=%+v", fired, sig)
	}

	// ExpectedSourceTag == 0 must fail closed even when armed + injected + extraZero.
	wZero := newWithRunner(&fakeRunner{}, Options{
		ExpectedSourceTag: 0,
	})
	wZero.SetAutomationActive(true)
	sig, fired = wZero.processRawEvent(rawInputEvent{
		kind:      rawMouseWheel,
		sourceTag: 0,
		injected:  true,
		winFlags:  0x01,
		extraZero: true,
		detail:    "windows physical scroll wheel",
	})
	if !fired || sig.Reason != domain.RevokeHumanTakeover {
		t.Fatalf("ExpectedSourceTag==0 must never exempt injected wheel, got fired=%v sig=%+v", fired, sig)
	}
	var _ ports.TakeoverSignal = sig
}
