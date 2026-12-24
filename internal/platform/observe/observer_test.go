package observe

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/privacy"
)

func TestJPEGNonBlackRatio(t *testing.T) {
	if got := JPEGNonBlackRatio(nil); got != 0 {
		t.Fatalf("JPEGNonBlackRatio(nil) = %v, want 0", got)
	}
	if got := JPEGNonBlackRatio([]byte("not-a-jpeg")); got != 0 {
		t.Fatalf("JPEGNonBlackRatio(invalid) = %v, want 0", got)
	}

	encodeSolid := func(c color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				img.SetRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatalf("jpeg.Encode: %v", err)
		}
		return buf.Bytes()
	}

	if got := JPEGNonBlackRatio(encodeSolid(color.RGBA{R: 0, G: 0, B: 0, A: 255})); got != 0 {
		t.Fatalf("JPEGNonBlackRatio(black) = %v, want 0", got)
	}
	if got := JPEGNonBlackRatio(encodeSolid(color.RGBA{R: 180, G: 200, B: 220, A: 255})); got < 0.99 {
		t.Fatalf("JPEGNonBlackRatio(bright) = %v, want >= 0.99", got)
	}
}

type mockPreparableBackend struct {
	mu               sync.Mutex
	prepared         bool
	prepareCalls     int
	displaysCalls    int
	prepareErr       error
	prepareStarted   chan struct{}
	releasePrepare   chan struct{}
	callOrder        []string
	lastPrepareRem   time.Duration
	negotiatedDispID string
	capturedIDs      []string
}

func (m *mockPreparableBackend) Name() string { return "mock-preparable" }

func (m *mockPreparableBackend) NeedsPrepare() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.prepared
}

func (m *mockPreparableBackend) PrepareCapture(ctx context.Context) error {
	m.mu.Lock()
	m.prepareCalls++
	m.callOrder = append(m.callOrder, "prepare")
	if dl, ok := ctx.Deadline(); ok {
		m.lastPrepareRem = time.Until(dl)
	}
	started := m.prepareStarted
	release := m.releasePrepare
	err := m.prepareErr
	m.mu.Unlock()

	if started != nil {
		select {
		case <-started:
		default:
			close(started)
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	m.mu.Lock()
	if err == nil {
		m.prepared = true
		if m.negotiatedDispID == "" {
			m.negotiatedDispID = "HDMI-A-1"
		}
	}
	m.mu.Unlock()
	return err
}

func (m *mockPreparableBackend) Displays(context.Context) ([]domain.DisplayInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.displaysCalls++
	m.callOrder = append(m.callOrder, "displays")
	id := "0"
	if m.prepared && m.negotiatedDispID != "" {
		id = m.negotiatedDispID
	}
	return []domain.DisplayInfo{
		{
			ID:             id,
			Name:           id,
			LogicalBounds:  domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
			PhysicalBounds: domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
			ScaleFactor:    1.0,
			IsPrimary:      true,
		},
	}, nil
}

func (m *mockPreparableBackend) ActiveWindow(context.Context, []int) (domain.WindowIdentity, *domain.WindowIdentity, error) {
	return domain.WindowIdentity{
		WindowID:  "wayland-desktop",
		AppID:     "wayland-compositor",
		Bounds:    domain.Rect{X: 0, Y: 0, Width: 1920, Height: 1080},
		Integrity: domain.IntegrityMedium,
	}, nil, nil
}

func (m *mockPreparableBackend) ActiveDisplayID(_ context.Context, displays []domain.DisplayInfo, _ domain.WindowIdentity) string {
	if len(displays) == 0 {
		return ""
	}
	return displays[0].ID
}

func (m *mockPreparableBackend) CaptureDisplays(_ context.Context, displays []domain.DisplayInfo, _ []int, _ []uint64, _ SensitiveClassifier) ([]privacy.RawDisplayFrame, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.capturedIDs = m.capturedIDs[:0]
	out := make([]privacy.RawDisplayFrame, 0, len(displays))
	for _, d := range displays {
		m.capturedIDs = append(m.capturedIDs, d.ID)
		img := image.NewRGBA(image.Rect(0, 0, 160, 90))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i] = 100
			img.Pix[i+1] = 120
			img.Pix[i+2] = 140
			img.Pix[i+3] = 255
		}
		out = append(out, privacy.RawDisplayFrame{
			Display:   d,
			Image:     img,
			Exclusion: privacy.ExclusionFallbackMasked,
		})
	}
	return out, nil
}

func (m *mockPreparableBackend) Close() error { return nil }

