package takeover

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
)

func TestIssue28AUnpositionedClickPairingAndFailClosed(t *testing.T) {
	startWatcher := func(t *testing.T, clock func() time.Time) (*Watcher, *fakeRunner, <-chan ports.TakeoverSignal, func()) {
		t.Helper()
		fr := &fakeRunner{}
		w := newWithRunner(fr, Options{
			HeartbeatInterval: 20 * time.Millisecond,
			HeartbeatTimeout:  500 * time.Millisecond,
			DoubleEscWindow:   800 * time.Millisecond,
			NowFn:             clock,
		})
		sigCh := make(chan ports.TakeoverSignal, 16)
		ctx, cancel := context.WithCancel(context.Background())
		if err := w.Start(ctx, func(sig ports.TakeoverSignal) { sigCh <- sig }); err != nil {
			cancel()
			t.Fatalf("Start: %v", err)
		}
		cleanup := func() {
			cancel()
			w.Wait()
		}
		return w, fr, sigCh, cleanup
	}

	assertNoSignal := func(t *testing.T, ch <-chan ports.TakeoverSignal, wait time.Duration) {
		t.Helper()
		select {
		case sig := <-ch:
			t.Fatalf("unexpected takeover signal: %+v", sig)
		case <-time.After(wait):
		}
	}

	t.Run("edge_before_click_consumes_once", func(t *testing.T) {
		var mu sync.Mutex
		now := time.Now()
		clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
		w, fr, sigCh, cleanup := startWatcher(t, clock)
		defer cleanup()

		w.SetApprovalInProgress(5 * time.Second)
		w.NotifyApprovalWindowPointerEdge(true)
		mu.Lock()
		now = now.Add(40 * time.Millisecond)
		mu.Unlock()
		fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "linux evdev click"})
		assertNoSignal(t, sigCh, 240*time.Millisecond)

		// Second click without a fresh edge must fail closed after grace.
		fr.send(rawInputEvent{kind: rawMouseButtonUp})
		fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "second outside click"})
		got := waitForSignals(t, sigCh, 1)
		if got[0].Reason != domain.RevokeHumanTakeover {
			t.Fatalf("expected RevokeHumanTakeover for second unmatched click, got %+v", got[0])
		}
	})

	t.Run("edge_after_click_within_grace_exempts_even_after_button_up", func(t *testing.T) {
		w, fr, sigCh, cleanup := startWatcher(t, time.Now)
		defer cleanup()

		w.SetApprovalInProgress(5 * time.Second)
		fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "linux evdev click"})
		time.Sleep(25 * time.Millisecond)
		fr.send(rawInputEvent{kind: rawMouseButtonUp})
		time.Sleep(25 * time.Millisecond)
		w.NotifyApprovalWindowPointerEdge(true)
		w.NotifyApprovalWindowPointerEdge(false)
		assertNoSignal(t, sigCh, 240*time.Millisecond)
	})

	t.Run("unmatched_outside_click_expires_fail_closed", func(t *testing.T) {
		w, fr, sigCh, cleanup := startWatcher(t, time.Now)
		defer cleanup()

		w.SetApprovalInProgress(5 * time.Second)
		start := time.Now()
		fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "outside click"})
		got := waitForSignals(t, sigCh, 1)
		if got[0].Reason != domain.RevokeHumanTakeover {
			t.Fatalf("expected RevokeHumanTakeover, got %+v", got[0])
		}
		if elapsed := time.Since(start); elapsed < 140*time.Millisecond {
			t.Fatalf("expected ~180ms grace wait before firing unmatched click, got %v", elapsed)
		}
	})

	t.Run("second_click_during_grace_fires_immediately", func(t *testing.T) {
		w, fr, sigCh, cleanup := startWatcher(t, time.Now)
		defer cleanup()

		w.SetApprovalInProgress(5 * time.Second)
		start := time.Now()
		fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "first click"})
		time.Sleep(20 * time.Millisecond)
		fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "second click"})
		got := waitForSignals(t, sigCh, 1)
		if got[0].Reason != domain.RevokeHumanTakeover {
			t.Fatalf("expected RevokeHumanTakeover, got %+v", got[0])
		}
		if elapsed := time.Since(start); elapsed >= 150*time.Millisecond {
			t.Fatalf("expected immediate takeover on second click during grace, took %v", elapsed)
		}
		assertNoSignal(t, sigCh, 220*time.Millisecond)
	})

	t.Run("keyboard_wheel_and_escape_during_grace", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			ev   rawInputEvent
			want domain.RevocationReason
		}{
			{"keyboard", rawInputEvent{kind: rawKeyDown, detail: "key"}, domain.RevokeHumanTakeover},
			{"wheel", rawInputEvent{kind: rawMouseWheel, detail: "wheel"}, domain.RevokeHumanTakeover},
			{"escape", rawInputEvent{kind: rawEscapeDown}, domain.RevokeEscPause},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w, fr, sigCh, cleanup := startWatcher(t, time.Now)
				defer cleanup()

				w.SetApprovalInProgress(5 * time.Second)
				fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "deferred click"})
				time.Sleep(20 * time.Millisecond)
				fr.send(tc.ev)
				got := waitForSignals(t, sigCh, 1)
				if got[0].Reason != tc.want {
					t.Fatalf("got reason %v, want %v", got[0].Reason, tc.want)
				}
				assertNoSignal(t, sigCh, 220*time.Millisecond)
			})
		}
	})

	t.Run("clear_approval_flushes_pending_unconfirmed_click", func(t *testing.T) {
		w, fr, sigCh, cleanup := startWatcher(t, time.Now)
		defer cleanup()

		w.SetApprovalInProgress(5 * time.Second)
		fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "pending unconfirmed"})
		time.Sleep(20 * time.Millisecond)
		w.ClearApprovalInProgress()
		got := waitForSignals(t, sigCh, 1)
		if got[0].Reason != domain.RevokeHumanTakeover {
			t.Fatalf("ClearApprovalInProgress must flush pending click fail-closed, got %+v", got[0])
		}
	})

	t.Run("edge_without_active_approval_ignored", func(t *testing.T) {
		w, fr, sigCh, cleanup := startWatcher(t, time.Now)
		defer cleanup()

		w.NotifyApprovalWindowPointerEdge(true)
		w.SetApprovalInProgress(5 * time.Second)
		fr.send(rawInputEvent{kind: rawMouseClick, hasPoint: false, detail: "unpaired click"})
		got := waitForSignals(t, sigCh, 1)
		if got[0].Reason != domain.RevokeHumanTakeover {
			t.Fatalf("edge received while inactive must not exempt later click, got %+v", got[0])
		}
	})
}
