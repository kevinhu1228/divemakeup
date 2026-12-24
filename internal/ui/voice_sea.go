package ui

import (
	"encoding/binary"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Nordic Sculpted Ceramic island tokens: matte pearl-white / obsidian ceramic shell with crisp
// brushed-silver rim and Klein Cobalt (#1B5CFF) acoustic feedback.
var (
	tokSkySurface = s.LightDark(s.RGBA(248, 247, 244, 0.97), s.RGBA(27, 32, 43, 0.96))
	tokSkyRim     = s.LightDark(s.RGBA(20, 24, 33, 0.14), s.RGBA(255, 255, 255, 0.14))
	tokSkyInk     = tokInkPrimary
	tokSkyMuted   = tokInkMuted
	tokSkyDeep    = tokSignalInk
	tokSkyFoam    = s.Hex("#1B5CFF")
)

type seaLayer struct {
	fill       s.Color
	fillAlpha  float32
	base       float32 // resting depth of the wave ribbon from bottom
	swell      float32 // extra height at full volume
	amp        float32 // wave amplitude at full volume
	waveLen    float64 // DIP per wave
	speed      float64 // radians per second
	phase      float64
	crestAlpha float32
}

var seaLayers = [3]seaLayer{
	{fill: s.Hex("#1B5CFF"), fillAlpha: 0.12, base: 0.24, swell: 0.26, amp: 0.18, waveLen: 118, speed: 2.2, phase: 0.0, crestAlpha: 0.42},
	{fill: s.Hex("#2563EB"), fillAlpha: 0.16, base: 0.17, swell: 0.20, amp: 0.15, waveLen: 88, speed: -2.8, phase: 1.8, crestAlpha: 0.62},
	{fill: s.Hex("#3B82F6"), fillAlpha: 0.22, base: 0.11, swell: 0.16, amp: 0.12, waveLen: 68, speed: 3.5, phase: 3.9, crestAlpha: 0.95},
}

const (
	seaStepDIP     float32 = 6
	seaQuietLevel  float32 = 0.10 // an open microphone in a silent room still shows living water
	seaMaxFrameGap         = 100 * time.Millisecond

	seaThinkLevel float32 = 0.16 // calm water while the model works
	seaGlowAlpha  float32 = 0.28 // ambient Klein Cobalt scan-track opacity while thinking
	seaGlowPeriod         = 1.7  // seconds per pass
)

// seaMood selects what the water tells the user.
type seaMood uint8

const (
	seaIdle      seaMood = iota // no water
	seaListening                // waves follow the voice
	seaThinking                 // heard you, working on it: calm water with a passing light
)

// SeaBands carries normalized low/mid/high acoustic band energies in [0, 1] for driving the
// 3 Klein Cobalt wave layers of VoiceSea independently.
type SeaBands struct {
	Low  float32
	Mid  float32
	High float32
}

const (
	seaDefaultSampleRate = 16000
	seaLowCutoffHz       = 300.0
	seaMidCutoffHz       = 1800.0
	seaBandAttackTau     = 55 * time.Millisecond
	seaBandReleaseTau    = 260 * time.Millisecond
	seaBandQuantMax      = 1023
)

// BandEnergyExtractor decomposes mono PCM16LE audio into 3 frequency bands (low, mid, high)
// using lightweight first-order RC filters with smooth attack/release envelopes.
// Zero external dependencies and zero heap allocations per frame.
type BandEnergyExtractor struct {
	sampleRate int
	alphaLow   float64
	alphaMid   float64
	lpLow      float64
	lpMid      float64
	smoothed   SeaBands
	hasSample  bool
}

// NewBandEnergyExtractor constructs a 3-band energy extractor for sampleRate Hz (defaults to 16kHz).
func NewBandEnergyExtractor(sampleRate int) *BandEnergyExtractor {
	e := &BandEnergyExtractor{}
	e.configure(sampleRate)
	return e
}

func (e *BandEnergyExtractor) configure(sampleRate int) {
	if sampleRate <= 0 {
		sampleRate = seaDefaultSampleRate
	}
	if e.sampleRate == sampleRate {
		return
	}
	e.sampleRate = sampleRate
	e.alphaLow = 1.0 - math.Exp(-2.0*math.Pi*seaLowCutoffHz/float64(sampleRate))
	e.alphaMid = 1.0 - math.Exp(-2.0*math.Pi*seaMidCutoffHz/float64(sampleRate))
}

// Reset zeroes filter state and smoothed band envelopes.
func (e *BandEnergyExtractor) Reset() {
	if e == nil {
		return
	}
	e.lpLow = 0
	e.lpMid = 0
	e.smoothed = SeaBands{}
	e.hasSample = false
}

// FeedPCM16 computes smoothed (low, mid, high) normalized energies in [0, 1] from one mono PCM16LE frame.
func (e *BandEnergyExtractor) FeedPCM16(pcm []byte, sampleRate int) SeaBands {
	if e == nil {
		return SeaBands{}
	}
	e.configure(sampleRate)
	n := len(pcm) / 2
	if n == 0 {
		return e.smoothed
	}
	var sumLow, sumMid, sumHigh float64
	lpLow := e.lpLow
	lpMid := e.lpMid
	aLow := e.alphaLow
	aMid := e.alphaMid
	for i := 0; i < n; i++ {
		raw := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		x := float64(raw) / 32768.0
		lpLow += aLow * (x - lpLow)
		lpMid += aMid * (x - lpMid)
		low := lpLow
		mid := lpMid - lpLow
		high := x - lpMid
		sumLow += low * low
		sumMid += mid * mid
		sumHigh += high * high
	}
	e.lpLow = lpLow
	e.lpMid = lpMid

	invN := 1.0 / float64(n)
	rawLow := normalizeRMSLevel(math.Sqrt(sumLow * invN))
	rawMid := normalizeRMSLevel(math.Sqrt(sumMid * invN))
	rawHigh := normalizeRMSLevel(math.Sqrt(sumHigh * invN))

	frameDur := time.Duration(float64(n) / float64(e.sampleRate) * float64(time.Second))
	if frameDur < time.Millisecond {
		frameDur = 16 * time.Millisecond
	}
	if frameDur > seaMaxFrameGap {
		frameDur = seaMaxFrameGap
	}
	e.smoothed.Low = smoothBandValue(e.smoothed.Low, rawLow, frameDur)
	e.smoothed.Mid = smoothBandValue(e.smoothed.Mid, rawMid, frameDur)
	e.smoothed.High = smoothBandValue(e.smoothed.High, rawHigh, frameDur)
	e.hasSample = true
	return e.smoothed
}

func smoothBandValue(cur, target float32, dt time.Duration) float32 {
	target = clampUnit(target)
	tau := seaBandReleaseTau
	if target > cur {
		tau = seaBandAttackTau
	}
	return clampUnit(approach(cur, target, dt, tau))
}

func quantizeBand(v float32) uint64 {
	u := clampUnit(v)
	q := uint64(math.Round(float64(u) * seaBandQuantMax))
	if q > seaBandQuantMax {
		return seaBandQuantMax
	}
	return q
}

func packSeaBandsState(epoch uint32, b SeaBands, valid bool) uint64 {
	var vBit uint64
	if valid {
		vBit = 1 << 30
	}
	payload := vBit |
		(quantizeBand(b.High) << 20) |
		(quantizeBand(b.Mid) << 10) |
		quantizeBand(b.Low)
	return (uint64(epoch) << 32) | payload
}

func unpackSeaBandsState(packed uint64) (epoch uint32, b SeaBands, valid bool) {
	epoch = uint32(packed >> 32)
	valid = (packed & (1 << 30)) != 0
	if !valid {
		return epoch, SeaBands{}, false
	}
	low := float32(packed&seaBandQuantMax) / seaBandQuantMax
	mid := float32((packed>>10)&seaBandQuantMax) / seaBandQuantMax
	high := float32((packed>>20)&seaBandQuantMax) / seaBandQuantMax
	return epoch, SeaBands{Low: low, Mid: mid, High: high}, true
}

// AtomicSeaBands is a thread-safe side-tap that stores the latest 3-band PCM16 acoustic energies
// tagged with capture epoch in a single atomic.Uint64 for lock-free UI reads.
type AtomicSeaBands struct {
	mu        sync.Mutex
	extractor *BandEnergyExtractor
	state     atomic.Uint64
}

// NewAtomicSeaBands creates a zeroed 3-band acoustic side-tap.
func NewAtomicSeaBands() *AtomicSeaBands {
	return &AtomicSeaBands{
		extractor: NewBandEnergyExtractor(seaDefaultSampleRate),
	}
}

// Reset zeroes the filter state and marks the given epoch with no valid band sample yet.
func (a *AtomicSeaBands) Reset(epoch uint64) {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.extractor != nil {
		a.extractor.Reset()
	}
	a.state.Store(packSeaBandsState(uint32(epoch), SeaBands{}, false))
	a.mu.Unlock()
}

// FeedPCM16 processes one mono PCM16LE frame into smoothed 3-band energies and publishes them atomically.
func (a *AtomicSeaBands) FeedPCM16(epoch uint64, pcm []byte, sampleRate int) SeaBands {
	if a == nil || len(pcm) < 2 {
		return SeaBands{}
	}
	a.mu.Lock()
	if a.extractor == nil {
		a.extractor = NewBandEnergyExtractor(sampleRate)
	}
	bands := a.extractor.FeedPCM16(pcm, sampleRate)
	a.state.Store(packSeaBandsState(uint32(epoch), bands, true))
	a.mu.Unlock()
	return bands
}

// BandsForEpoch returns the latest band energies only when epoch matches and valid PCM bands were observed.
func (a *AtomicSeaBands) BandsForEpoch(activeEpoch uint64) (SeaBands, bool) {
	if a == nil {
		return SeaBands{}, false
	}
	ep, b, valid := unpackSeaBandsState(a.state.Load())
	if !valid || ep != uint32(activeEpoch) {
		return SeaBands{}, false
	}
	return b, true
}

// PostCoalesced dispatches the latest band energies to the owning UI thread without holding audio locks.
func (a *AtomicSeaBands) PostCoalesced(postFn func(func()), expectedEpoch uint64, currentEpochFn func() uint64, bandsSig *ui.Signal[SeaBands], hasSig *ui.Signal[bool]) {
	if a == nil || postFn == nil || bandsSig == nil || hasSig == nil {
		return
	}
	postFn(func() {
		if currentEpochFn != nil {
			cur := currentEpochFn()
			if cur != expectedEpoch {
				if cur == 0 {
					bandsSig.Set(SeaBands{})
					hasSig.Set(false)
				}
				return
			}
		}
		b, valid := a.BandsForEpoch(expectedEpoch)
		if !valid {
			bandsSig.Set(SeaBands{})
			hasSig.Set(false)
			return
		}
		bandsSig.Set(b)
		hasSig.Set(true)
	})
}

// voiceSea holds paint-time easing state. It is only touched from the owning window's paint pass.
type voiceSea struct {
	last       time.Time
	presence   float32 // 0 hidden .. 1 fully risen
	level      float32 // eased microphone level
	bandLevels [3]float32
	hasBands   bool
	glow       float32 // 0 none .. 1 full thinking light
	fill       ui.Path
	crest      ui.Path
}

func clampUnit(v float32) float32 {
	f := float64(v)
	if math.IsNaN(f) || v <= 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// approach eases cur toward target with a frame-rate independent time constant.
func approach(cur, target float32, dt, tau time.Duration) float32 {
	if tau <= 0 {
		return target
	}
	next := cur + (target-cur)*float32(1-math.Exp(-float64(dt)/float64(tau)))
	if d := next - target; d < 0.004 && d > -0.004 {
		return target
	}
	return next
}

// advance moves the sea to now and reports whether it still needs animation frames.
func (v *voiceSea) advance(now time.Time, mood seaMood, rms float32, reduce bool) bool {
	return v.advanceWithBands(now, mood, rms, SeaBands{}, false, reduce)
}

// advanceWithBands eases scalar RMS and optional 3-band energies (low, mid, high).
// When hasBands is false, voiceSea seamlessly uses the original single-scalar wave algorithm.
func (v *voiceSea) advanceWithBands(now time.Time, mood seaMood, rms float32, bands SeaBands, hasBands bool, reduce bool) bool {
	active := mood != seaIdle
	rms = clampUnit(rms)
	targets := [3]float32{
		clampUnit(bands.Low),
		clampUnit(bands.Mid),
		clampUnit(bands.High),
	}
	useBands := hasBands && mood == seaListening
	if useBands && rms == 0 {
		rms = max(targets[0], max(targets[1], targets[2]))
	}
	glow := float32(0)
	if mood == seaThinking {
		rms, glow = seaThinkLevel, 1
		useBands = false
	}
	target := float32(0)
	if active {
		target = 1
	}
	if reduce {
		v.last, v.presence, v.level, v.glow = now, target, rms, glow
		v.hasBands = useBands
		if useBands {
			v.bandLevels = targets
		} else {
			v.bandLevels = [3]float32{rms, rms, rms}
		}
		return false
	}
	dt := now.Sub(v.last)
	if v.last.IsZero() || dt < 0 {
		dt = 16 * time.Millisecond
	}
	dt = min(dt, seaMaxFrameGap)
	v.last = now
	v.presence = approach(v.presence, target, dt, 110*time.Millisecond)
	v.glow = approach(v.glow, glow, dt, 180*time.Millisecond)
	if !active {
		rms = 0
		targets = [3]float32{}
	}
	tau := seaBandReleaseTau // fall slowly
	if rms > v.level {
		tau = seaBandAttackTau // rise with the syllable
	}
	v.level = approach(v.level, rms, dt, tau)
	if useBands {
		if !v.hasBands {
			v.bandLevels = [3]float32{v.level, v.level, v.level}
		}
		v.hasBands = true
		for i := range 3 {
			bTau := seaBandReleaseTau
			if targets[i] > v.bandLevels[i] {
				bTau = seaBandAttackTau
			}
			v.bandLevels[i] = approach(v.bandLevels[i], targets[i], dt, bTau)
		}
	} else if !active {
		for i := range 3 {
			v.bandLevels[i] = approach(v.bandLevels[i], 0, dt, seaBandReleaseTau)
		}
	} else {
		v.hasBands = false
		v.bandLevels = [3]float32{v.level, v.level, v.level}
	}
	if v.presence == 0 {
		v.level, v.glow = 0, 0
		v.bandLevels = [3]float32{}
		v.hasBands = false
		v.last = time.Time{}
		return false
	}
	return true
}

func (l seaLayer) surfaceY(r ui.Rect, x float32, level, presence float32, t float64) float32 {
	return l.surfaceYWithPhase(r, x, level, presence, t, 0)
}

func (l seaLayer) surfaceYWithPhase(r ui.Rect, x float32, level, presence float32, t float64, phaseShift float64) float32 {
	a := 2*math.Pi*float64(x)/l.waveLen + t*l.speed + l.phase + phaseShift
	wave := 0.72*math.Sin(a) + 0.28*math.Sin(a*2.3+l.phase+phaseShift)
	depth := l.base + l.swell*level
	amp := l.amp * (0.22 + 0.78*level)
	return r.Y + r.H - r.H*presence*(depth+amp*float32(wave))
}

func (v *voiceSea) paint(p *ui.Painter, r ui.Rect, radius float32, t float64, reduce bool) {
	level := max(v.level, seaQuietLevel)
	p.Clip(r, radius, func() {
		// Thinking mode: sleek bottom-edge Klein Cobalt scan bar.
		if v.glow > 0.5 {
			barH := float32(3)
			barRect := ui.Rect{X: r.X, Y: r.Y + r.H - barH, W: r.W, H: barH}
			p.Fill(barRect, tokSkyFoam.Alpha(seaGlowAlpha*v.presence), 0)
			if !reduce {
				half := r.W * 0.26
				pos := float32(math.Mod(t, seaGlowPeriod) / seaGlowPeriod)
				mid := r.X - half + (r.W+2*half)*pos
				peak := tokSkyFoam.Alpha(0.95 * v.glow * v.presence)
				none := tokSkyFoam.Alpha(0)
				p.FillGradient(ui.Rect{X: mid - half, Y: r.Y + r.H - barH, W: half, H: barH}, ui.LinearGradient{From: none, To: peak, Angle: 90}, 0)
				p.FillGradient(ui.Rect{X: mid, Y: r.Y + r.H - barH, W: half, H: barH}, ui.LinearGradient{From: peak, To: none, Angle: 90}, 0)
			} else {
				p.Fill(barRect, tokSkyFoam.Alpha(0.85*v.presence), 0)
			}
			return
		}
		if reduce {
			// Reduced-motion listening: calm static Klein Cobalt level bar (zero wave motion, still tracks real MicRMS).
			barH := 3 + 12*level
			p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - barH, W: r.W, H: barH}, tokSkyFoam.Alpha(0.20*v.presence), 0)
			p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - barH, W: r.W, H: 2.5}, tokSkyFoam.Alpha(0.92*v.presence), 0)
			return
		}
		for i, l := range seaLayers {
			layerLevel := level
			phaseShift := 0.0
			if v.hasBands {
				layerLevel = max(v.bandLevels[i], seaQuietLevel)
				phaseShift = float64(v.bandLevels[i]) * (0.45 + 0.15*float64(i))
			}
			bottom, right := r.Y+r.H, r.X+r.W
			px, py := float32(0), l.surfaceYWithPhase(r, 0, layerLevel, v.presence, t, phaseShift)
			v.fill.Reset().MoveTo(r.X, bottom).LineTo(r.X, py)
			v.crest.Reset().MoveTo(r.X, py)
			for px < r.W {
				x := min(px+seaStepDIP, r.W)
				y := l.surfaceYWithPhase(r, x, layerLevel, v.presence, t, phaseShift)
				mx, my := r.X+(px+x)*0.5, (py+y)*0.5
				v.fill.QuadTo(r.X+px, py, mx, my)
				v.crest.QuadTo(r.X+px, py, mx, my)
				px, py = x, y
			}
			v.crest.LineTo(right, py)
			v.fill.LineTo(right, py).LineTo(right, bottom).Close()
			p.FillPath(&v.fill, l.fill.Alpha(l.fillAlpha*v.presence))
			strokeW := float32(1.4)
			crestCol := s.Hex("#3B82F6")
			if i == len(seaLayers)-1 {
				strokeW = 2.0
				crestCol = s.Hex("#1B5CFF")
			}
			p.StrokePath(&v.crest, strokeW, crestCol.Alpha(l.crestAlpha*v.presence))
		}
	})
}

