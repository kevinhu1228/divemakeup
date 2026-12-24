package telemetry

import (
	"sync"
	"testing"
	"time"
)

func TestSlowConnectionDetectorHysteresisAndSpikes(t *testing.T) {
	d := DefaultSlowConnectionDetector()
	if d.IsSlow() {
		t.Fatal("new detector must start healthy")
	}

	// Single slow spike must NOT enter slow mode.
	if d.RecordSample(4200 * time.Millisecond) {
		t.Fatal("single slow sample must not trigger slow mode")
	}
	// Normal sample breaks the slow streak.
	if d.RecordSample(1500 * time.Millisecond) {
		t.Fatal("normal sample must keep detector healthy")
	}
	// Exact threshold (3500ms) is NOT strictly greater than 3500ms.
	if d.RecordSample(3500 * time.Millisecond) {
		t.Fatal("sample at exact 3500ms boundary must not count as slow")
	}
	// Deadband sample resets streaks.
	if d.RecordSample(3600 * time.Millisecond) {
		t.Fatal("first slow sample after deadband must not trigger slow mode")
	}
	if d.RecordSample(2800 * time.Millisecond) {
		t.Fatal("deadband sample must hold healthy state")
	}
	if d.RecordSample(3600 * time.Millisecond) {
		t.Fatal("slow sample after deadband must start streak from 1")
	}
	// Second consecutive slow sample enters slow mode.
	if !d.RecordSample(3501 * time.Millisecond) {
		t.Fatal("second consecutive slow sample must enter slow mode")
	}
	if !d.IsSustainedSlow() {
		t.Fatal("IsSustainedSlow must be true after 2 slow samples")
	}

	// Single normal sample must NOT exit slow mode.
	if !d.RecordSample(1800 * time.Millisecond) {
		t.Fatal("single normal sample must not exit slow mode")
	}
	// Deadband sample breaks normal streak and preserves slow=true.
	if !d.RecordSample(2500 * time.Millisecond) {
		t.Fatal("deadband sample must hold slow mode")
	}
	if !d.RecordSample(2000 * time.Millisecond) {
		t.Fatal("first normal sample at 2000ms boundary must not yet exit slow mode")
	}
	// Second consecutive normal sample (<= 2000ms) exits slow mode.
	if d.RecordSample(1999 * time.Millisecond) {
		t.Fatal("second consecutive normal sample must restore healthy state")
	}
	if d.IsSlow() || d.IsSustainedSlow() {
		t.Fatal("detector must report healthy after recovery")
	}
}

func TestSlowConnectionDetectorInFlightHintLifecycle(t *testing.T) {
	d := DefaultSlowConnectionDetector()
	t0 := time.Now()

	d.BeginRequest(t0)
	if d.CheckInFlight(t0.Add(3999 * time.Millisecond)) {
		t.Fatal("in-flight below 4000ms must not show slow hint")
	}
	if !d.CheckInFlight(t0.Add(4000 * time.Millisecond)) {
		t.Fatal("in-flight at 4000ms must trigger temporary slow hint")
	}
	if !d.IsSlow() {
		t.Fatal("IsSlow must reflect temporary in-flight slow hint")
	}
	if d.IsSustainedSlow() {
		t.Fatal("temporary in-flight slow hint must not set sustained hysteresis slow mode")
	}

	// Ending the single slow request clears the temporary hint, and 1 slow sample alone keeps hysteresis false.
	elapsed, slow := d.EndRequest(t0.Add(4200 * time.Millisecond))
	if elapsed != 4200*time.Millisecond {
		t.Fatalf("unexpected elapsed: %v", elapsed)
	}
	if slow || d.IsSlow() {
		t.Fatal("ending a single slow request must clear the temporary hint without entering sustained slow mode")
	}

	// CancelRequest must also clear an active in-flight hint without advancing streaks.
	t1 := t0.Add(10 * time.Second)
	d.BeginRequest(t1)
	if !d.CheckInFlight(t1.Add(4500 * time.Millisecond)) {
		t.Fatal("expected slow hint during second in-flight request")
	}
	d.CancelRequest()
	if d.IsSlow() || d.IsSustainedSlow() {
		t.Fatal("CancelRequest must clear temporary hint without mutating hysteresis state")
	}

	// A second real slow sample after cancellation should still trigger hysteresis (streak was 1 from first request).
	if !d.RecordSample(3900 * time.Millisecond) {
		t.Fatal("expected second actual slow sample to enter sustained slow mode")
	}
	d.Reset()
	if d.IsSlow() || d.IsSustainedSlow() {
		t.Fatal("Reset must clear all state")
	}
}

