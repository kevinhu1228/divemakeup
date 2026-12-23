package mygoadapter

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/audiocapture"

	"github.com/web-casa/divemakeup/internal/media"
)

const (
	// DefaultMicSampleRate matches Qwen/Gemini 16 kHz mono upstream speech input.
	DefaultMicSampleRate = 16000
	defaultMicQueueCap   = 128 // ~2.56 seconds of 20ms frames; bounds memory on slow networks.
)

var (
	// ErrInvalidMicEpoch reports a Start() call with epoch == 0.
	ErrInvalidMicEpoch = errors.New("mygoadapter: microphone capture requires non-zero epoch")

	// ErrMicClosed reports an operation attempted on a permanently closed MicCapturer.
	ErrMicClosed = errors.New("mygoadapter: microphone capturer is closed")

	// ErrDisallowedAudioDevice reports an attempt to open a system/loopback or non-microphone
	// audio device (ADR-0002 forbids SystemAudio loopback in M1 even via DeviceID smuggling).
	ErrDisallowedAudioDevice = errors.New("mygoadapter: system/loopback or non-microphone device is forbidden in M1")
)

// MicFrame is a single fixed-duration (20ms) PCM16LE microphone frame bound to an explicit epoch.
type MicFrame struct {
	Epoch      uint64
	PCM16      []byte
	RMS        float64
	CapturedAt time.Time
}

// MicOptions configures read-only microphone capture.
// SystemAudio loopback is intentionally NOT exposed (ADR-0002 forbids SystemAudio in M1).
type MicOptions struct {
	DeviceID               string // Empty = OS default microphone; non-empty MUST match an enumerated KindMicrophone device.
	SampleRate             int    // Default 16000 Hz mono (24000 Hz also supported).
	FrameDuration          time.Duration
	QueueCapacity          int           // Bounded frame channel capacity (default 128).
	MaxDuration            time.Duration // Optional safety ceiling for global toggle-to-talk (0 = unlimited).
	HighPass               bool          // Optional gentle DC/rumble high-pass filter in Recorder.
	OnMaxDuration          func(epoch uint64)
	OnError                func(err error)         // Invoked asynchronously on capture device disconnect/failure (Audit P1-4).
	Backend                audiocapture.Backend    // Optional injection for deterministic CI FakeBackend tests.
	RecoveryBackoffs       []time.Duration         // Optional override for transient audio error reconnect backoffs (default [150ms, 400ms, 900ms]).
	ShouldContinueRecovery func(epoch uint64) bool // Optional external lease/policy gate re-checked before each reconnect attempt.
}

var defaultMicRecoveryBackoffs = []time.Duration{
	150 * time.Millisecond,
	400 * time.Millisecond,
	900 * time.Millisecond,
}

// isRecoverableAudioTransientErr strictly allowlists transient OS audio device handoff/underrun
// errors (e.g. Windows WASAPI Bluetooth HFP/A2DP profile switch) while never retrying permission
// denials, disallowed devices, or generic stream errors (v0.5.1 Batch 1.3).
func isRecoverableAudioTransientErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrDisallowedAudioDevice) || errors.Is(err, ErrMicClosed) || errors.Is(err, context.Canceled) {
		return false
	}
	low := strings.ToLower(err.Error())
	// Explicit never-retry deny list.
	for _, denied := range []string{
		"permission", "access denied", "e_accessdenied", "unauthorized", "not authorized",
		"forbidden", "privacy", "disallowed",
	} {
		if strings.Contains(low, denied) {
			return false
		}
	}
	for _, allowed := range []string{
		"audclnt_e_device_invalidated",
		"device_invalidated",
		"device invalidated",
		"buffer underrun",
		"buffer overrun",
		"xrun",
		"audclnt_e_service_not_running",
		"kaudiohardwarebaddeviceerror",
	} {
		if strings.Contains(low, allowed) {
			return true
		}
	}
	return false
}

// MicStats summarizes non-PII capture telemetry.
type MicStats struct {
	ActiveEpoch     uint64
	SampleRate      int
	FrameBytes      int
	EmittedFrames   uint64
	DroppedFrames   uint64
	MaxDurationHits uint64
	RecoveredCount  uint64
	Closed          bool
}

