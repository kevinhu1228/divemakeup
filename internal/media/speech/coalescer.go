package speech

import (
	"encoding/binary"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// DefaultCoalesceMaxSegments caps how many sequential local STT segments merge into one utterance.
	DefaultCoalesceMaxSegments = 4
	// DefaultCoalescePauseWindow is the maximum breath pause between segments merged into one utterance.
	DefaultCoalescePauseWindow = 680 * time.Millisecond

	// DefaultBargeInMinVoicedDuration rejects transient percussive spikes (door slam, cough, desk tap).
	DefaultBargeInMinVoicedDuration = 220 * time.Millisecond
	// DefaultBargeInMinRMS is the minimum RMS energy required to count as potential speech barge-in.
	DefaultBargeInMinRMS = 0.035
	// DefaultBargeInMinZCR rejects unvoiced low-frequency rumble (AC hum, table thump, door slam).
	DefaultBargeInMinZCR = 0.025
)

// SegmentCoalescer merges up to MaxSegments (default 4) sequential local STT transcript segments
// separated by short breath pauses (<= PauseWindow, default 680ms) or arriving while the previous
// segment's STT request was in-flight into a single space/punctuation-joined utterance in spoken order.
// It is thread-safe and discards queued segments immediately on Reset().
type SegmentCoalescer struct {
	mu          sync.Mutex
	maxSegments int
	pauseWindow time.Duration
	nowFn       func() time.Time
	segments    []string
	lastAt      time.Time
	inFlight    bool
}

// CoalescerConfig configures SegmentCoalescer.
type CoalescerConfig struct {
	MaxSegments int
	PauseWindow time.Duration
	NowFn       func() time.Time
}

// NewSegmentCoalescer returns a thread-safe SegmentCoalescer with safe defaults.
func NewSegmentCoalescer(cfg CoalescerConfig) *SegmentCoalescer {
	maxSeg := cfg.MaxSegments
	if maxSeg <= 0 {
		maxSeg = DefaultCoalesceMaxSegments
	}
	win := cfg.PauseWindow
	if win <= 0 {
		win = DefaultCoalescePauseWindow
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SegmentCoalescer{
		maxSegments: maxSeg,
		pauseWindow: win,
		nowFn:       nowFn,
	}
}

// PauseWindow returns the configured breath-pause coalescing window.
func (c *SegmentCoalescer) PauseWindow() time.Duration {
	if c == nil {
		return DefaultCoalescePauseWindow
	}
	return c.pauseWindow
}

// BeginInFlight marks an STT transcription request as currently in-flight so a subsequent
// segment arriving during transcription remains eligible to coalesce even past PauseWindow.
func (c *SegmentCoalescer) BeginInFlight() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.inFlight = true
	c.mu.Unlock()
}

// EndInFlight marks the active STT transcription request finished and updates the pause anchor.
func (c *SegmentCoalescer) EndInFlight() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.inFlight = false
	if len(c.segments) > 0 {
		c.lastAt = c.nowFn()
	}
	c.mu.Unlock()
}

// Add appends one recognized STT transcript segment.
// Returns:
//   - ready: a completed utterance ready to dispatch (either because MaxSegments was reached
//     or because a prior pending group expired before this segment arrived and !wasInFlight).
//   - pendingCount: number of segments remaining buffered awaiting either more speech or FlushExpired.
func (c *SegmentCoalescer) Add(segment string, arrivedAt time.Time, wasInFlight bool) (ready string, pendingCount int) {
	if c == nil {
		return strings.TrimSpace(segment), 0
	}
	text := strings.TrimSpace(segment)
	if text == "" {
		return "", c.Pending()
	}
	if arrivedAt.IsZero() {
		arrivedAt = c.nowFn()
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.segments) > 0 && !wasInFlight && !c.inFlight && !c.lastAt.IsZero() && arrivedAt.Sub(c.lastAt) > c.pauseWindow {
		ready = joinCoalescedSegments(c.segments)
		c.segments = c.segments[:0]
	}

	c.segments = append(c.segments, text)
	c.lastAt = arrivedAt

	if len(c.segments) >= c.maxSegments {
		merged := joinCoalescedSegments(c.segments)
		c.segments = c.segments[:0]
		c.lastAt = time.Time{}
		if ready != "" {
			return joinCoalescedSegments([]string{ready, merged}), 0
		}
		return merged, 0
	}
	return ready, len(c.segments)
}

// Flush immediately drains and returns any buffered segments joined in spoken order.
func (c *SegmentCoalescer) Flush() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.segments) == 0 {
		return ""
	}
	out := joinCoalescedSegments(c.segments)
	c.segments = c.segments[:0]
	c.lastAt = time.Time{}
	return out
}

