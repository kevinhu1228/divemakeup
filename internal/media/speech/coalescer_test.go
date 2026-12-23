package speech

import (
	"encoding/binary"
	"math"
	"sync"
	"testing"
	"time"
)

func TestSegmentCoalescer_BreathPauseMax4AndInFlight(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	now := t0
	c := NewSegmentCoalescer(CoalescerConfig{
		MaxSegments: 4,
		PauseWindow: 680 * time.Millisecond,
		NowFn:       func() time.Time { return now },
	})

	// 1. Short breath pauses <= 680ms merge cleanly in spoken order.
	if ready, pend := c.Add("open", t0, false); ready != "" || pend != 1 {
		t.Fatalf("seg1 = (%q, %d), want (\"\", 1)", ready, pend)
	}
	if ready, pend := c.Add("Safari", t0.Add(500*time.Millisecond), false); ready != "" || pend != 2 {
		t.Fatalf("seg2 = (%q, %d), want (\"\", 2)", ready, pend)
	}
	if ready, pend := c.Add("and search", t0.Add(1100*time.Millisecond), false); ready != "" || pend != 3 {
		t.Fatalf("seg3 = (%q, %d), want (\"\", 3)", ready, pend)
	}
	// 4th segment triggers immediate emission (<= 4 cap).
	ready, pend := c.Add("weather", t0.Add(1700*time.Millisecond), false)
	if ready != "open Safari and search weather" || pend != 0 {
		t.Fatalf("seg4 = (%q, %d), want (\"open Safari and search weather\", 0)", ready, pend)
	}

	// 2. Arriving while previous STT request was in-flight coalesces even past 680ms.
	c.BeginInFlight()
	if r, p := c.Add("打开", t0.Add(2*time.Second), false); r != "" || p != 1 {
		t.Fatalf("zh seg1 = (%q, %d)", r, p)
	}
	if r, p := c.Add("浏览器", t0.Add(4*time.Second), true); r != "" || p != 2 {
		t.Fatalf("zh seg2 in-flight should coalesce, got (%q, %d)", r, p)
	}
	c.EndInFlight()
	if got, ok := c.FlushExpired(now.Add(600 * time.Millisecond)); ok || got != "" {
		t.Fatalf("expected not expired yet, got (%q, %v)", got, ok)
	}
	if got := c.Flush(); got != "打开浏览器" {
		t.Fatalf("zh flush = %q, want 打开浏览器", got)
	}

	// 3. Gap > 680ms without in-flight flushes previous group and buffers new segment.
	c.Add("first", t0, false)
	ready, pend = c.Add("second", t0.Add(900*time.Millisecond), false)
	if ready != "first" || pend != 1 {
		t.Fatalf("expired gap = (%q, %d), want (\"first\", 1)", ready, pend)
	}

	// 4. Reset discards queued segments immediately.
	c.Reset()
	if c.Pending() != 0 || c.Flush() != "" {
		t.Fatal("Reset must discard all buffered segments")
	}
}

func TestSegmentCoalescer_ConcurrentSafety(t *testing.T) {
	c := NewSegmentCoalescer(CoalescerConfig{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			now := time.Now()
			for j := 0; j < 25; j++ {
				c.BeginInFlight()
				c.Add("word", now.Add(time.Duration(j)*10*time.Millisecond), j%2 == 0)
				c.EndInFlight()
				if j%5 == 0 {
					c.FlushExpired(now.Add(time.Second))
				}
				if j%11 == 0 {
					c.Reset()
				}
			}
		}()
	}
	wg.Wait()
	c.Reset()
}

func makeSinePCM16(freqHz, sampleRate int, amp float64, dur time.Duration) []byte {
	n := int(float64(sampleRate) * dur.Seconds())
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := amp * math.Sin(2*math.Pi*float64(freqHz)*float64(i)/float64(sampleRate))
		s := int16(math.Round(v * 32767.0))
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(s))
	}
	return buf
}

func TestBargeInNoiseGuard_RejectsTransientSpikeAndRumble(t *testing.T) {
	g := NewBargeInNoiseGuard()
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	// 1. Percussive door slam / cough spike (< 220ms) must NOT trigger barge-in.
	speechFrame := makeSinePCM16(500, 16000, 0.4, 20*time.Millisecond)
	for i := 0; i < 6; i++ { // 120ms total
		if g.EvaluateFrame(speechFrame, t0.Add(time.Duration(i)*20*time.Millisecond)) {
			t.Fatalf("transient 120ms spike must not trigger barge-in at frame %d", i)
		}
	}
	g.Reset()

	// 2. Sustained unvoiced low-frequency rumble (60 Hz hum, very low ZCR) must NOT trigger barge-in.
	rumbleFrame := makeSinePCM16(60, 16000, 0.4, 20*time.Millisecond)
	for i := 0; i < 20; i++ { // 400ms
		if g.EvaluateFrame(rumbleFrame, t0.Add(time.Duration(i)*20*time.Millisecond)) {
			t.Fatalf("low-frequency rumble must not trigger barge-in at frame %d", i)
		}
	}
	g.Reset()

	// 3. Sustained speech-band voiced signal >= 220ms triggers barge-in cleanly.
	triggered := false
	for i := 0; i < 13; i++ { // 0..240ms
		if g.EvaluateFrame(speechFrame, t0.Add(time.Duration(i)*20*time.Millisecond)) {
			triggered = true
			if i < 11 {
				t.Fatalf("triggered too early at frame %d (%dms)", i, i*20)
			}
			break
		}
	}
	if !triggered {
		t.Fatal("expected sustained >=220ms speech-band signal to trigger barge-in")
	}
}