// ListMicrophones enumerates ONLY physical/virtual microphone devices (filtering out ALL
// KindSystem loopback/monitor sources in compliance with ADR-0002).
func ListMicrophones(backend audiocapture.Backend) ([]audiocapture.Device, error) {
	var (
		all []audiocapture.Device
		err error
	)
	if backend != nil {
		all, err = backend.Devices()
	} else {
		all, err = audiocapture.Devices()
	}
	if err != nil {
		return nil, err
	}
	out := make([]audiocapture.Device, 0, len(all))
	for _, d := range all {
		if d.Kind == audiocapture.KindMicrophone && !isForbiddenSystemDeviceID(d.ID) {
			out = append(out, d)
		}
	}
	return out, nil
}

func isForbiddenSystemDeviceID(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	if low == "" {
		return false
	}
	if low == "system" || low == "default:monitor" {
		return true
	}
	if strings.HasPrefix(low, "loopback:") || strings.HasPrefix(low, "monitor:") || strings.HasSuffix(low, ".monitor") {
		return true
	}
	return false
}

func validateMicrophoneDeviceID(deviceID string, backend audiocapture.Backend) error {
	trimmed := strings.TrimSpace(deviceID)
	if trimmed == "" {
		return nil // Default system microphone only (SystemAudio=false).
	}
	if isForbiddenSystemDeviceID(trimmed) {
		return fmt.Errorf("%w: forbidden system/loopback identifier", ErrDisallowedAudioDevice)
	}
	mics, err := ListMicrophones(backend)
	if err != nil {
		return fmt.Errorf("%w: failed to enumerate microphones: %v", ErrDisallowedAudioDevice, err)
	}
	for _, d := range mics {
		if d.ID == trimmed {
			return nil
		}
	}
	return fmt.Errorf("%w: device ID not found among KindMicrophone devices", ErrDisallowedAudioDevice)
}

// MicCapturer wraps MyGo's plugins/audiocapture.Recorder strictly for read-only microphone
// input (SystemAudio ALWAYS disabled + DeviceID strictly allowlisted to KindMicrophone):
//  1. Blocks loopback/system capture even via MyGo DeviceID smuggling ("system", "loopback:*");
//  2. Zero double resampling (Recorder opens directly at target SampleRate/mono);
//  3. Zero OnSamples buffer aliasing (copied immediately into media.PCMFramer);
//  4. Zero blocking or synchronous Stop() inside OnSamples (bounded non-blocking queue + RequestStop());
//  5. Monotonic startGen ensures Abort() always wins over concurrent Start().
type MicCapturer struct {
	opts   MicOptions
	rec    *audiocapture.Recorder // Mutated/closed strictly under m.mu.
	recPtr atomic.Pointer[audiocapture.Recorder]
	framer *media.PCMFramer

	mu          sync.Mutex
	cancelMu    sync.Mutex
	capCtx      context.Context
	capCancel   context.CancelFunc
	framerMu    sync.Mutex
	startGen    atomic.Uint64
	activeEpoch atomic.Uint64
	aborted     atomic.Bool
	closed      atomic.Bool
	maxDurFired atomic.Bool
	recovering  atomic.Bool

	frameCh         chan MicFrame
	emittedFrames   atomic.Uint64
	droppedFrames   atomic.Uint64
	maxDurationHits atomic.Uint64
	recoveredCount  atomic.Uint64
	maxFramesLimit  int64
	runFrames       atomic.Int64
	notifyWg        sync.WaitGroup
}

