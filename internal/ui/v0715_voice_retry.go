package ui

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
)

const (
	// MaxFailedVoiceTakeBytes bounds the 1-slot in-memory failed voice retry buffer (~30s @ 16kHz PCM16LE mono).
	MaxFailedVoiceTakeBytes = 960 * 1024
	// FailedVoiceTakeTTL expires retained failed voice bytes after 60s and zeroes memory immediately.
	FailedVoiceTakeTTL = 60 * time.Second
)

// failedVoiceTake is a lock-protected, single-slot, zero-disk in-memory buffer that retains ONLY
// the most recent voice submission's PCM16LE audio so a transient STT/network error can be retried
// within 60s. Every clear/expiry/success/stop/close explicitly zeroes PCM bytes via clear().
type failedVoiceTake struct {
	mu            sync.Mutex
	maxBytes      int
	ttl           time.Duration
	nowFn         func() time.Time
	pendingPCM    []byte
	pendingRate   int
	pendingAt     time.Time
	pendingSessID string
	retryPCM      []byte
	retryRate     int
	retrySavedAt  time.Time
	retrySessID   string
}

func newFailedVoiceTake(nowFn func() time.Time) *failedVoiceTake {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &failedVoiceTake{
		maxBytes: MaxFailedVoiceTakeBytes,
		ttl:      FailedVoiceTakeTTL,
		nowFn:    nowFn,
	}
}

func (f *failedVoiceTake) now() time.Time {
	if f == nil || f.nowFn == nil {
		return time.Now()
	}
	return f.nowFn()
}

func (f *failedVoiceTake) clearPendingLocked() {
	if len(f.pendingPCM) > 0 {
		clear(f.pendingPCM)
	}
	f.pendingPCM = nil
	f.pendingRate = 0
	f.pendingAt = time.Time{}
	f.pendingSessID = ""
}

func (f *failedVoiceTake) clearRetryLocked() {
	if len(f.retryPCM) > 0 {
		clear(f.retryPCM)
	}
	f.retryPCM = nil
	f.retryRate = 0
	f.retrySavedAt = time.Time{}
	f.retrySessID = ""
}

func (f *failedVoiceTake) expireRetryLocked(now time.Time) {
	if len(f.retryPCM) == 0 {
		return
	}
	if !f.retrySavedAt.IsZero() && now.Sub(f.retrySavedAt) > f.ttl {
		f.clearRetryLocked()
	}
}

func flattenAudioFramesPCM16(frames []tutor.AudioFrame, maxBytes int) ([]byte, bool) {
	if len(frames) == 0 || maxBytes <= 0 {
		return nil, false
	}
	total := 0
	for _, fr := range frames {
		total += len(fr.PCM16)
		if total > maxBytes {
			return nil, false
		}
	}
	if total == 0 {
		return nil, false
	}
	out := make([]byte, 0, total)
	for _, fr := range frames {
		out = append(out, fr.PCM16...)
	}
	return out, true
}

// RecordPending stores a single bounded in-flight audio submission awaiting STT/network result.
// Replaces and zeroes any previous pending take.
func (f *failedVoiceTake) RecordPending(frames []tutor.AudioFrame, sampleRate int) bool {
	if f == nil {
		return false
	}
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	pcm, ok := flattenAudioFramesPCM16(frames, f.maxBytes)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clearPendingLocked()
	if !ok {
		return false
	}
	sessID := ""
	if len(frames) > 0 {
		sessID = strings.TrimSpace(frames[0].SessionID)
	}
	f.pendingPCM = pcm
	f.pendingRate = sampleRate
	f.pendingAt = f.now()
	f.pendingSessID = sessID
	return true
}

// SaveRetryableDirectly stores raw failed PCM16LE bytes straight into the retry slot (bounded & zeroing prior).
func (f *failedVoiceTake) SaveRetryableDirectly(frames []tutor.AudioFrame, sampleRate int) bool {
	if f == nil {
		return false
	}
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	pcm, ok := flattenAudioFramesPCM16(frames, f.maxBytes)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clearPendingLocked()
	f.clearRetryLocked()
	if !ok {
		return false
	}
	sessID := ""
	if len(frames) > 0 {
		sessID = strings.TrimSpace(frames[0].SessionID)
	}
	f.retryPCM = pcm
	f.retryRate = sampleRate
	f.retrySavedAt = f.now()
	f.retrySessID = sessID
	return true
}

