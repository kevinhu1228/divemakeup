//go:build linux

package observe

import (
	"errors"
	"testing"
)

type stubPWSession struct {
	err error
}

func (s *stubPWSession) Err() error   { return s.err }
func (s *stubPWSession) Close() error { return nil }

func TestLinuxWaylandBackendNeedsPrepare(t *testing.T) {
	b := newLinuxWaylandBackend()
	if !b.NeedsPrepare() {
		t.Fatal("fresh linuxWaylandBackend must report NeedsPrepare() == true")
	}

	b.mu.Lock()
	b.prepared = true
	b.mu.Unlock()
	if !b.NeedsPrepare() {
		t.Fatal("prepared backend with zero streams must still report NeedsPrepare() == true")
	}

	b.mu.Lock()
	b.streams = []portalStreamMeta{{nodeID: 42, displayID: "HDMI-A-1"}}
	b.mu.Unlock()
	if b.NeedsPrepare() {
		t.Fatal("prepared backend with active streams must report NeedsPrepare() == false")
	}

	b.mu.Lock()
	b.pwSession = &stubPWSession{err: errors.New("pipewire core disconnected")}
	b.mu.Unlock()
	if !b.NeedsPrepare() {
		t.Fatal("prepared backend with sessionErr != nil must report NeedsPrepare() == true")
	}

	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if b.NeedsPrepare() {
		t.Fatal("closed backend must report NeedsPrepare() == false")
	}
}