// NewMicCapturer constructs a read-only microphone capturer with SystemAudio & loopback devices forbidden.
func NewMicCapturer(opts MicOptions) (*MicCapturer, error) {
	if opts.SampleRate <= 0 {
		opts.SampleRate = DefaultMicSampleRate
	}
	if opts.FrameDuration <= 0 {
		opts.FrameDuration = media.DefaultFrameDuration
	}
	if opts.QueueCapacity <= 0 {
		opts.QueueCapacity = defaultMicQueueCap
	}
	if err := validateMicrophoneDeviceID(opts.DeviceID, opts.Backend); err != nil {
		return nil, err
	}

	framer, err := media.NewPCMFramer(opts.SampleRate, 1, opts.FrameDuration)
	if err != nil {
		return nil, err
	}

	var maxFrames int64
	if opts.MaxDuration > 0 {
		maxFrames = int64(opts.SampleRate) * int64(opts.MaxDuration) / int64(time.Second)
		if maxFrames < 1 {
			maxFrames = 1
		}
	}

	mc := &MicCapturer{
		opts:           opts,
		framer:         framer,
		frameCh:        make(chan MicFrame, opts.QueueCapacity),
		maxFramesLimit: maxFrames,
	}

	rec, err := mc.openRecorder()
	if err != nil {
		return nil, err
	}
	mc.rec = rec
	mc.recPtr.Store(rec)
	return mc, nil
}

func (m *MicCapturer) openRecorder() (*audiocapture.Recorder, error) {
	return audiocapture.Open(audiocapture.Options{
		DeviceID:      strings.TrimSpace(m.opts.DeviceID),
		SystemAudio:   false, // ADR-0002 hard invariant: SystemAudio loopback is forbidden in M1.
		Format:        audiocapture.Format{SampleRate: m.opts.SampleRate, Channels: 1},
		FrameDuration: m.opts.FrameDuration,
		HighPass:      m.opts.HighPass,
		Backend:       m.opts.Backend,
		OnSamples:     m.onSamples,
		OnError:       m.onRecorderError,
	})
}