// PromotePendingToRetry moves the pending in-flight take into the 60s retryable slot after a
// transient network/timeout/STT error. Returns true if retryable audio is now available.
func (f *failedVoiceTake) PromotePendingToRetry() bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pendingPCM) == 0 {
		return false
	}
	now := f.now()
	if !f.pendingAt.IsZero() && now.Sub(f.pendingAt) > f.ttl {
		f.clearPendingLocked()
		return false
	}
	f.clearRetryLocked()
	f.retryPCM = f.pendingPCM
	f.retryRate = f.pendingRate
	f.retrySavedAt = now
	f.retrySessID = f.pendingSessID
	f.pendingPCM = nil
	f.pendingRate = 0
	f.pendingAt = time.Time{}
	f.pendingSessID = ""
	return true
}

// ClearPending zeroes and drops the pending in-flight audio (e.g., on successful transcript or empty audio).
func (f *failedVoiceTake) ClearPending() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.clearPendingLocked()
	f.mu.Unlock()
}

// Clear zeroes and drops both pending and retryable slots immediately.
func (f *failedVoiceTake) Clear() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.clearPendingLocked()
	f.clearRetryLocked()
	f.mu.Unlock()
}

// HasRetryable reports whether a non-expired retryable voice take is currently available.
// Automatically zeroes expired audio on check.
func (f *failedVoiceTake) HasRetryable() bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expireRetryLocked(f.now())
	return len(f.retryPCM) > 0
}

// TakeRetryableForSession removes, zeroes internal storage, and returns a cloned copy of the retryable
// audio take only when still within the 60s TTL and matching expectedSessionID (when both are non-empty).
func (f *failedVoiceTake) TakeRetryableForSession(expectedSessionID string) (pcm []byte, sampleRate int, ok bool) {
	if f == nil {
		return nil, 0, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expireRetryLocked(f.now())
	if len(f.retryPCM) == 0 {
		return nil, 0, false
	}
	exp := strings.TrimSpace(expectedSessionID)
	if exp != "" && f.retrySessID != "" && f.retrySessID != exp {
		f.clearRetryLocked()
		return nil, 0, false
	}
	pcm = slices.Clone(f.retryPCM)
	sampleRate = f.retryRate
	f.clearRetryLocked()
	return pcm, sampleRate, true
}

// TakeRetryable removes, zeroes internal storage, and returns a cloned copy of the retryable
// audio take if still within the 60s TTL.
func (f *failedVoiceTake) TakeRetryable() (pcm []byte, sampleRate int, ok bool) {
	return f.TakeRetryableForSession("")
}

// ExpireIfStale zeroes expired retryable audio and reports whether an entry was cleared.
func (f *failedVoiceTake) ExpireIfStale() bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	had := len(f.retryPCM) > 0
	f.expireRetryLocked(f.now())
	return had && len(f.retryPCM) == 0
}

// chunkPCM16Frames splits flat PCM16LE bytes into 20ms mono tutor.AudioFrame chunks bound to session/epoch.
func chunkPCM16Frames(sessionID string, epoch uint64, pcm16 []byte, sampleRate int) []tutor.AudioFrame {
	if len(pcm16) == 0 {
		return nil
	}
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	frameBytes := (sampleRate / 50) * 2 // 20ms @ 16kHz = 640 bytes
	if frameBytes <= 0 {
		frameBytes = 640
	}
	out := make([]tutor.AudioFrame, 0, (len(pcm16)+frameBytes-1)/frameBytes)
	for off := 0; off < len(pcm16); off += frameBytes {
		end := off + frameBytes
		if end > len(pcm16) {
			end = len(pcm16)
		}
		out = append(out, tutor.AudioFrame{
			SessionID: sessionID,
			Epoch:     epoch,
			PCM16:     slices.Clone(pcm16[off:end]),
		})
	}
	return out
}

func isRetryableVoiceSubmitErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	low := strings.ToLower(err.Error())
	for _, denied := range []string{
		"unauthorized", "forbidden", "invalid api key", "permission", "401", "403", "consent", "budget",
	} {
		if strings.Contains(low, denied) {
			return false
		}
	}
	for _, tok := range []string{
		"timeout", "timed out", "deadline exceeded", "connection refused",
		"connection reset", "broken pipe", "eof", "stt_failed", "speech stt",
		"temporary failure", "network", "http 502", "http 503", "http 504",
	} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

// SetExecTaskActiveFn registers a lock-free predicate informing Hands-Free barge-in whether
// a controlled execution task is currently active so transient slams/rumble (<220ms) are ignored.
func (c *SessionCore) SetExecTaskActiveFn(fn func() bool) {
	if c == nil {
		return
	}
	if fn == nil {
		fn = func() bool { return false }
	}
	c.isExecTaskActiveFn.Store(fn)
}

func (c *SessionCore) notifyVoiceRetry(available bool) {
	if c != nil && c.cb.OnVoiceRetryAvailable != nil {
		c.cb.OnVoiceRetryAvailable(available)
	}
}

