package ui

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	mygoui "github.com/egoist/mygo/ui"
)

func TestVoiceSeaRisesFastFallsSlowAndGoesIdle(t *testing.T) {
	now := time.Unix(1000, 0)
	step := func(v *voiceSea, n int, mood seaMood, rms float32) (moving bool) {
		for range n {
			now = now.Add(16 * time.Millisecond)
			moving = v.advance(now, mood, rms, false)
		}
		return moving
	}
	v := &voiceSea{}
	step(v, 10, seaListening, 0.8)
	if v.level < 0.6 {
		t.Fatalf("a loud syllable must raise the sea within 160ms, level=%.2f", v.level)
	}
	step(v, 10, seaListening, 0)
	if v.level < 0.25 || v.level > 0.7 {
		t.Fatalf("the sea must fall slowly after a syllable, level=%.2f", v.level)
	}
	if step(v, 120, seaIdle, 0) {
		t.Fatal("a closed microphone must stop requesting animation frames")
	}
	if v.presence != 0 || v.level != 0 {
		t.Fatalf("sea must drain completely, presence=%v level=%v", v.presence, v.level)
	}
}

func TestVoiceSeaSurvivesInvalidLevelsAndClockJumps(t *testing.T) {
	v := &voiceSea{}
	now := time.Unix(1000, 0)
	for _, rms := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), -3, 9} {
		now = now.Add(time.Hour)
		v.advance(now, seaListening, rms, false)
		v.advance(now.Add(-time.Minute), seaListening, rms, false)
		if l := float64(v.level); math.IsNaN(l) || l < 0 || l > 1 {
			t.Fatalf("level out of range for rms=%v: %v", rms, l)
		}
	}
}

func TestVoiceSeaReduceMotionTracksLevelWithoutFrames(t *testing.T) {
	v := &voiceSea{}
	if v.advance(time.Unix(1, 0), seaListening, 0.5, true) || v.level != 0.5 || v.presence != 1 {
		t.Fatalf("reduce motion must apply the level at once and never animate: %+v", v)
	}
}