func (m *MicCapturer) resetCaptureContext() context.Context {
	m.cancelMu.Lock()
	if m.capCancel != nil {
		m.capCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.capCtx = ctx
	m.capCancel = cancel
	m.cancelMu.Unlock()
	return ctx
}

func (m *MicCapturer) cancelCaptureContext() {
	m.cancelMu.Lock()
	if m.capCancel != nil {
		m.capCancel()
		m.capCancel = nil
	}
	m.capCtx = nil
	m.cancelMu.Unlock()
}

func (m *MicCapturer) currentCaptureContext() context.Context {
	m.cancelMu.Lock()
	ctx := m.capCtx
	m.cancelMu.Unlock()
	return ctx
}

func (m *MicCapturer) recoveryBackoffs() []time.Duration {
	if len(m.opts.RecoveryBackoffs) > 0 {
		return m.opts.RecoveryBackoffs
	}
	return defaultMicRecoveryBackoffs
}

// onRecorderError propagates asynchronous OS audio device failures (e.g. headset unplugged
// or WASAPI AUDCLNT_E_DEVICE_INVALIDATED) without blocking the recorder thread (Audit P1-4).
// Allowlisted transient audio errors attempt serialized backoff reconnection bound to the
// current capture generation before escalating terminally (v0.5.1 Batch 1.3).
func (m *MicCapturer) onRecorderError(err error) {
	if err == nil || m.closed.Load() || m.aborted.Load() {
		return
	}
	ep := m.activeEpoch.Load()
	myGen := m.startGen.Load()
	if ep == 0 {
		return
	}
	if isRecoverableAudioTransientErr(err) {
		capCtx := m.currentCaptureContext()
		if capCtx != nil && capCtx.Err() == nil && !m.recovering.Swap(true) {
			m.notifyWg.Add(1)
			go func() {
				defer m.notifyWg.Done()
				m.recoverTransientCapture(capCtx, myGen, ep, err)
			}()
			return
		}
		// Another recovery loop is already active for this capture generation.
		return
	}
	m.failTerminalError(myGen, err)
}

func (m *MicCapturer) failTerminalError(expectedGen uint64, err error) {
	if m.closed.Load() || m.startGen.Load() != expectedGen {
		return
	}
	m.aborted.Store(true)
	m.activeEpoch.Store(0)
	if m.opts.OnError != nil {
		cb := m.opts.OnError
		m.notifyWg.Add(1)
		go func() {
			defer m.notifyWg.Done()
			cb(err)
		}()
	}
}

func (m *MicCapturer) recoverTransientCapture(capCtx context.Context, myGen, ep uint64, initialErr error) {
	defer m.recovering.Store(false)
	lastErr := initialErr

	for _, wait := range m.recoveryBackoffs() {
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-capCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		if capCtx.Err() != nil || m.closed.Load() || m.aborted.Load() || m.startGen.Load() != myGen || m.activeEpoch.Load() != ep {
			return
		}
		if m.opts.ShouldContinueRecovery != nil && !m.opts.ShouldContinueRecovery(ep) {
			return
		}

		m.mu.Lock()
		if capCtx.Err() != nil || m.closed.Load() || m.aborted.Load() || m.startGen.Load() != myGen || m.activeEpoch.Load() != ep {
			m.mu.Unlock()
			return
		}
		if m.opts.ShouldContinueRecovery != nil && !m.opts.ShouldContinueRecovery(ep) {
			m.mu.Unlock()
			return
		}
		if err := validateMicrophoneDeviceID(m.opts.DeviceID, m.opts.Backend); err != nil {
			m.mu.Unlock()
			m.failTerminalError(myGen, err)
			return
		}
		newRec, err := m.openRecorder()
		if err != nil {
			lastErr = err
			m.mu.Unlock()
			if !isRecoverableAudioTransientErr(err) {
				m.failTerminalError(myGen, err)
				return
			}
			continue
		}
		oldRec := m.rec
		m.rec = newRec
		m.recPtr.Store(newRec)
		if oldRec != nil {
			_ = oldRec.Close()
		}
		m.framerMu.Lock()
		m.framer.Reset()
		m.framerMu.Unlock()

		startErr := newRec.Start()
		if startErr != nil {
			lastErr = startErr
			m.mu.Unlock()
			if !isRecoverableAudioTransientErr(startErr) {
				m.failTerminalError(myGen, startErr)
				return
			}
			continue
		}
		// Revalidate generation AFTER newRec.Start() so concurrent Abort/Stop/Close always wins.
		if capCtx.Err() != nil || m.closed.Load() || m.aborted.Load() || m.startGen.Load() != myGen || m.activeEpoch.Load() != ep {
			newRec.RequestStop()
			m.mu.Unlock()
			return
		}
		m.recoveredCount.Add(1)
		m.mu.Unlock()
		return
	}

	// Exhausted all transient retries without recovering -> fail closed & report terminal error.
	if capCtx.Err() == nil && !m.closed.Load() && !m.aborted.Load() && m.startGen.Load() == myGen {
		m.failTerminalError(myGen, lastErr)
	}
}

// onSamples runs synchronously on Recorder's capture goroutine.
// It MUST NOT retain samples past return, block on I/O, or call synchronous rec.Stop().
func (m *MicCapturer) onSamples(samples []float32, info audiocapture.FrameInfo) {
	if len(samples) == 0 || m.closed.Load() || m.aborted.Load() {
		return
	}
	ep := m.activeEpoch.Load()
	if ep == 0 {
		return
	}

	// Enforce optional toggle-to-talk max duration guard asynchronously via RequestStop()
	// triggering immediately at exact limit (>=) so no extra callback is needed.
	hitMax := false
	if m.maxFramesLimit > 0 {
		total := m.runFrames.Add(int64(len(samples)))
		if total >= m.maxFramesLimit {
			hitMax = true
			if excess := total - m.maxFramesLimit; excess > 0 {
				if int64(len(samples)) > excess {
					samples = samples[:int64(len(samples))-excess]
				} else {
					samples = nil
				}
			}
		}
	}

	if len(samples) > 0 {
		now := time.Now()
		m.framerMu.Lock()
		if !m.aborted.Load() && m.activeEpoch.Load() == ep {
			m.framer.PushFloat32(samples, func(pkt []byte) {
				frame := MicFrame{
					Epoch:      ep,
					PCM16:      pkt,
					RMS:        media.PCM16RMSLevel(pkt),
					CapturedAt: now,
				}
				select {
				case m.frameCh <- frame:
					m.emittedFrames.Add(1)
				default:
					m.droppedFrames.Add(1)
				}
			})
		}
		m.framerMu.Unlock()
	}

	if hitMax && !m.maxDurFired.Swap(true) {
		m.maxDurationHits.Add(1)
		if rec := m.recPtr.Load(); rec != nil {
			rec.RequestStop()
		}
		if fn := m.opts.OnMaxDuration; fn != nil {
			m.notifyWg.Add(1)
			go func(epoch uint64) {
				defer m.notifyWg.Done()
				fn(epoch)
			}(ep)
		}
	}
}

// Start begins read-only microphone capture tagged with epoch (>0).
// If Abort() runs concurrently while Start() is resetting or opening hardware, Abort() wins
// via startGen and Start() returns context.Canceled without leaving recording active.
func (m *MicCapturer) Start(epoch uint64) error {
	if epoch == 0 {
		return ErrInvalidMicEpoch
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() {
		return ErrMicClosed
	}

	myGen := m.startGen.Add(1)
	m.resetCaptureContext()
	_ = m.rec.Stop()
	m.drainQueue()

	m.framerMu.Lock()
	if m.closed.Load() || m.startGen.Load() != myGen {
		m.framerMu.Unlock()
		if m.closed.Load() {
			return ErrMicClosed
		}
		return context.Canceled
	}
	m.framer.Reset()
	m.aborted.Store(false)
	m.maxDurFired.Store(false)
	m.runFrames.Store(0)
	m.activeEpoch.Store(epoch)
	m.framerMu.Unlock()

	if err := m.rec.Start(); err != nil {
		m.activeEpoch.Store(0)
		m.cancelCaptureContext()
		return err
	}

	// Revalidate generation AFTER rec.Start() in case Abort()/Close() intervened mid-start.
	// If maxDurFired already triggered on the initial chunk, Start() succeeded cleanly.
	if (m.closed.Load() || m.startGen.Load() != myGen) && !m.maxDurFired.Load() {
		m.activeEpoch.Store(0)
		m.cancelCaptureContext()
		m.rec.RequestStop()
		m.framerMu.Lock()
		m.framer.Reset()
		m.framerMu.Unlock()
		m.drainQueue()
		if m.closed.Load() {
			return ErrMicClosed
		}
		return context.Canceled
	}
	return nil
}

// StopAndCommit synchronously stops capture and returns the final silence-padded 20ms tail
// frame ONLY if the run was not aborted AND Recorder reported no fatal terminal error.
func (m *MicCapturer) StopAndCommit() (*MicFrame, error) {
	// Invalidate generation and cancel any pending transient reconnect loop BEFORE locking/stopping.
	m.startGen.Add(1)
	m.cancelCaptureContext()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() {
		return nil, ErrMicClosed
	}

	ep := m.activeEpoch.Load()
	stopErr := m.rec.Stop()
	recErr := m.rec.Err()

	m.framerMu.Lock()
	var tail *MicFrame
	if ep != 0 && !m.aborted.Load() && stopErr == nil && recErr == nil {
		if pkt := m.framer.FlushPadded(); len(pkt) > 0 {
			tail = &MicFrame{
				Epoch:      ep,
				PCM16:      pkt,
				RMS:        media.PCM16RMSLevel(pkt),
				CapturedAt: time.Now(),
			}
			m.emittedFrames.Add(1)
		}
	} else {
		m.framer.Reset()
	}
	m.activeEpoch.Store(0)
	m.framerMu.Unlock()

	if stopErr != nil {
		return nil, stopErr
	}
	if recErr != nil {
		return nil, recErr
	}
	return tail, nil
}

// Abort immediately cancels capture WITHOUT committing a tail frame, invalidates any concurrent
// Start() via startGen, clears active epoch, requests non-blocking hardware stop, resets partial
// buffers, and drains queued frames. Safe to call from UI threads, StopCoordinator, or callbacks.
func (m *MicCapturer) Abort() {
	m.startGen.Add(1)
	m.cancelCaptureContext()
	m.aborted.Store(true)
	m.activeEpoch.Store(0)
	if rec := m.recPtr.Load(); rec != nil {
		rec.RequestStop()
	}
	m.framerMu.Lock()
	m.framer.Reset()
	m.framerMu.Unlock()
	m.drainQueue()
}

// Frames exposes the bounded read-only channel of fixed 20ms PCM16LE microphone frames.
func (m *MicCapturer) Frames() <-chan MicFrame {
	return m.frameCh
}

// Stats returns a non-PII telemetry snapshot.
func (m *MicCapturer) Stats() MicStats {
	return MicStats{
		ActiveEpoch:     m.activeEpoch.Load(),
		SampleRate:      m.framer.SampleRate(),
		FrameBytes:      m.framer.FrameBytes(),
		EmittedFrames:   m.emittedFrames.Load(),
		DroppedFrames:   m.droppedFrames.Load(),
		MaxDurationHits: m.maxDurationHits.Load(),
		RecoveredCount:  m.recoveredCount.Load(),
		Closed:          m.closed.Load(),
	}
}

// Close permanently stops and releases the underlying audio capture device.
// Intentionally does NOT wait on OnMaxDuration callbacks so a callback invoking Close()
// can never self-deadlock; external callers may optionally call WaitCallbacks().
func (m *MicCapturer) Close() error {
	m.startGen.Add(1)
	m.cancelCaptureContext()
	m.mu.Lock()
	if m.closed.Swap(true) {
		m.mu.Unlock()
		return nil
	}
	m.aborted.Store(true)
	m.activeEpoch.Store(0)
	var err error
	if m.rec != nil {
		err = m.rec.Close()
		m.recPtr.Store(nil)
	}
	m.framerMu.Lock()
	m.framer.Reset()
	m.framerMu.Unlock()
	m.drainQueue()
	m.mu.Unlock()
	return err
}

// WaitCallbacks waits for any asynchronous OnMaxDuration notification goroutines to finish.
// Never call from inside OnMaxDuration itself.
func (m *MicCapturer) WaitCallbacks() {
	m.notifyWg.Wait()
}

func (m *MicCapturer) drainQueue() {
	for {
		select {
		case fr, ok := <-m.frameCh:
			if !ok {
				return
			}
			if len(fr.PCM16) > 0 {
				clear(fr.PCM16)
			}
		default:
			return
		}
	}
}

const (
	// Low-volume bounded auto-gain thresholds for quiet headset microphones (v0.7.15).
	LowVolumeGainMinRMS   = 0.003
	LowVolumeGainMaxRMS   = 0.022
	LowVolumeGainFactor   = 2.2
	LowVolumeGainMaxAbs16 = 32767.0

	// Local microphone probe classification thresholds (v0.7.15).
	MicProbeSilentMaxRMS    = 0.0025
	MicProbeLowVolumeMaxRMS = 0.020
	DefaultMicProbeDuration = 6 * time.Second
)

// DownmixStereoPCM16ToMono converts interleaved stereo PCM16LE bytes into mono PCM16LE bytes
// by averaging left and right channels with saturation clamping.
func DownmixStereoPCM16ToMono(pcm []byte) []byte {
	frameCount := len(pcm) / 4
	if frameCount <= 0 {
		return nil
	}
	out := make([]byte, frameCount*2)
	for i := 0; i < frameCount; i++ {
		left := int32(int16(binary.LittleEndian.Uint16(pcm[i*4 : i*4+2])))
		right := int32(int16(binary.LittleEndian.Uint16(pcm[i*4+2 : i*4+4])))
		avg := (left + right) / 2
		if avg > 32767 {
			avg = 32767
		} else if avg < -32767 {
			avg = -32767
		}
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(avg)))
	}
	return out
}

