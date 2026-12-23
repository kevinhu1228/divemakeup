package ui

import (
	"math"
	"strings"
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
	seaGlowAlpha  float32 = 0.27 // peak of the light passing through the water while thinking
	seaGlowPeriod         = 1.7  // seconds per pass
)

// seaMood selects what the water tells the user.
type seaMood uint8

const (
	seaIdle      seaMood = iota // no water
	seaListening                // waves follow the voice
	seaThinking                 // heard you, working on it: calm water with a passing light
)

// voiceSea holds paint-time easing state. It is only touched from the owning window's paint pass.
type voiceSea struct {
	last     time.Time
	presence float32 // 0 hidden .. 1 fully risen
	level    float32 // eased microphone level
	glow     float32 // 0 none .. 1 full thinking light
	fill     ui.Path
	crest    ui.Path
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
	active := mood != seaIdle
	rms = clampUnit(rms)
	glow := float32(0)
	if mood == seaThinking {
		rms, glow = seaThinkLevel, 1
	}
	target := float32(0)
	if active {
		target = 1
	}
	if reduce {
		v.last, v.presence, v.level, v.glow = now, target, rms, glow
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
	}
	tau := 260 * time.Millisecond // fall slowly
	if rms > v.level {
		tau = 55 * time.Millisecond // rise with the syllable
	}
	v.level = approach(v.level, rms, dt, tau)
	if v.presence == 0 {
		v.level, v.glow = 0, 0
		v.last = time.Time{}
		return false
	}
	return true
}

func (l seaLayer) surfaceY(r ui.Rect, x float32, level, presence float32, t float64) float32 {
	a := 2*math.Pi*float64(x)/l.waveLen + t*l.speed + l.phase
	wave := 0.72*math.Sin(a) + 0.28*math.Sin(a*2.3+l.phase)
	depth := l.base + l.swell*level
	amp := l.amp * (0.22 + 0.78*level)
	return r.Y + r.H - r.H*presence*(depth+amp*float32(wave))
}

// paintGlow sweeps a soft light from left to right behind the waves, where text keeps its contrast.
func (v *voiceSea) paintGlow(p *ui.Painter, r ui.Rect, t float64) {
	half := r.W * 0.24
	pos := float32(math.Mod(t, seaGlowPeriod) / seaGlowPeriod)
	mid := r.X - half + (r.W+2*half)*pos
	peak := tokSkyFoam.Alpha(seaGlowAlpha * v.glow * v.presence)
	none := tokSkyFoam.Alpha(0)
	p.FillGradient(ui.Rect{X: mid - half, Y: r.Y, W: half, H: r.H}, ui.LinearGradient{From: none, To: peak, Angle: 90}, 0)
	p.FillGradient(ui.Rect{X: mid, Y: r.Y, W: half, H: r.H}, ui.LinearGradient{From: peak, To: none, Angle: 90}, 0)
}

func (v *voiceSea) paint(p *ui.Painter, r ui.Rect, radius float32, t float64, reduce bool) {
	level := max(v.level, seaQuietLevel)
	p.Clip(r, radius, func() {
		// Thinking mode: sleek bottom-edge Klein Cobalt scan bar.
		if v.glow > 0.5 {
			barH := float32(3)
			barRect := ui.Rect{X: r.X, Y: r.Y + r.H - barH, W: r.W, H: barH}
			p.Fill(barRect, tokSkyFoam.Alpha(0.28*v.presence), 0)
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
			bottom, right := r.Y+r.H, r.X+r.W
			px, py := float32(0), l.surfaceY(r, 0, level, v.presence, t)
			v.fill.Reset().MoveTo(r.X, bottom).LineTo(r.X, py)
			v.crest.Reset().MoveTo(r.X, py)
			for px < r.W {
				x := min(px+seaStepDIP, r.W)
				y := l.surfaceY(r, x, level, v.presence, t)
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
	sea := &voiceSea{}
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if p == nil || r.Empty() {
			return
		}
		mood := seaIdle
		if moodFn != nil {
			mood = moodFn()
		}
		reduce := p.ReduceMotion() || (reduceMotionFn != nil && reduceMotionFn())
		var rms float32
		if rmsFn != nil {
			rms = rmsFn()
		}
		now := p.Now()
		moving := sea.advance(now, mood, rms, reduce)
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
	if moodFn != nil {
		ui.Watch(moodFn, func(_, _ seaMood) { el.Repaint() })
	}
	if rmsFn != nil {
		ui.Watch(rmsFn, func(_, _ float32) { el.Repaint() })
	}
	if reduceMotionFn != nil {
		ui.Watch(reduceMotionFn, func(_, _ bool) { el.Repaint() })
	}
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
