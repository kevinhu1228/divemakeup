package telemetry

import (
	"sync"
	"time"
)

const (
	// DefaultSlowSampleThreshold marks a completed response/first-token latency sample as slow.
	DefaultSlowSampleThreshold = 3500 * time.Millisecond
	// DefaultNormalSampleThreshold marks a completed latency sample as healthy/normal for recovery.
	DefaultNormalSampleThreshold = 2000 * time.Millisecond
	// DefaultInFlightSlowThreshold triggers a single-request slow hint while still awaiting a reply.
	DefaultInFlightSlowThreshold = 4000 * time.Millisecond
	// DefaultSlowHysteresisCount is the default consecutive sample count required to enter/exit slow mode.
	DefaultSlowHysteresisCount = 2
)

// SlowConnectionConfig configures the hysteresis thresholds for SlowConnectionDetector.
// Zero or negative values fall back to the package defaults.
type SlowConnectionConfig struct {
	SlowThreshold     time.Duration
	NormalThreshold   time.Duration
	InFlightThreshold time.Duration
	EnterCount        int
	ExitCount         int
}

func (c SlowConnectionConfig) normalized() SlowConnectionConfig {
	if c.SlowThreshold <= 0 {
		c.SlowThreshold = DefaultSlowSampleThreshold
	}
	if c.NormalThreshold <= 0 {
		c.NormalThreshold = DefaultNormalSampleThreshold
	}
	if c.NormalThreshold >= c.SlowThreshold {
		c.NormalThreshold = c.SlowThreshold / 2
	}
	if c.InFlightThreshold <= 0 {
		c.InFlightThreshold = DefaultInFlightSlowThreshold
	}
	if c.EnterCount <= 0 {
		c.EnterCount = DefaultSlowHysteresisCount
	}
	if c.ExitCount <= 0 {
		c.ExitCount = DefaultSlowHysteresisCount
	}
	return c
}

// SlowConnectionDetector is a pure-Go, concurrency-safe hysteresis detector that identifies
// sustained slow AI responses without flapping on isolated spikes:
//   - Enter slow mode after EnterCount consecutive samples strictly above SlowThreshold (> 3500ms).
//   - Exit slow mode after ExitCount consecutive samples at or below NormalThreshold (<= 2000ms).
//   - Samples inside the deadband (NormalThreshold, SlowThreshold] hold the current slow state
//     and break both streaks so transitions require truly consecutive observations.
//   - Independently, an active in-flight request exceeding InFlightThreshold (>= 4000ms) surfaces
//     a temporary single-request slow hint that automatically clears when the request ends or cancels.
type SlowConnectionDetector struct {
	mu            sync.Mutex
	cfg           SlowConnectionConfig
	slow          bool
	slowStreak    int
	normalStreak  int
	inFlight      bool
	inFlightStart time.Time
	inFlightSlow  bool
}

// NewSlowConnectionDetector constructs a detector using cfg with defaults for unset fields.
func NewSlowConnectionDetector(cfg SlowConnectionConfig) *SlowConnectionDetector {
	return &SlowConnectionDetector{cfg: cfg.normalized()}
}

// DefaultSlowConnectionDetector constructs a detector with the standard 2-sample hysteresis
// (slow > 3500ms, normal <= 2000ms, in-flight >= 4000ms).
func DefaultSlowConnectionDetector() *SlowConnectionDetector {
	return NewSlowConnectionDetector(SlowConnectionConfig{})
}