// AttachVoiceSea floods el with water that follows the real microphone level while listening
// and turns into calm, lit water while thinking.
// It never changes layout or window size, so a hold-to-talk press keeps its pointer target in place.
func AttachVoiceSea(el ui.Element, radius float32, moodFn func() seaMood, rmsFn func() float32, reduceMotionFn func() bool) ui.Element {
	return AttachVoiceSeaWithBands(el, radius, moodFn, rmsFn, nil, reduceMotionFn)
}

// AttachVoiceSeaWithBands attaches VoiceSea driven by optional 3-band PCM16 energies (low, mid, high).
// When bandsFn is nil or returns hasBands=false, it seamlessly degrades to single-scalar RMS rendering.
func AttachVoiceSeaWithBands(el ui.Element, radius float32, moodFn func() seaMood, rmsFn func() float32, bandsFn func() (SeaBands, bool), reduceMotionFn func() bool) ui.Element {
	sea := &voiceSea{}
	// Cache latest reactive values via ui.Watch (which runs compute immediately in its own
	// tracking scope without subscribing the enclosing ui.Dynamic) so Draw() never calls .Get().
	curMood := seaIdle
	if moodFn != nil {
		ui.Watch(moodFn, func(next, _ seaMood) {
			curMood = next
			el.Repaint()
		})
	}
	var curRMS float32
	if rmsFn != nil {
		ui.Watch(rmsFn, func(next, _ float32) {
			curRMS = next
			el.Repaint()
		})
	}
	var curBands SeaBands
	curHasBands := false
	if bandsFn != nil {
		type bandSnapshot struct {
			bands SeaBands
			ok    bool
		}
		ui.Watch(func() bandSnapshot {
			b, ok := bandsFn()
			return bandSnapshot{bands: b, ok: ok}
		}, func(next, _ bandSnapshot) {
			curBands = next.bands
			curHasBands = next.ok
			el.Repaint()
		})
	}
	curReduce := false
	if reduceMotionFn != nil {
		ui.Watch(reduceMotionFn, func(next, _ bool) {
			curReduce = next
			el.Repaint()
		})
	}
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if p == nil || r.Empty() {
			return
		}
		mood := curMood
		reduce := p.ReduceMotion() || curReduce
		rms := curRMS
		now := p.Now()
		moving := sea.advanceWithBands(now, mood, rms, curBands, curHasBands, reduce)
		if sea.presence <= 0 {
			return
		}
		var t float64
		if !reduce {
			t = math.Mod(float64(now.UnixNano())/1e9, 3600)
		}
		sea.paint(p, r, min(radius, r.H*0.5), t, reduce)
		if moving {
			if mood != seaThinking && (sea.level > seaQuietLevel || mood == seaIdle) {
				p.AnimationFrameRate(60)
			} else {
				p.AnimationFrameRate(30)
			}
		}
	})
	return el
}