// FlushExpired drains buffered segments iff PauseWindow has elapsed since the last segment
// and no STT request is currently in-flight.
func (c *SegmentCoalescer) FlushExpired(now time.Time) (string, bool) {
	if c == nil {
		return "", false
	}
	if now.IsZero() {
		now = c.nowFn()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.segments) == 0 || c.inFlight {
		return "", false
	}
	if !c.lastAt.IsZero() && now.Sub(c.lastAt) < c.pauseWindow {
		return "", false
	}
	out := joinCoalescedSegments(c.segments)
	c.segments = c.segments[:0]
	c.lastAt = time.Time{}
	return out, out != ""
}

// Pending returns the number of currently buffered segments.
func (c *SegmentCoalescer) Pending() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	n := len(c.segments)
	c.mu.Unlock()
	return n
}

// Reset immediately discards all queued segments and clears in-flight state.
func (c *SegmentCoalescer) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	for i := range c.segments {
		c.segments[i] = ""
	}
	c.segments = c.segments[:0]
	c.lastAt = time.Time{}
	c.inFlight = false
	c.mu.Unlock()
}

func joinCoalescedSegments(parts []string) string {
	var out string
	for _, raw := range parts {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if out == "" {
			out = s
			continue
		}
		outRunes := []rune(out)
		nextRunes := []rune(s)
		last := outRunes[len(outRunes)-1]
		first := nextRunes[0]
		if unicode.IsSpace(last) || unicode.IsSpace(first) {
			out += s
			continue
		}
		if isOpeningOrClosingJoinNoSpace(last, first) {
			out += s
			continue
		}
		if last <= unicode.MaxASCII && first <= unicode.MaxASCII &&
			(isASCIIWordRune(last) || strings.ContainsRune(",.;:!?", last)) &&
			isASCIIWordRune(first) {
			out += " " + s
			continue
		}
		out += s
	}
	return out
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func isOpeningOrClosingJoinNoSpace(last, first rune) bool {
	if strings.ContainsRune("。！？，、；：（）【】「」『』", last) || strings.ContainsRune("。！？，、；：（）【】「」『』", first) {
		return true
	}
	return false
}

// BargeInNoiseGuard prevents transient percussive spikes (< 220ms voiced duration such as
// door slams, coughs, or desk taps) and unvoiced low-frequency rumble from interrupting an
// active execution task without recognized words.
type BargeInNoiseGuard struct {
	mu          sync.Mutex
	minDuration time.Duration
	minRMS      float64
	minZCR      float64
	voicedStart time.Time
	lastVoiced  time.Time
}

// NewBargeInNoiseGuard constructs a BargeInNoiseGuard using safe default speech-band thresholds.
func NewBargeInNoiseGuard() *BargeInNoiseGuard {
	return &BargeInNoiseGuard{
		minDuration: DefaultBargeInMinVoicedDuration,
		minRMS:      DefaultBargeInMinRMS,
		minZCR:      DefaultBargeInMinZCR,
	}
}

// Reset clears any accumulated voiced onset state immediately.
func (g *BargeInNoiseGuard) Reset() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.voicedStart = time.Time{}
	g.lastVoiced = time.Time{}
	g.mu.Unlock()
}

// EvaluateFrame inspects one PCM16LE frame and returns true ONLY when sustained speech-band
// voiced energy has persisted for at least 220ms without falling back to silence/rumble.
func (g *BargeInNoiseGuard) EvaluateFrame(pcm16 []byte, now time.Time) bool {
	if g == nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	rms, zcr := pcm16RMSAndZCR(pcm16)
	isVoiced := rms >= g.minRMS && zcr >= g.minZCR

	g.mu.Lock()
	defer g.mu.Unlock()
	// Reset streak across long gaps (> 80ms) where intermediate quiet frames may have been
	// suppressed by upstream echo gating before reaching BargeInNoiseGuard.
	if !g.lastVoiced.IsZero() && now.Sub(g.lastVoiced) > 80*time.Millisecond {
		g.voicedStart = time.Time{}
		g.lastVoiced = time.Time{}
	}
	if !isVoiced {
		// Allow brief <= 40ms micro-gap within a single syllable without letting separate slams accumulate.
		if !g.lastVoiced.IsZero() && now.Sub(g.lastVoiced) <= 40*time.Millisecond {
			return false
		}
		g.voicedStart = time.Time{}
		g.lastVoiced = time.Time{}
		return false
	}
	if g.voicedStart.IsZero() {
		g.voicedStart = now
	}
	g.lastVoiced = now
	return now.Sub(g.voicedStart) >= g.minDuration
}

func pcm16RMSAndZCR(pcm []byte) (rms float64, zcr float64) {
	samples := len(pcm) / 2
	if samples <= 0 {
		return 0, 0
	}
	var (
		sumSq float64
		prev  int16
		cross int
	)
	for i := 0; i < samples; i++ {
		s := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		f := float64(s) / 32768.0
		sumSq += f * f
		if i > 0 && ((prev >= 0 && s < 0) || (prev < 0 && s >= 0)) {
			cross++
		}
		prev = s
	}
	rms = math.Sqrt(sumSq / float64(samples))
	if samples > 1 {
		zcr = float64(cross) / float64(samples-1)
	}
	return rms, zcr
}