// ApplyBoundedLowVolumeGainPCM16 applies a gentle 2.2x gain to quiet speech-band PCM16LE
// frames (0.003 <= rms < 0.022) clamped strictly to [-32767, 32767], leaving dead silence
// (rms < 0.003) and normal/loud audio untouched so noise floor is never amplified.
func ApplyBoundedLowVolumeGainPCM16(pcm []byte) (out []byte, rms float64, boosted bool) {
	aligned := len(pcm) &^ 1
	if aligned == 0 {
		return nil, 0, false
	}
	src := pcm[:aligned]
	rms = media.PCM16RMSLevel(src)
	if rms < LowVolumeGainMinRMS || rms >= LowVolumeGainMaxRMS {
		return slices.Clone(src), rms, false
	}
	out = make([]byte, aligned)
	for i := 0; i < aligned; i += 2 {
		sample := float64(int16(binary.LittleEndian.Uint16(src[i : i+2])))
		scaled := math.Round(sample * LowVolumeGainFactor)
		if scaled > LowVolumeGainMaxAbs16 {
			scaled = LowVolumeGainMaxAbs16
		} else if scaled < -LowVolumeGainMaxAbs16 {
			scaled = -LowVolumeGainMaxAbs16
		}
		binary.LittleEndian.PutUint16(out[i:i+2], uint16(int16(scaled)))
	}
	return out, rms, true
}