func TestHeardTailKeepsNewestWords(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"打开报销单", "打开报销单"},
		{"帮我把这张高铁票填进报销单", "…张高铁票填进报销单"},
		{"supercalifragilisticexpialidocious", "…sticexpialidocious"},
		{"please open the expense form", "…the expense form"},
	} {
		if got := heardTail(tc.in, 18); got != tc.want {
			t.Errorf("heardTail(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Edge case: maxUnits narrower than a single wide rune must never panic.
	if got := heardTail("中", 1); got != "…" {
		t.Errorf("heardTail(\"中\", 1) = %q, want \"…\"", got)
	}
}

func TestSetHeardMergesOneTurnAndReplacesNext(t *testing.T) {
	lb := NewCompactLiveBarState(LangZH, 1)
	lb.SetHeard("a", "帮我把")
	lb.SetHeard("a", "帮我把高铁票")
	if got := lb.HeardText.Peek(); got != "帮我把高铁票" {
		t.Fatalf("cumulative partial must not repeat words: %q", got)
	}
	lb.SetHeard("b", "停")
	if got := lb.HeardText.Peek(); got != "停" {
		t.Fatalf("a new turn must replace the old words: %q", got)
	}
	lb.SetListening(true)
	if got := lb.HeardText.Peek(); got != "" {
		t.Fatalf("a new recording must start empty: %q", got)
	}
}

// The island must not resize or move its button while the user holds it to talk: a window that grows
// under the pointer would turn the release into an abort and lose the utterance.
func TestVoiceSeaKeepsIslandSizeAndHoldToTalkCommits(t *testing.T) {
	mygoui.TakeTurn(t)
	lb := NewCompactLiveBarState(LangZH, 1)
	var ptt []bool
	aborts, resizes := 0, 0
	lb.OnTogglePTT = func(on bool) { ptt = append(ptt, on) }
	lb.OnAbortPTT = func() { aborts++ }
	lb.OnDesiredSize = func(_, _ int) { resizes++ }
	tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, liveBarCompactWidth, liveBarCompactHeight)
	defer tt.Close()
	tt.Frame()
	resizes = 0
	before, ok := tt.Find(copyFor(LangZH).PTTIdle)
	if !ok {
		t.Fatal("microphone button not found")
	}
	tt.Press(before.Center(), 0)
	lb.MicRMS.Set(0.9)
	lb.SetHeard("t", "帮我把这张高铁票填进报销单")
	tt.Frame()
	time.Sleep(320 * time.Millisecond) // the button measures a hold with the real clock
	after, ok := tt.Find(v0711Label(LangZH, "voice_tap_to_send"))
	if !ok || math.Abs(float64(after.Center().X-before.Center().X)) > 0.01 || math.Abs(float64(after.Center().Y-before.Center().Y)) > 0.01 {
		t.Fatalf("button moved while held: before=%v after=%v found=%v", before, after, ok)
	}
	tt.Release(before.Center())
	tt.Frame()
	if resizes != 0 || aborts != 0 || len(ptt) != 2 || !ptt[0] || ptt[1] {
		t.Fatalf("hold-to-talk must commit in place: resizes=%d aborts=%d ptt=%v", resizes, aborts, ptt)
	}
}

func TestVoiceSeaInkContrast(t *testing.T) {
	lightInk, darkInk, ok := tokSkyInk.Pair()
	if !ok {
		t.Fatal("island ink must define light and dark colors")
	}
	surface, night, _ := tokSkySurface.Pair()
	glow := tokSkyFoam.Alpha(seaGlowAlpha)

	lightBacks := []s.Color{surface.Alpha(1), glow.Over(surface.Alpha(1))}
	darkBacks := []s.Color{night.Alpha(1), glow.Over(night.Alpha(1))}
	for _, l := range seaLayers {
		layerCol := l.fill.Alpha(l.fillAlpha)
		lightBacks = append(lightBacks, layerCol.Over(surface.Alpha(1)))
		darkBacks = append(darkBacks, layerCol.Over(night.Alpha(1)))
	}
	for i, back := range lightBacks {
		if ratio := wcagContrastRatio(lightInk, back); ratio < 4.5 {
			t.Errorf("light background %d: text contrast %.2f, want >= 4.5", i, ratio)
		}
	}
	for i, back := range darkBacks {
		if ratio := wcagContrastRatio(darkInk, back); ratio < 4.5 {
			t.Errorf("dark background %d: text contrast %.2f, want >= 4.5", i, ratio)
		}
	}
	sigLight, sigDark, sigHasPair := tokSignal.Pair()
	if !sigHasPair {
		sigLight, sigDark = tokSignal, tokSignal
	}
	if ratio := wcagContrastRatio(tokSignalInk, sigLight); ratio < 4.5 {
		t.Errorf("light signal contrast %.2f, want >= 4.5", ratio)
	}
	if ratio := wcagContrastRatio(tokSignalInk, sigDark); ratio < 4.5 {
		t.Errorf("dark signal contrast %.2f, want >= 4.5", ratio)
	}
}

func TestTypedRequestReplacesEarlierSpokenWords(t *testing.T) {
	lb := NewCompactLiveBarState(LangZH, 1)
	lb.SetHeard("a", "打开报销单")
	lb.syncHeardWithRequest("打开报销单")
	if got := lb.HeardText.Peek(); got != "打开报销单" {
		t.Fatalf("the spoken request must stay: %q", got)
	}
	lb.syncHeardWithRequest("整理下载文件夹")
	if got := lb.HeardText.Peek(); got != "整理下载文件夹" {
		t.Fatalf("a typed request must replace old speech: %q", got)
	}
}

// A dialogue turn has no execution stage, so the wait for an answer needs its own state. It must not
// restart when the transcript arrives after the reply has begun.
func TestAwaitingReplyBridgesTranscriptAndAnswer(t *testing.T) {
	lb := NewCompactLiveBarState(LangZH, 1)
	app := &DesktopApp{LiveBar: lb, Dispatcher: NewUIDispatcher()}
	flush := func() { flushUIDispatcher(app.Dispatcher, WindowRoleLiveBar) }
	lb.VoiceTranscribing.Set(true)
	app.handleUserTranscript(1, "t1", "今天天气怎么样")
	flush()
	if lb.VoiceTranscribing.Peek() || !lb.AwaitingReply.Peek() || lb.HeardText.Peek() != "今天天气怎么样" {
		t.Fatalf("transcribing=%v awaiting=%v heard=%q", lb.VoiceTranscribing.Peek(), lb.AwaitingReply.Peek(), lb.HeardText.Peek())
	}
	// A second EventUserTranscript in the same turn while awaiting a reply must keep AwaitingReply active (DeepSeek P2-2).
	app.handleUserTranscript(1, "t1", "今天天气怎么样，顺便看看明天")
	flush()
	if !lb.AwaitingReply.Peek() || lb.HeardText.Peek() != "今天天气怎么样，顺便看看明天" {
		t.Fatalf("second transcript during awaiting wait cleared state: awaiting=%v heard=%q", lb.AwaitingReply.Peek(), lb.HeardText.Peek())
	}
	app.setVoiceTranscribing(false) // what every reply and error path calls first
	flush()
	if lb.AwaitingReply.Peek() {
		t.Fatal("the first sign of an answer must end the wait")
	}
	app.handleUserTranscript(1, "t1", "今天天气怎么样？")
	flush()
	if lb.AwaitingReply.Peek() {
		t.Fatal("a late transcript must not restart the wait")
	}

	// Stale epoch transcript must not clear active VoiceTranscribing or trigger AwaitingReply (Kimi P2-1).
	lb.Epoch.Set(3)
	lb.VoiceTranscribing.Set(true)
	app.handleUserTranscript(2, "old", "过期转写")
	flush()
	if !lb.VoiceTranscribing.Peek() || lb.AwaitingReply.Peek() {
		t.Fatalf("stale epoch polluted active wait: transcribing=%v awaiting=%v", lb.VoiceTranscribing.Peek(), lb.AwaitingReply.Peek())
	}

	// AbortListening clears AwaitingReply cleanly (Kimi P1-4).
	lb.AwaitingReply.Set(true)
	lb.AbortListening()
	if lb.AwaitingReply.Peek() {
		t.Fatal("AbortListening must clear AwaitingReply")
	}
	app.cancelVoiceReplyWait()
}

// After the user stops speaking the bar must keep showing their words and the thinking state, at the
// same size, until a real step begins.
func TestThinkingKeepsHeardWordsAndIslandSize(t *testing.T) {
	mygoui.TakeTurn(t)
	lb := NewCompactLiveBarState(LangZH, 1)
	tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, liveBarCompactWidth, liveBarCompactHeight)
	defer tt.Close()
	lb.SetHeard("t", "打开报销单")
	stage := v078For(LangZH).ThinkingLiveBarStage
	for name, set := range map[string]func(on bool){
		"transcribing": lb.VoiceTranscribing.Set,
		"awaiting":     lb.AwaitingReply.Set,
		"preparing": func(on bool) {
			lb.ExecTaskActive.Set(on)
			lb.ExecTaskStage.Set(stage)
			lb.SetTranscript(map[bool]string{true: stage}[on])
		},
	} {
		set(true)
		tt.Frame()
		if _, ok := tt.Find("打开报销单"); !ok {
			t.Errorf("%s: the heard words disappeared", name)
		}
		if w, h := lb.DesiredSize(); w != liveBarCompactWidth || h != liveBarCompactHeight {
			t.Errorf("%s: island jumped to %dx%d", name, w, h)
		}
		if got := lb.currentOrbState(); name != "preparing" && got != OrbThinking {
			t.Errorf("%s: orb = %v, want thinking", name, got)
		}
		set(false)
	}
	lb.ExecTaskActive.Set(true)
	lb.ExecTaskStage.Set("第 1 步")
	lb.SetTranscript("第 1 步")
	if _, h := lb.DesiredSize(); h == liveBarCompactHeight {
		t.Error("a real step must open the subtitle layer")
	}
}