// Config returns the normalized configuration in effect.
func (d *SlowConnectionDetector) Config() SlowConnectionConfig {
	if d == nil {
		return SlowConnectionConfig{}.normalized()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// RecordSample records one completed first-packet or response latency sample and reports the
// effective slow state (hysteresis OR active in-flight slow hint).
func (d *SlowConnectionDetector) RecordSample(latency time.Duration) bool {
	if d == nil {
		return false
	}
	if latency < 0 {
		latency = 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.recordSampleLocked(latency)
	return d.slow || d.inFlightSlow
}

func (d *SlowConnectionDetector) recordSampleLocked(latency time.Duration) {
	switch {
	case latency > d.cfg.SlowThreshold:
		d.slowStreak++
		d.normalStreak = 0
		if d.slowStreak >= d.cfg.EnterCount {
			d.slow = true
		}
	case latency <= d.cfg.NormalThreshold:
		d.normalStreak++
		d.slowStreak = 0
		if d.normalStreak >= d.cfg.ExitCount {
			d.slow = false
		}
	default:
		// Deadband: hold current state and reset streaks so consecutive counts stay exact.
		d.slowStreak = 0
		d.normalStreak = 0
	}
}

// BeginRequest marks the start of an awaited AI request at monotonic timestamp now.
// Passing a zero time defaults to time.Now().
func (d *SlowConnectionDetector) BeginRequest(now time.Time) {
	if d == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	d.mu.Lock()
	d.inFlight = true
	d.inFlightStart = now
	d.inFlightSlow = false
	d.mu.Unlock()
}

// CheckInFlight evaluates whether the active request has reached InFlightThreshold at now.
// If so, it latches the temporary in-flight slow hint until EndRequest or CancelRequest is called.
func (d *SlowConnectionDetector) CheckInFlight(now time.Time) bool {
	if d == nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inFlight && !d.inFlightStart.IsZero() && now.Sub(d.inFlightStart) >= d.cfg.InFlightThreshold {
		d.inFlightSlow = true
	}
	return d.slow || d.inFlightSlow
}

// IsInFlightSlow reports whether an active in-flight request has reached InFlightThreshold at now.
// Unlike CheckInFlight, it ignores historical sustained hysteresis state so a late timer callback
// cannot flip the UI back to slow after a request has already ended or been cancelled.
func (d *SlowConnectionDetector) IsInFlightSlow(now time.Time) bool {
	if d == nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.inFlight || d.inFlightStart.IsZero() {
		return false
	}
	if now.Sub(d.inFlightStart) >= d.cfg.InFlightThreshold {
		d.inFlightSlow = true
		return true
	}
	return d.inFlightSlow
}

// EndRequest finishes the current in-flight request, clears the temporary in-flight slow hint,
// records elapsed latency into the hysteresis detector, and returns (elapsed, effectiveSlow).
func (d *SlowConnectionDetector) EndRequest(now time.Time) (time.Duration, bool) {
	if d == nil {
		return 0, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.inFlight {
		d.inFlightSlow = false
		return 0, d.slow
	}
	elapsed := now.Sub(d.inFlightStart)
	if elapsed < 0 {
		elapsed = 0
	}
	d.inFlight = false
	d.inFlightStart = time.Time{}
	d.inFlightSlow = false
	d.recordSampleLocked(elapsed)
	return elapsed, d.slow
}

// CancelRequest clears the active in-flight tracking and temporary in-flight slow hint without
// affecting the completed-sample hysteresis streaks (used on user stop or cancellation).
func (d *SlowConnectionDetector) CancelRequest() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.inFlight = false
	d.inFlightStart = time.Time{}
	d.inFlightSlow = false
	d.mu.Unlock()
}

// IsSlow reports whether the detector currently considers the connection slow via either
// hysteresis or an active slow in-flight request.
func (d *SlowConnectionDetector) IsSlow() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.slow || d.inFlightSlow
}

// IsSustainedSlow reports only the hysteresis state (excluding temporary single-request slow hints).
func (d *SlowConnectionDetector) IsSustainedSlow() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.slow
}

// Reset clears both hysteresis state and any in-flight tracking.
func (d *SlowConnectionDetector) Reset() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.slow = false
	d.slowStreak = 0
	d.normalStreak = 0
	d.inFlight = false
	d.inFlightStart = time.Time{}
	d.inFlightSlow = false
	d.mu.Unlock()
}