func (c *SessionCore) stopVoiceRetryTimer() {
	c.voiceRetryMu.Lock()
	tm := c.voiceRetryTimer
	c.voiceRetryTimer = nil
	c.voiceRetryMu.Unlock()
	if tm != nil {
		tm.Stop()
	}
}

func (c *SessionCore) scheduleVoiceRetryExpiry() {
	c.voiceRetryMu.Lock()
	if c.voiceRetryTimer != nil {
		c.voiceRetryTimer.Stop()
	}
	c.voiceRetryTimer = time.AfterFunc(FailedVoiceTakeTTL+50*time.Millisecond, func() {
		if c.voiceRetry != nil && c.voiceRetry.ExpireIfStale() {
			c.notifyVoiceRetry(false)
		}
	})
	c.voiceRetryMu.Unlock()
}

func (c *SessionCore) promotePendingVoiceTake() {
	if c == nil || c.voiceRetry == nil {
		return
	}
	if c.voiceRetry.PromotePendingToRetry() {
		c.scheduleVoiceRetryExpiry()
		c.notifyVoiceRetry(true)
	}
}

// ClearFailedVoiceTake immediately zeroes both pending and retryable in-memory voice takes.
func (c *SessionCore) ClearFailedVoiceTake() {
	if c == nil {
		return
	}
	c.stopVoiceRetryTimer()
	had := c.voiceRetry != nil && c.voiceRetry.HasRetryable()
	if c.voiceRetry != nil {
		c.voiceRetry.Clear()
	}
	if had {
		c.notifyVoiceRetry(false)
	}
}

// HasRetryableVoiceTake reports whether an unexpired failed voice take is ready to retry.
func (c *SessionCore) HasRetryableVoiceTake() bool {
	if c == nil || c.voiceRetry == nil {
		return false
	}
	if !c.voiceRetry.HasRetryable() {
		return false
	}
	return true
}

// RetryLastVoiceTake re-submits the single in-memory failed voice take (<=960 KiB, <=60s TTL).
// Immediately zeroes the buffer on success, expiry, or non-retryable failure; preserves it on
// transient network/timeout error for the remaining TTL.
func (c *SessionCore) RetryLastVoiceTake(ctx context.Context) (string, bool, error) {
	if c == nil || c.voiceRetry == nil {
		return "", false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.opMu.Lock()
	eng := c.activeEngine
	pol := c.activePolicy
	trans := c.transitioning
	sandbox := c.activeSandboxID
	c.opMu.Unlock()
	if trans || eng == nil || pol == nil ||
		eng.Phase() == control.SessionPhaseStopped || eng.Phase() == control.SessionPhaseStoppedForSafety {
		c.ClearFailedVoiceTake()
		return "", false, ErrPTTBlockedSafety
	}
	pcm, rate, ok := c.voiceRetry.TakeRetryableForSession(pol.SessionID())
	c.stopVoiceRetryTimer()
	c.notifyVoiceRetry(false)
	if !ok {
		return "", false, nil
	}
	defer clear(pcm)
	ep := eng.CurrentEpoch()
	frames := chunkPCM16Frames(pol.SessionID(), ep, pcm, rate)
	if len(frames) == 0 {
		return "", false, nil
	}
	var obsPtr *domain.ObservationSnapshot
	var obsSrc tutor.ObservationSource
	if sandbox == "" && pol.ScreenSharingAllowed() && c.observer != nil {
		obs, err := c.capturePhysicalForTurn(ctx, *pol, eng)
		if err != nil {
			return "", false, err
		}
		obsPtr = &obs
		obsSrc = tutor.SourcePhysicalCapture
	}
	c.voiceRetry.RecordPending(frames, rate)
	turnID, err := eng.SubmitTurn(ctx, tutor.TurnRequest{
		AudioFrames:       frames,
		Observation:       obsPtr,
		ObservationSource: obsSrc,
	})
	if err != nil {
		if isRetryableVoiceSubmitErr(err) {
			c.promotePendingVoiceTake()
		} else {
			c.voiceRetry.ClearPending()
		}
		c.emitIssue(control.ClassifyError(err))
		return "", false, err
	}
	return turnID, true, nil
}

// RunSyntheticVisionProbe executes the opt-in 128x128 4-color synthetic JPEG vision probe using
// SessionCore's authoritative SecretStore and host/loopback isolation rules.
func (c *SessionCore) RunSyntheticVisionProbe(ctx context.Context, cfg config.Config, httpClient *http.Client) VisionProbeResult {
	if c == nil {
		return VisionProbeResult{Outcome: VisionProbeUnconfigured}
	}
	return RunSyntheticVisionProbe(ctx, cfg, c.secrets, httpClient)
}
