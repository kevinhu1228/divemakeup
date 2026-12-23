package ui

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Skylight tokens: the floating island is deep sea water with near-white ink in both themes.
// Sea layers stay dark enough that tokSkyInk keeps WCAG AA contrast while a wave passes behind it.
var (
	tokSkySurface = s.LightDark(s.RGBA(4, 70, 102, 0.97), s.RGBA(9, 34, 54, 0.95))
	tokSkyRim     = s.LightDark(s.RGBA(143, 233, 255, 0.30), s.RGBA(124, 203, 240, 0.26))
	tokSkyInk     = s.LightDark(s.Hex("#F5FCFF"), s.Hex("#EAF4FA"))
	tokSkyMuted   = s.LightDark(s.Hex("#BEDCE6"), s.Hex("#A3BCCB"))
	tokSkyDeep    = s.Hex("#063A52")
	tokSkyFoam    = s.Hex("#8FE9FF")
)

type seaLayer struct {
	fill       s.Color
	base       float32 // resting depth of the water line, as a fraction of height from the bottom
	swell      float32 // extra depth at full volume
	amp        float32 // wave height at full volume, as a fraction of height
	waveLen    float64 // DIP per wave
	speed      float64 // radians per second
	phase      float64
	crestAlpha float32
}

var seaLayers = [3]seaLayer{
	{fill: s.Hex("#127090"), base: 0.26, swell: 0.26, amp: 0.20, waveLen: 118, speed: 2.1, phase: 0.0, crestAlpha: 0.24},
	{fill: s.Hex("#0F617F"), base: 0.19, swell: 0.20, amp: 0.17, waveLen: 92, speed: -2.7, phase: 1.9, crestAlpha: 0.18},
	{fill: s.Hex("#0C526E"), base: 0.12, swell: 0.13, amp: 0.13, waveLen: 74, speed: 3.4, phase: 4.1, crestAlpha: 0.62},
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
		if v.glow > 0 && !reduce {
			v.paintGlow(p, r, t)
		}
		for _, l := range seaLayers {
			bottom, right := r.Y+r.H, r.X+r.W
			px, py := float32(0), l.surfaceY(r, 0, level, v.presence, t)
			v.fill.Reset().MoveTo(r.X, bottom).LineTo(r.X, py)
			v.crest.Reset().MoveTo(r.X, py)
			// Quadratic segments through the midpoints keep the crest smooth at a coarse step.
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
			p.FillPath(&v.fill, l.fill.Alpha(v.presence))
			p.StrokePath(&v.crest, 1.25, tokSkyFoam.Alpha(l.crestAlpha*v.presence))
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
