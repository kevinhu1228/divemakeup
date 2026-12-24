package observe

import (
	"context"
	"image"
	"image/color"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
)

func TestSleepWakeDetectorDeterministic(t *testing.T) {
	var wall, mono int64
	d := newSleepWakeDetector(10*time.Second, func() (int64, int64) {
		return wall, mono
	})

	// Initial sample sets baseline without firing.
	if d.Check() {
		t.Fatal("initial Check() must return false")
	}
	// Normal 1s tick.
	wall += int64(time.Second)
	mono += int64(time.Second)
	if d.Check() {
		t.Fatal("normal tick must not trigger wake")
	}
	// Drift exactly equal to threshold (10s) must not trigger (> 10s).
	wall += int64(11 * time.Second)
	mono += int64(1 * time.Second)
	if d.Check() {
		t.Fatal("drift equal to threshold must not trigger wake")
	}
	// Forward drift > 10s (wall +60s, mono +1s => +59s) triggers once.
	wall += int64(60 * time.Second)
	mono += int64(1 * time.Second)
	if !d.Check() {
		t.Fatal("expected wake trigger when wall-mono drift exceeds 10s")
	}
	// Following normal tick resets cleanly without double-firing.
	wall += int64(time.Second)
	mono += int64(time.Second)
	if d.Check() {
		t.Fatal("subsequent normal tick after wake must return false")
	}
	// Backward NTP jump must not trigger wake.
	wall -= int64(30 * time.Second)
	mono += int64(time.Second)
	if d.Check() {
		t.Fatal("backward wall clock jump must not trigger wake")
	}
}

type sleepWakeTestBackend struct {
	*fakeBackend
	resets atomic.Int32
}

func (b *sleepWakeTestBackend) ResetAfterSleepWake() {
	b.resets.Add(1)
}

func TestObserverSleepWakeCallsResetHookAndRefreshesDisplayRev(t *testing.T) {
	disp := domain.DisplayInfo{
		ID:             "disp-1",
		Name:           "Main",
		LogicalBounds:  domain.Rect{Width: 640, Height: 360},
		PhysicalBounds: domain.Rect{Width: 640, Height: 360},
		ScaleFactor:    1.0,
		IsPrimary:      true,
	}
	win := domain.WindowIdentity{
		WindowID:             "win-1",
		PID:                  42,
		ProcessStartUnixNano: 100,
		AppID:                "com.apple.Safari",
		Title:                "Home",
		Bounds:               domain.Rect{X: 10, Y: 10, Width: 300, Height: 200},
		Integrity:            domain.IntegrityMedium,
	}
	sb := &sleepWakeTestBackend{
		fakeBackend: &fakeBackend{
			displays:  []domain.DisplayInfo{disp},
			activeWin: win,
			frames:    map[string]*image.RGBA{"disp-1": solidRGBA(320, 180, color.RGBA{R: 40, G: 60, B: 80, A: 255})},
		},
	}

	var mu sync.Mutex
	var wall, mono int64
	obs := newWithBackend(sb, Options{CaptureTimeout: time.Second})
	obs.sleepWake = newSleepWakeDetector(10*time.Second, func() (int64, int64) {
		mu.Lock()
		defer mu.Unlock()
		return wall, mono
	})
	defer obs.Close()

	req := ports.CaptureRequest{SessionID: "s-wake", Epoch: 1, ShareMode: domain.ShareFollowActive}
	snap1, err := obs.Capture(context.Background(), req)
	if err != nil {
		t.Fatalf("first Capture failed: %v", err)
	}
	if sb.resets.Load() != 0 {
		t.Fatalf("unexpected reset before sleep/wake: %d", sb.resets.Load())
	}

	// Simulate 2-minute host sleep (wall +120s, mono +1s).
	mu.Lock()
	wall += int64(120 * time.Second)
	mono += int64(time.Second)
	mu.Unlock()

	snap2, err := obs.Capture(context.Background(), req)
	if err != nil {
		t.Fatalf("post-wake Capture failed: %v", err)
	}
	if sb.resets.Load() != 1 {
		t.Fatalf("expected ResetAfterSleepWake called once, got %d", sb.resets.Load())
	}
	if snap2.DisplayRevision <= snap1.DisplayRevision {
		t.Fatalf("expected DisplayRevision bumped on wake (%d -> %d)", snap1.DisplayRevision, snap2.DisplayRevision)
	}

	// Normal tick after wake must not trigger another reset.
	mu.Lock()
	wall += int64(time.Second)
	mono += int64(time.Second)
	mu.Unlock()
	if _, err := obs.Capture(context.Background(), req); err != nil {
		t.Fatalf("third Capture failed: %v", err)
	}
	if sb.resets.Load() != 1 {
		t.Fatalf("expected ResetAfterSleepWake count to remain 1, got %d", sb.resets.Load())
	}
}