// MicLocalProbeResult summarizes an in-memory, zero-disk, zero-network microphone self-test.
type MicLocalProbeResult struct {
	PeakRMS    float64
	MeanRMS    float64
	FrameCount int
	Silent     bool
	LowVolume  bool
}

// ProbeMicrophoneLocal captures microphone energy purely in memory for up to duration
// (default 6s, cancellable early), emits live RMS callbacks, zeroes every PCM buffer
// immediately after measuring, and classifies silence or low input volume.
// System/loopback DeviceIDs are rejected fail-closed via validateMicrophoneDeviceID.
func ProbeMicrophoneLocal(
	ctx context.Context,
	deviceID string,
	duration time.Duration,
	backend audiocapture.Backend,
	onLevel func(rms float64),
) (MicLocalProbeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if duration <= 0 {
		duration = DefaultMicProbeDuration
	}
	if duration > 15*time.Second {
		duration = 15 * time.Second
	}
	trimmedID := strings.TrimSpace(deviceID)
	if err := validateMicrophoneDeviceID(trimmedID, backend); err != nil {
		return MicLocalProbeResult{}, err
	}
	mc, err := NewMicCapturer(MicOptions{
		DeviceID:    trimmedID,
		SampleRate:  DefaultMicSampleRate,
		HighPass:    true,
		MaxDuration: duration,
		Backend:     backend,
	})
	if err != nil {
		return MicLocalProbeResult{}, err
	}
	var closedOnce sync.Once
	stopCapturer := func() {
		closedOnce.Do(func() {
			mc.Abort()
			_ = mc.Close()
			mc.WaitCallbacks()
		})
	}
	defer stopCapturer()
	if err := mc.Start(1); err != nil {
		return MicLocalProbeResult{}, err
	}

	timer := time.NewTimer(duration)
	defer timer.Stop()

	var (
		peakRMS float64
		sumRMS  float64
		frames  int
	)
	recordFrame := func(fr MicFrame) {
		rms := fr.RMS
		if math.IsNaN(rms) || math.IsInf(rms, 0) || rms < 0 {
			rms = 0
		}
		if len(fr.PCM16) > 0 {
			clear(fr.PCM16)
		}
		if rms > peakRMS {
			peakRMS = rms
		}
		sumRMS += rms
		frames++
		if onLevel != nil {
			onLevel(rms)
		}
	}

loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-timer.C:
			break loop
		case fr, ok := <-mc.Frames():
			if !ok {
				break loop
			}
			recordFrame(fr)
		}
	}
	// Drain any already-queued frames non-blockingly and zero their PCM bytes, then stop the
	// producer and perform a final zeroing drain via stopCapturer().
drain:
	for {
		select {
		case fr, ok := <-mc.Frames():
			if !ok {
				break drain
			}
			recordFrame(fr)
		default:
			break drain
		}
	}
	stopCapturer()

	var meanRMS float64
	if frames > 0 {
		meanRMS = sumRMS / float64(frames)
	}
	res := MicLocalProbeResult{
		PeakRMS:    peakRMS,
		MeanRMS:    meanRMS,
		FrameCount: frames,
		Silent:     peakRMS < MicProbeSilentMaxRMS,
		LowVolume:  peakRMS >= MicProbeSilentMaxRMS && peakRMS < MicProbeLowVolumeMaxRMS,
	}
	if ctx.Err() != nil && frames == 0 {
		return res, ctx.Err()
	}
	return res, nil
}
