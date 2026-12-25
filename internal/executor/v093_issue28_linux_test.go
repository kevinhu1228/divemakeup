//go:build linux

package executor

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/web-casa/divemakeup/internal/domain"
)

type stubDeadlineBackend struct {
	mu             sync.Mutex
	keyDeadline    bool
	buttonReleased bool
	roundtripDL    bool
}

func (s *stubDeadlineBackend) name() string                                { return "stub-deadline" }
func (s *stubDeadlineBackend) moveAbs(context.Context, domain.Point) error { return nil }
func (s *stubDeadlineBackend) mouseButton(string, bool) error {
	s.mu.Lock()
	s.buttonReleased = true
	s.mu.Unlock()
	return nil
}
func (s *stubDeadlineBackend) scroll(float64, float64) error { return nil }
func (s *stubDeadlineBackend) keyPress(ctx context.Context, _ string, _ bool, _ uint32) error {
	_, ok := ctx.Deadline()
	s.mu.Lock()
	s.keyDeadline = ok
	s.mu.Unlock()
	return nil
}
func (s *stubDeadlineBackend) typeText(context.Context, string) error { return nil }
func (s *stubDeadlineBackend) roundtrip(ctx context.Context) error {
	_, ok := ctx.Deadline()
	s.mu.Lock()
	s.roundtripDL = ok
	s.mu.Unlock()
	return nil
}
func (s *stubDeadlineBackend) close() error { return nil }

func TestIssue28BReleaseWithNilBackendAndBoundedTimeout(t *testing.T) {
	var dialed atomic.Int32
	exec := &linuxExecutor{
		tracker: NewLinuxKeyReleaseTracker(),
		dialFn: func(_ context.Context) (linuxInputBackend, error) {
			dialed.Add(1)
			return &stubDeadlineBackend{}, nil
		},
	}
	if err := exec.ReleaseKey("ctrl"); err != nil {
		t.Fatalf("ReleaseKey with nil backend failed: %v", err)
	}
	if err := exec.ReleaseButton("left"); err != nil {
		t.Fatalf("ReleaseButton with nil backend failed: %v", err)
	}
	if dialed.Load() != 0 {
		t.Fatalf("ReleaseKey/ReleaseButton with nil backend MUST NOT dial portal backend, dialed=%d", dialed.Load())
	}

	be := &stubDeadlineBackend{}
	execWithBe := newLinuxExecutorWithBackend(Options{}, be)
	execWithBe.tracker.MarkPressed("ctrl")
	if err := execWithBe.ReleaseKey("ctrl"); err != nil {
		t.Fatalf("ReleaseKey with backend failed: %v", err)
	}
	if err := execWithBe.ReleaseButton("left"); err != nil {
		t.Fatalf("ReleaseButton with backend failed: %v", err)
	}
	be.mu.Lock()
	defer be.mu.Unlock()
	if !be.keyDeadline || !be.roundtripDL || !be.buttonReleased {
		t.Fatalf("expected bounded deadlines and release call, got %+v", be)
	}
}

func TestIssue28CPrepareCoalescingAndDecoupledCancel(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var dialCount atomic.Int32
	var dialCtxErr atomic.Value
	be := &stubDeadlineBackend{}

	exec := &linuxExecutor{
		tracker: NewLinuxKeyReleaseTracker(),
		dialFn: func(ctx context.Context) (linuxInputBackend, error) {
			dialCount.Add(1)
			started <- struct{}{}
			<-release
			if err := ctx.Err(); err != nil {
				dialCtxErr.Store(err)
				return nil, err
			}
			return be, nil
		},
	}

	ctxA, cancelA := context.WithCancel(context.Background())
	errChA := make(chan error, 1)
	go func() {
		_, err := exec.ensureBackend(ctxA)
		errChA <- err
	}()
	<-started

	// Cancelling caller A must return context.Canceled without cancelling background dial.
	cancelA()
	if err := <-errChA; err != context.Canceled {
		t.Fatalf("caller A expected context.Canceled, got %v", err)
	}

	// Concurrent caller B joins the exact same in-flight Prepare without triggering a second dial.
	errChB := make(chan error, 1)
	go func() {
		errChB <- exec.Prepare(context.Background())
	}()
	time.Sleep(30 * time.Millisecond)
	close(release)

	if err := <-errChB; err != nil {
		t.Fatalf("caller B Prepare failed: %v", err)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("expected single coalesced dial, got %d", dialCount.Load())
	}
	if v := dialCtxErr.Load(); v != nil {
		t.Fatalf("background dial context must not cancel with caller A, got %v", v)
	}
	if got, err := exec.ensureBackend(context.Background()); err != nil || got != be {
		t.Fatalf("expected cached backend after Prepare, got be=%v err=%v", got, err)
	}
}