func TestSlowConnectionDetectorIsInFlightSlowIgnoresHysteresis(t *testing.T) {
	d := DefaultSlowConnectionDetector()
	t0 := time.Now()

	// Enter sustained hysteresis slow mode (d.slow == true) with no active request.
	if d.RecordSample(4000 * time.Millisecond) {
		t.Fatal("first sample must not enter sustained slow mode")
	}
	if !d.RecordSample(4100 * time.Millisecond) {
		t.Fatal("second sample must enter sustained slow mode")
	}
	if !d.IsSustainedSlow() {
		t.Fatal("expected sustained slow mode")
	}

	// No request in flight -> IsInFlightSlow MUST be false even though d.slow is true.
	if d.IsInFlightSlow(t0) {
		t.Fatal("IsInFlightSlow must return false when no request is in flight, even under sustained slow hysteresis")
	}

	// Start a fresh request: below threshold -> still false (unlike CheckInFlight which ORs d.slow).
	d.BeginRequest(t0)
	if !d.CheckInFlight(t0.Add(100 * time.Millisecond)) {
		t.Fatal("CheckInFlight reflects sustained slow hysteresis")
	}
	if d.IsInFlightSlow(t0.Add(3999 * time.Millisecond)) {
		t.Fatal("IsInFlightSlow must stay false below InFlightThreshold even when d.slow is true")
	}

	// At/above threshold -> true.
	if !d.IsInFlightSlow(t0.Add(4000 * time.Millisecond)) {
		t.Fatal("IsInFlightSlow must return true once active request reaches InFlightThreshold")
	}

	// Ending or cancelling the request must immediately return IsInFlightSlow to false.
	_, _ = d.EndRequest(t0.Add(4100 * time.Millisecond))
	if d.IsInFlightSlow(t0.Add(10 * time.Second)) {
		t.Fatal("IsInFlightSlow must return false after EndRequest even when d.slow remains true")
	}

	d.BeginRequest(t0.Add(11 * time.Second))
	if !d.IsInFlightSlow(t0.Add(16 * time.Second)) {
		t.Fatal("expected IsInFlightSlow true for second slow active request")
	}
	d.CancelRequest()
	if d.IsInFlightSlow(t0.Add(20 * time.Second)) {
		t.Fatal("IsInFlightSlow must return false after CancelRequest even when d.slow remains true")
	}
}

func TestSlowConnectionDetectorConcurrentRace(t *testing.T) {
	d := DefaultSlowConnectionDetector()
	var wg sync.WaitGroup
	base := time.Now()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if j%3 == 0 {
					d.RecordSample(time.Duration(1000+(id*200+j*17)%4500) * time.Millisecond)
				}
				if j%5 == 0 {
					now := base.Add(time.Duration(j) * time.Second)
					d.BeginRequest(now)
					_ = d.CheckInFlight(now.Add(4500 * time.Millisecond))
					if j%2 == 0 {
						_, _ = d.EndRequest(now.Add(4600 * time.Millisecond))
					} else {
						d.CancelRequest()
					}
				}
				_ = d.IsSlow()
				_ = d.IsSustainedSlow()
			}
		}(i)
	}
	wg.Wait()
}