// AttachExecAurora attaches a low-overhead 30fps Klein Cobalt aurora sweep bar and subtle rim
// shimmer to the executing floating capsule. Honors ReduceMotion by falling back to a calm static
// accent bar without requesting continuous frames. Reads reactive state via ui.Watch so Draw()
// never subscribes the enclosing ui.Dynamic.
func AttachExecAurora(el ui.Element, radius float32, activeFn func() bool, reduceMotionFn func() bool) ui.Element {
	curActive := false
	if activeFn != nil {
		ui.Watch(activeFn, func(next, _ bool) {
			curActive = next
			el.Repaint()
		})
	}
	curReduce := false
	if reduceMotionFn != nil {
		ui.Watch(reduceMotionFn, func(next, _ bool) {
			curReduce = next
			el.Repaint()
		})
	}
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if p == nil || r.Empty() || !curActive {
			return
		}
		reduce := p.ReduceMotion() || curReduce
		rad := min(radius, r.H*0.5)
		p.Clip(r, rad, func() {
			barH := float32(3.5)
			barY := r.Y + r.H - barH
			track := ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}
			p.Fill(track, tokSkyFoam.Alpha(0.18), 0)
			if reduce {
				p.Fill(track, tokSkyFoam.Alpha(0.82), 0)
				return
			}
			now := p.Now()
			t := math.Mod(float64(now.UnixNano())/1e9, 3600)
			half := r.W * 0.28
			pos := float32(math.Mod(t, seaGlowPeriod) / seaGlowPeriod)
			mid := r.X - half + (r.W+2*half)*pos
			none := tokSkyFoam.Alpha(0)
			peak := tokSkyFoam.Alpha(0.95)
			cyanPeak := s.Hex("#38BDF8").Alpha(0.65)
			p.FillGradient(ui.Rect{X: mid - half, Y: barY, W: half, H: barH}, ui.LinearGradient{From: none, To: peak, Angle: 90}, 0)
			p.FillGradient(ui.Rect{X: mid, Y: barY, W: half, H: barH}, ui.LinearGradient{From: peak, To: none, Angle: 90}, 0)
			// Subtle upper inner sheen sweeps softly across the capsule top rim.
			sheenY := r.Y
			sheenH := float32(2)
			p.FillGradient(ui.Rect{X: mid - half*0.7, Y: sheenY, W: half * 0.7, H: sheenH}, ui.LinearGradient{From: none, To: cyanPeak, Angle: 90}, 0)
			p.FillGradient(ui.Rect{X: mid, Y: sheenY, W: half * 0.7, H: sheenH}, ui.LinearGradient{From: cyanPeak, To: none, Angle: 90}, 0)
		})
		if !reduce {
			p.AnimationFrameRate(30)
		}
	})
	return el
}

// heardTail keeps the newest words of a growing transcript that fit in maxUnits
// (one unit per ASCII rune, two per wide rune), so the user always sees what was just heard.
func heardTail(text string, maxUnits int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	units := 0
	for i := len(runes) - 1; i >= 0; i-- {
		w := 1
		if runes[i] > 0x7F {
			w = 2
		}
		if units+w > maxUnits {
			tail := string(runes[i+1:])
			if i+1 < len(runes) && runes[i] != ' ' && runes[i] <= 0x7F && runes[i+1] <= 0x7F {
				// Do not start in the middle of a Latin word unless it is the only word.
				if cut := strings.IndexByte(tail, ' '); cut >= 0 {
					tail = tail[cut+1:]
				}
			}
			return "…" + strings.TrimSpace(tail)
		}
		units += w
	}
	return string(runes)
}