func TestObserverRunsPrepareBeforeDisplaysWithInteractiveTimeout(t *testing.T) {
	mb := &mockPreparableBackend{negotiatedDispID: "HDMI-A-1"}
	obs := newWithBackend(mb, Options{
		CaptureTimeout: 200 * time.Millisecond, // tight single-frame budget
	})
	defer obs.Close()

	// Parent ctx has generous timeout -> PrepareCapture must get ~45s, NOT 200ms or 4.5s.
	parentCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	snap, err := obs.Capture(parentCtx, ports.CaptureRequest{
		SessionID: "s-wl",
		Epoch:     1,
		ShareMode: domain.ShareFollowActive,
	})
	if err != nil {
		t.Fatalf("first Capture failed: %v", err)
	}

	mb.mu.Lock()
	order := append([]string(nil), mb.callOrder...)
	prepCalls := mb.prepareCalls
	prepRem := mb.lastPrepareRem
	capIDs := append([]string(nil), mb.capturedIDs...)
	mb.mu.Unlock()

	if prepCalls != 1 {
		t.Fatalf("PrepareCapture calls = %d, want 1", prepCalls)
	}
	if len(order) < 2 || order[0] != "prepare" || order[1] != "displays" {
		t.Fatalf("expected prepare before displays, got call order %v", order)
	}
	if prepRem <= 5*time.Second || prepRem > 46*time.Second {
		t.Fatalf("interactive PrepareCapture timeout remaining = %v, want (5s, 46s]", prepRem)
	}
	if len(capIDs) != 1 || capIDs[0] != "HDMI-A-1" {
		t.Fatalf("first capture display IDs = %v, want [HDMI-A-1]", capIDs)
	}
	if len(snap.Layout.Tiles) != 1 || snap.Layout.Tiles[0].DisplayID != "HDMI-A-1" {
		t.Fatalf("snapshot layout tiles = %+v, want DisplayID=HDMI-A-1", snap.Layout.Tiles)
	}

	// Second Capture must NOT re-run PrepareCapture once prepared.
	if _, err := obs.Capture(parentCtx, ports.CaptureRequest{
		SessionID: "s-wl",
		Epoch:     1,
		ShareMode: domain.ShareFollowActive,
	}); err != nil {
		t.Fatalf("second Capture failed: %v", err)
	}
	mb.mu.Lock()
	prepCalls = mb.prepareCalls
	mb.mu.Unlock()
	if prepCalls != 1 {
		t.Fatalf("PrepareCapture should not re-run after ready; calls = %d", prepCalls)
	}
}

func TestObserverPrepareFailureSkipsDisplaysAndCapsByParentDeadline(t *testing.T) {
	wantErr := errors.New("portal screencast canceled")
	mb := &mockPreparableBackend{prepareErr: wantErr}
	obs := newWithBackend(mb, Options{
		CaptureTimeout: 200 * time.Millisecond,
	})
	defer obs.Close()

	parentCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := obs.Capture(parentCtx, ports.CaptureRequest{
		SessionID: "s-wl-fail",
		Epoch:     1,
		ShareMode: domain.ShareFollowActive,
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}

	mb.mu.Lock()
	dispCalls := mb.displaysCalls
	prepRem := mb.lastPrepareRem
	mb.mu.Unlock()

	if dispCalls != 0 {
		t.Fatalf("Displays must not be called when PrepareCapture fails, got %d calls", dispCalls)
	}
	if prepRem <= 0 || prepRem > 2100*time.Millisecond {
		t.Fatalf("PrepareCapture deadline must be capped by parent ctx (2s), got %v", prepRem)
	}
}

func TestObserverProbePreparesBeforeDisplays(t *testing.T) {
	mb := &mockPreparableBackend{negotiatedDispID: "DP-1"}
	obs := newWithBackend(mb, Options{
		CaptureTimeout: 2 * time.Second,
	})
	defer obs.Close()

	rep := obs.Probe(context.Background(), "s-probe", 1)
	if rep.Err != "" {
		t.Fatalf("Probe failed: %s", rep.Err)
	}

	mb.mu.Lock()
	order := append([]string(nil), mb.callOrder...)
	mb.mu.Unlock()
	if len(order) < 2 || order[0] != "prepare" || order[1] != "displays" {
		t.Fatalf("Probe must call prepare before displays, got %v", order)
	}
	if len(rep.Displays) != 1 || rep.Displays[0].ID != "DP-1" {
		t.Fatalf("Probe displays = %+v, want negotiated display DP-1", rep.Displays)
	}
}

func TestObserverCloseDoesNotBlockOnInteractivePrepare(t *testing.T) {
	mb := &mockPreparableBackend{
		prepareStarted: make(chan struct{}),
		releasePrepare: make(chan struct{}),
	}
	obs := newWithBackend(mb, Options{
		CaptureTimeout: 2 * time.Second,
	})

	capDone := make(chan error, 1)
	go func() {
		_, err := obs.Capture(context.Background(), ports.CaptureRequest{
			SessionID: "s-close",
			Epoch:     1,
			ShareMode: domain.ShareFollowActive,
		})
		capDone <- err
	}()

	select {
	case <-mb.prepareStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("Capture did not enter PrepareCapture")
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- obs.Close()
	}()

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Close deadlocked/blocked while PrepareCapture was running")
	}

	close(mb.releasePrepare)
	select {
	case err := <-capDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected observer closed (context.Canceled) after Close, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Capture did not exit after PrepareCapture unblocked")
	}
}