func TestIssue28CPortalStreamsAndRestoreTokenStore(t *testing.T) {
	rawStreams := dbus.MakeVariant([]any{
		[]any{
			uint32(42),
			map[string]dbus.Variant{
				"position": dbus.MakeVariant([]any{int32(0), int32(0)}),
				"size":     dbus.MakeVariant([]any{int32(1920), int32(1080)}),
			},
		},
		[]any{
			uint32(77),
			map[string]dbus.Variant{
				"position": dbus.MakeVariant([]any{int32(1920), int32(0)}),
				"size":     dbus.MakeVariant([]any{int32(2560), int32(1440)}),
			},
		},
	})
	streams, err := parseRemotePortalStreams(rawStreams)
	if err != nil || len(streams) != 2 {
		t.Fatalf("parseRemotePortalStreams = (%+v, %v), want 2 streams", streams, err)
	}
	node1, pt1, err := selectRemoteStreamForPoint(streams, 0, domain.Point{X: 2200, Y: 300})
	if err != nil || node1 != 77 || pt1.X != 280 || pt1.Y != 300 {
		t.Fatalf("selectRemoteStreamForPoint second monitor = (%d, %+v, %v), want (77, {280,300}, nil)", node1, pt1, err)
	}
	if _, _, err := selectRemoteStreamForPoint(streams, 0, domain.Point{X: -50, Y: 20}); err == nil {
		t.Fatal("selectRemoteStreamForPoint must reject unmapped multi-monitor coordinates")
	}
	if _, _, err := selectRemoteStreamForPoint([]portalRemoteStream{{nodeID: 1}, {nodeID: 2}}, 0, domain.Point{X: 100, Y: 100}); err == nil {
		t.Fatal("selectRemoteStreamForPoint must reject ambiguous streams lacking position metadata")
	}
	if _, _, err := selectRemoteStreamForPoint(nil, 0, domain.Point{X: 10, Y: 10}); err == nil {
		t.Fatal("selectRemoteStreamForPoint must reject missing stream nodeID")
	}

	dir := t.TempDir()
	tokPath := filepath.Join(dir, "divemakeup", "remotedesktop_restore_token")
	if err := saveRemoteDesktopToken(tokPath, "tok-secret-value"); err != nil {
		t.Fatalf("saveRemoteDesktopToken: %v", err)
	}
	fi, err := os.Stat(tokPath)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on restore token, got mode=%v err=%v", fi.Mode().Perm(), err)
	}
	got, err := loadRemoteDesktopToken(tokPath)
	if err != nil || got != "tok-secret-value" {
		t.Fatalf("loadRemoteDesktopToken = (%q, %v)", got, err)
	}
	link := filepath.Join(dir, "tok-link")
	if err := os.Symlink(tokPath, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := loadRemoteDesktopToken(link); err == nil {
		t.Fatal("loadRemoteDesktopToken must reject symlink")
	}
	if err := removeRemoteDesktopToken(tokPath); err != nil {
		t.Fatalf("removeRemoteDesktopToken: %v", err)
	}
}