// TestExportSkylightBarShots writes the island states for visual review.
func TestExportSkylightBarShots(t *testing.T) {
	out := os.Getenv("DIVE_SKYLIGHT_SHOTS")
	if out == "" {
		t.Skip("set DIVE_SKYLIGHT_SHOTS=<dir> to export island shots")
	}
	mygoui.TakeTurn(t)
	for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
		for _, sc := range []struct {
			name  string
			setup func(*LiveBarState)
		}{
			{"idle", func(*LiveBarState) {}},
			{"quiet", func(lb *LiveBarState) { lb.Listening.Set(true) }},
			{"loud", func(lb *LiveBarState) {
				lb.Listening.Set(true)
				lb.MicRMS.Set(0.85)
				lb.SetHeard("t", "帮我把这张高铁票填进报销单")
			}},
			{"thinking", func(lb *LiveBarState) {
				lb.SetHeard("t", "帮我把这张高铁票填进报销单")
				lb.AwaitingReply.Set(true)
			}},
			{"writing", func(lb *LiveBarState) { lb.VoiceTranscribing.Set(true) }},
			{"mini", func(lb *LiveBarState) { lb.CollapsedMini.Set(true) }},
		} {
			lb := NewCompactLiveBarState(LangZH, 1)
			lb.Theme.Set(mode)
			w, h := liveBarCompactWidth, liveBarCompactHeight
			if sc.name == "mini" {
				w = liveBarMiniSize
			}
			tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, float32(w), float32(h))
			tt.SetScale(3)
			tt.Frame()
			sc.setup(lb)
			for range 40 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			img := image.NewRGBA(tt.Image().Bounds())
			copy(img.Pix, tt.Image().Pix)
			exportShowcasePNG(t, filepath.Join(out, string(mode)+"-"+sc.name+".png"), img)
			tt.Close()
		}
	}
}

func BenchmarkVoiceSeaFrame(b *testing.B) {
	lb := NewCompactLiveBarState(LangZH, 1)
	tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, liveBarCompactWidth, liveBarCompactHeight)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	for _, bc := range []struct {
		name   string
		active bool
	}{{"idle", false}, {"speaking", true}} {
		b.Run(bc.name, func(b *testing.B) {
			lb.Listening.Set(bc.active)
			lb.MicRMS.Set(0.7)
			b.ReportAllocs()
			for b.Loop() {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
				_ = tt.Image()
			}
		})
	}
}
