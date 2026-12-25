package classic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

func makeNoisyTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8((x*37 + y*17 + (x^y)*13) & 0xff)
			img.SetRGBA(x, y, color.RGBA{R: v, G: v ^ 0x55, B: uint8((x*7 + y*29) & 0xff), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func testObsWithJPEG(img []byte) domain.ObservationSnapshot {
	return domain.ObservationSnapshot{
		ObservationID: "obs-v093",
		EncodedJPEG:   img,
		ActiveWindow: domain.WindowIdentity{
			WindowID:  "win-v093",
			AppID:     "com.example.editor",
			Title:     "Editor",
			Integrity: domain.IntegrityMedium,
			Bounds:    domain.Rect{X: 0, Y: 0, Width: 640, Height: 480},
		},
	}
}

func TestV093OpenAICompatPrefixStability4StepsAndDeepSeekCache(t *testing.T) {
	var mu sync.Mutex
	var capturedBodies []map[string]any
	var capturedRaw []string
	step := 0

	cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		capturedRaw = append(capturedRaw, string(raw))
		capturedBodies = append(capturedBodies, b)
		step++
		cur := step
		mu.Unlock()

		var resp string
		switch cur {
		case 1:
			// DeepSeek top-level prompt_cache_hit_tokens alongside explicit cached_tokens: 0 (Fix #12).
			resp = `{"choices":[{"message":{"content":"{\"done\":false,\"summary\":\"click 1\",\"action\":{\"kind\":\"click\",\"x\":10,\"y\":20}}","extra_content":{"google":{"thought_signature":"sig_turn_1"}}}}],"usage":{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":0},"prompt_cache_hit_tokens":600}}`
		case 2:
			// Explicit cached_tokens: 0 with no prompt_cache_hit_tokens -> CacheUsageKnown MUST be true.
			resp = `{"choices":[{"message":{"content":"{\"done\":false,\"summary\":\"click 2\",\"action\":{\"kind\":\"click\",\"x\":30,\"y\":40}}"}}],"usage":{"prompt_tokens":1200,"completion_tokens":40,"prompt_tokens_details":{"cached_tokens":0}}}`
		case 3:
			// No cache field -> CacheUsageKnown MUST be false.
			resp = `{"choices":[{"message":{"content":"{\"done\":false,\"summary\":\"click 3\",\"action\":{\"kind\":\"click\",\"x\":50,\"y\":60}}"}}],"usage":{"prompt_tokens":1400,"completion_tokens":45}}`
		case 4:
			resp = `{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"all done\"}"}}],"usage":{"prompt_tokens":1600,"completion_tokens":30,"prompt_cache_hit_tokens":1300}}`
		default:
			// Reflect call.
			resp = `{"choices":[{"message":{"content":"{\"goal_satisfied\":true,\"should_continue\":false,\"verified_progress\":true,\"failure_diagnosis\":\"\",\"next_action_plan\":\"finish\"}"}}],"usage":{"prompt_tokens":1700,"completion_tokens":25,"prompt_cache_hit_tokens":1500}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(resp)),
		}, nil
	})}

	tracker := telemetry.NewCostTracker()
	disableThink := true
	p, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:        "https://api.deepseek.com/v1/chat/completions",
		Model:           "deepseek-chat",
		APIKey:          "sk-test",
		SendImage:       true,
		DisableThinking: &disableThink,
		CostTracker:     tracker,
		HTTPClient:      cli,
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatPlanner: %v", err)
	}
	defer p.Close()

	sysPrompt := ImmutablePrefixSystemPrompt("")
	mem := NewSharedPrefixMemory(sysPrompt, PrefixMemoryConfig{Protocol: string(config.CustomProtocolOpenAI)})
	mem.AppendTurn(PrefixTurn{
		Role:   PrefixRoleUser,
		Kind:   TurnKindGoalAnchor,
		Pinned: true,
		Text:   "Goal: Complete 4-step workflow",
	}, false)

	img := makeClassicTestJPEG(t, 128, 96)
	var prevMsgs [][]byte
	for i := 1; i <= 4; i++ {
		planReq := PlanRequest{
			TaskID:      "task-ds-4",
			Prompt:      "Complete 4-step workflow",
			StepSeq:     i,
			Observation: testObsWithJPEG(img),
		}
		exactUserText := buildFastActUserPromptText(planReq)
		dec, meta, err := p.PlanWithPrefix(context.Background(), PrefixPlanRequest{
			PlanRequest:  planReq,
			SystemPrompt: mem.SystemPrompt(),
			PrefixTurns:  mem.SnapshotTurns(),
			TargetKey:    p.TargetKey(),
			PrefixEpoch:  mem.PrefixEpoch(),
			GoalVersion:  mem.GoalVersion(),
		})
		if err != nil {
			t.Fatalf("step %d PlanWithPrefix: %v", i, err)
		}
		if meta.ImagesInWire != 0 || meta.WireImageBytes != 0 {
			t.Fatalf("step %d text-only deepseek-chat WireImageBytes=%d ImagesInWire=%d, want 0 / 0", i, meta.WireImageBytes, meta.ImagesInWire)
		}
		switch i {
		case 1:
			if !meta.CacheUsageKnown || meta.CachedReadTokens != 600 {
				t.Fatalf("step 1 DeepSeek cache fallback unexpected: %+v", meta)
			}
		case 2:
			if !meta.CacheUsageKnown || meta.CachedReadTokens != 0 {
				t.Fatalf("step 2 explicit zero cached_tokens must set CacheUsageKnown=true: %+v", meta)
			}
		case 3:
			if meta.CacheUsageKnown {
				t.Fatalf("step 3 omitted cache field must set CacheUsageKnown=false: %+v", meta)
			}
		case 4:
			if !meta.CacheUsageKnown || meta.CachedReadTokens != 1300 {
				t.Fatalf("step 4 DeepSeek cache parse unexpected: %+v", meta)
			}
		}

		// Verify TRUE byte-identical prefix stability across ALL prior messages (including system,
		// merged GoalAnchor+user turn, historical user turns, and verbatim raw assistant turns).
		mu.Lock()
		msgsRaw, _ := capturedBodies[i-1]["messages"].([]any)
		mu.Unlock()
		curEncoded := make([][]byte, len(msgsRaw))
		for mi, m := range msgsRaw {
			curEncoded[mi], _ = json.Marshal(m)
		}
		if i > 1 {
			for pi := 0; pi < len(prevMsgs); pi++ {
				if !bytes.Equal(prevMsgs[pi], curEncoded[pi]) {
					t.Fatalf("step %d prefix drift at msg[%d]:\nprev=%s\ncur =%s", i, pi, prevMsgs[pi], curEncoded[pi])
				}
			}
		}
		prevMsgs = curEncoded

		mem.AppendTurn(PrefixTurn{
			Role: PrefixRoleUser,
			Kind: TurnKindFastAct,
			Seq:  i,
			Text: exactUserText,
		}, false)
		mem.AppendTurn(PrefixTurn{
			Role:     PrefixRoleAssistant,
			Kind:     TurnKindFastAct,
			Seq:      i,
			Text:     dec.Summary,
			Outcome:  "verified",
			Verified: true,
			Protocol: &ProtocolPayload{
				Target:           p.TargetKey(),
				RawAssistantText: meta.RawAssistantText,
				ExtraContent:     dec.ExtraContent,
			},
		}, false)
	}

	// Verify DeepSeek cached tokens accumulated in CostTracker (600 + 0 + 0 + 1300 = 1900).
	if snap := tracker.Snapshot(); snap.CachedInputTokens != 1900 || snap.InputTokens != 5200 {
		t.Fatalf("CostTracker snapshot mismatch: %+v", snap)
	}

	// Verify static system prompt documents obsolete SoM IDs, historical user turns are NOT mutated
	// with "[Historical Step #1", and matching ExtraContent replays verbatim in step 4 wire JSON.
	if !strings.Contains(capturedRaw[3], "Historical user turns contain obsolete Set-of-Marks [1..N] IDs and zoom crop coordinates") {
		t.Fatalf("step 4 system prompt missing static obsolete SoM reminder: %s", capturedRaw[3])
	}
	if strings.Contains(capturedRaw[3], "[Historical Step #1") {
		t.Fatalf("step 4 must NOT mutate historical user turns with [Historical Step #1 prefix: %s", capturedRaw[3])
	}
	if !strings.Contains(capturedRaw[3], "[MODE: FAST_ACT]") {
		t.Fatalf("step 4 must retain verbatim [MODE: FAST_ACT] header on historical user turn: %s", capturedRaw[3])
	}
	if !strings.Contains(capturedRaw[3], "sig_turn_1") {
		t.Fatalf("step 4 missing matching ExtraContent thought_signature replay: %s", capturedRaw[3])
	}

	// Verify cross-target mismatch drops ExtraContent and ToolCalls cleanly.
	otherP, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:        "https://api.deepseek.com/v1/chat/completions",
		Model:           "deepseek-other-model",
		APIKey:          "sk-test",
		DisableThinking: &disableThink,
		HTTPClient:      cli,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer otherP.Close()
	if _, _, err := otherP.ReflectWithPrefix(context.Background(), PrefixReflectRequest{
		TaskID:        "task-ds-4",
		Prompt:        "Complete 4-step workflow",
		StepSeq:       4,
		SystemPrompt:  mem.SystemPrompt(),
		PrefixTurns:   mem.SnapshotTurns(),
		TargetKey:     otherP.TargetKey(),
		TriggerReason: "pre_done",
	}); err != nil {
		t.Fatalf("otherP.ReflectWithPrefix: %v", err)
	}
	mu.Lock()
	reflectRaw := capturedRaw[4]
	reflectBody := capturedBodies[4]
	planBody := capturedBodies[3]
	mu.Unlock()
	if strings.Contains(reflectRaw, "sig_turn_1") {
		t.Fatalf("cross-model call MUST NOT replay foreign ExtraContent: %s", reflectRaw)
	}
	// Verify asymmetric fast/slow thinking switching on DeepSeek: FAST_ACT disables thinking,
	// while LOW_THINK_REFLECT enables thinking and strips temperature for low-effort deliberation.
	planThink, _ := json.Marshal(planBody["thinking"])
	reflThink, _ := json.Marshal(reflectBody["thinking"])
	if string(planThink) != `{"type":"disabled"}` {
		t.Fatalf("expected FAST_ACT thinking disabled, got %s", planThink)
	}
	if string(reflThink) != `{"type":"enabled"}` {
		t.Fatalf("expected LOW_THINK_REFLECT thinking enabled on DeepSeek, got %s", reflThink)
	}
	if _, hasTemp := reflectBody["temperature"]; hasTemp {
		t.Fatalf("expected LOW_THINK_REFLECT on DeepSeek to omit temperature, got %#v", reflectBody["temperature"])
	}
}

func TestV093OpenAIResponsesDeveloperPrefixAndGPT61Params(t *testing.T) {
	var mu sync.Mutex
	var gotBodies []map[string]any
	cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		gotBodies = append(gotBodies, b)
		idx := len(gotBodies)
		mu.Unlock()
		var body string
		if idx == 1 {
			body = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":true,\"summary\":\"ok\"}"}]}],"usage":{"input_tokens":900,"output_tokens":40,"input_tokens_details":{"cached_tokens":500}}}`
		} else {
			body = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"goal_satisfied\":true,\"should_continue\":false,\"verified_progress\":true,\"failure_diagnosis\":\"\",\"next_action_plan\":\"\"}"}]}],"usage":{"input_tokens":1000,"output_tokens":20,"input_tokens_details":{"cached_tokens":800}}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})}

	rp, err := NewOpenAIResponsesPlanner(OpenAICompatConfig{
		Endpoint:   "https://api.openai.com/v1/responses",
		Model:      "gpt-6.1-terra",
		APIKey:     "sk-test",
		MaxTokens:  1024,
		HTTPClient: cli,
	})
	if err != nil {
		t.Fatalf("NewOpenAIResponsesPlanner: %v", err)
	}
	defer rp.Close()

	sysPrompt := ImmutablePrefixSystemPrompt("")
	dec, meta, err := rp.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest:  PlanRequest{TaskID: "resp-t1", Prompt: "check", StepSeq: 1},
		SystemPrompt: sysPrompt,
		PrefixTurns: []PrefixTurn{
			{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "Goal: check"},
			{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 1, Text: "prev", Protocol: &ProtocolPayload{Target: rp.TargetKey(), RawAssistantText: `{"done":false}`}},
		},
		TargetKey: rp.TargetKey(),
	})
	if err != nil || !dec.Done {
		t.Fatalf("PlanWithPrefix failed: dec=%+v err=%v", dec, err)
	}
	if !meta.CacheUsageKnown || meta.CachedReadTokens != 500 || meta.PromptTokens != 900 {
		t.Fatalf("responses meta unexpected: %+v", meta)
	}

	if _, _, err := rp.ReflectWithPrefix(context.Background(), PrefixReflectRequest{
		TaskID:       "resp-t1",
		Prompt:       "check",
		StepSeq:      2,
		SystemPrompt: sysPrompt,
	}); err != nil {
		t.Fatalf("ReflectWithPrefix failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for i, b := range gotBodies {
		if _, hasInstr := b["instructions"]; hasInstr {
			t.Fatalf("call %d multi-turn Responses MUST omit top-level instructions: %+v", i, b)
		}
		if _, hasTemp := b["temperature"]; hasTemp {
			t.Fatalf("call %d gpt-6.1-terra MUST strip temperature: %+v", i, b)
		}
		if _, hasMCT := b["max_completion_tokens"]; hasMCT {
			t.Fatalf("call %d Responses MUST NOT inject max_completion_tokens: %+v", i, b)
		}
		wantMaxOut := 1024.0
		if i == 1 {
			wantMaxOut = 4096.0
		}
		if mot, ok := b["max_output_tokens"].(float64); !ok || mot != wantMaxOut {
			t.Fatalf("call %d expected max_output_tokens=%.0f, got %#v", i, wantMaxOut, b["max_output_tokens"])
		}
		if storeVal, ok := b["store"].(bool); !ok || storeVal {
			t.Fatalf("call %d expected store=false, got %#v", i, b["store"])
		}
		inList, _ := b["input"].([]any)
		if len(inList) == 0 {
			t.Fatalf("call %d empty input list", i)
		}
		first, _ := inList[0].(map[string]any)
		if first["role"] != "developer" {
			t.Fatalf("call %d input[0] role = %#v, want developer", i, first["role"])
		}
	}
}

func countCacheControlBreakpoints(v any) int {
	switch tv := v.(type) {
	case map[string]any:
		c := 0
		if cc, ok := tv["cache_control"].(map[string]any); ok && cc["type"] == "ephemeral" {
			c++
		}
		for _, val := range tv {
			c += countCacheControlBreakpoints(val)
		}
		return c
	case []any:
		c := 0
		for _, item := range tv {
			c += countCacheControlBreakpoints(item)
		}
		return c
	default:
		return 0
	}
}

func TestV093AnthropicImmutable4ToolsPairingBreakpointsAndCost(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var toolJSONs []string

	cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		tj, _ := json.Marshal(b["tools"])
		mu.Lock()
		bodies = append(bodies, b)
		toolJSONs = append(toolJSONs, string(tj))
		n := len(bodies)
		mu.Unlock()

		var resp string
		switch n {
		case 1:
			// Single-turn Plan.
			resp = `{"content":[{"type":"tool_use","id":"toolu_01","name":"desktop_action","input":{"actions":[{"kind":"click","x":10,"y":20},{"kind":"text","text":"hi"}]}}],"usage":{"input_tokens":500,"output_tokens":80,"cache_creation_input_tokens":400,"cache_read_input_tokens":0}}`
		case 2:
			// Multi-turn PlanWithPrefix.
			resp = `{"content":[{"type":"tool_use","id":"toolu_02","name":"finish_task","input":{"summary":"done"}}],"usage":{"input_tokens":200,"output_tokens":50,"cache_creation_input_tokens":300,"cache_read_input_tokens":900}}`
		default:
			// ReflectWithPrefix.
			resp = `{"content":[{"type":"tool_use","id":"toolu_03","name":"reflect_step","input":{"goal_satisfied":false,"should_continue":true,"verified_progress":false,"failure_diagnosis":"button missing","next_action_plan":"scroll down"}}],"usage":{"input_tokens":100,"output_tokens":40,"cache_creation_input_tokens":0,"cache_read_input_tokens":1200}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(resp)),
		}, nil
	})}

	tracker := telemetry.NewCostTracker()
	ap, err := NewAnthropicCompatPlanner(AnthropicCompatConfig{
		Endpoint:    "https://api.anthropic.com/v1/messages",
		Model:       "claude-sonnet-4-5",
		APIKey:      "sk-ant-test",
		SendImage:   true,
		CostTracker: tracker,
		HTTPClient:  cli,
	})
	if err != nil {
		t.Fatalf("NewAnthropicCompatPlanner: %v", err)
	}
	defer ap.Close()

	// 1. Single-turn Plan also supports micro-batch actions[1..4] and uses exact 4-tool set.
	dec1, err := ap.Plan(context.Background(), PlanRequest{TaskID: "a-1", Prompt: "test", StepSeq: 1})
	if err != nil || len(dec1.Actions) != 2 {
		t.Fatalf("Plan micro-batch failed: dec=%+v err=%v", dec1, err)
	}

	// 2. Multi-turn PlanWithPrefix with assistant(tool_use) followed by adjacent user GoalUpdate + current user turn.
	history := []PrefixTurn{
		{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "Initial goal"},
		{Role: PrefixRoleUser, Kind: TurnKindGoalUpdate, GoalVersion: 2, Text: "[User Goal Update v2]\nUpdated goal"},
		{
			Role: PrefixRoleAssistant,
			Kind: TurnKindFastAct,
			Seq:  1,
			Text: "clicked search",
			Protocol: &ProtocolPayload{
				Target: ap.TargetKey(),
				AnthropicBlocks: []map[string]any{
					{"type": "tool_use", "id": "toolu_hist_1", "name": "desktop_action", "input": map[string]any{"kind": "click", "x": 10, "y": 20}},
				},
			},
		},
	}
	dec2, meta2, err := ap.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest:  PlanRequest{TaskID: "a-1", Prompt: "Updated goal", StepSeq: 2},
		SystemPrompt: ImmutablePrefixSystemPrompt(""),
		PrefixTurns:  history,
		TargetKey:    ap.TargetKey(),
	})
	if err != nil || !dec2.Done {
		t.Fatalf("PlanWithPrefix failed: dec=%+v err=%v", dec2, err)
	}
	if !meta2.CacheUsageKnown || meta2.CachedReadTokens != 900 || meta2.CacheCreationTokens != 300 || meta2.PromptTokens != 1400 {
		t.Fatalf("Anthropic cache meta mismatch: %+v", meta2)
	}

	// 3. ReflectWithPrefix keeps identical 4-tool array and tool_choice.
	rDec, rMeta, err := ap.ReflectWithPrefix(context.Background(), PrefixReflectRequest{
		TaskID:       "a-1",
		Prompt:       "Updated goal",
		StepSeq:      2,
		SystemPrompt: ImmutablePrefixSystemPrompt(""),
		PrefixTurns:  history,
		TargetKey:    ap.TargetKey(),
	})
	if err != nil || rDec.GoalSatisfied || !rDec.ShouldContinue || rDec.NextActionPlan != "scroll down" {
		t.Fatalf("ReflectWithPrefix unexpected: dec=%+v err=%v", rDec, err)
	}
	if rMeta.CachedReadTokens != 1200 || rMeta.CacheCreationTokens != 0 {
		t.Fatalf("ReflectWithPrefix cache meta mismatch: %+v", rMeta)
	}

	mu.Lock()
	defer mu.Unlock()
	// Verify all 3 calls sent byte-identical 5-tool set (including ask_clarification) and tool_choice=any.
	if toolJSONs[0] != toolJSONs[1] || toolJSONs[1] != toolJSONs[2] {
		t.Fatal("Anthropic tools definition changed across Plan / PlanWithPrefix / ReflectWithPrefix")
	}
	for i, b := range bodies {
		tools, _ := b["tools"].([]any)
		if len(tools) != 5 {
			t.Fatalf("call %d expected exactly 5 immutable tools, got %d", i, len(tools))
		}
		foundAsk := false
		for _, tl := range tools {
			if tm, ok := tl.(map[string]any); ok && tm["name"] == "ask_clarification" {
				foundAsk = true
			}
		}
		if !foundAsk {
			t.Fatalf("call %d missing ask_clarification immutable tool", i)
		}
		tc, _ := b["tool_choice"].(map[string]any)
		if tc["type"] != "any" {
			t.Fatalf("call %d expected tool_choice.type=any, got %+v", i, tc)
		}
	}

	// Verify dual cache_control breakpoints on multi-turn calls (system[0] + stable history tail).
	for _, idx := range []int{1, 2} {
		if got := countCacheControlBreakpoints(bodies[idx]); got != 2 {
			t.Fatalf("call %d expected exactly 2 ephemeral cache_control breakpoints, got %d", idx, got)
		}
		msgs, _ := bodies[idx]["messages"].([]any)
		// Strict alternating roles: user, assistant, user.
		if len(msgs) != 3 {
			t.Fatalf("call %d expected 3 strictly alternating messages (merged GoalAnchor+GoalUpdate), got %d", idx, len(msgs))
		}
		wantRoles := []string{"user", "assistant", "user"}
		for mi, wr := range wantRoles {
			m, _ := msgs[mi].(map[string]any)
			if m["role"] != wr {
				t.Fatalf("call %d msg[%d] role=%v want %s", idx, mi, m["role"], wr)
			}
		}
		// Last user message first block MUST be tool_result matching toolu_hist_1.
		u2, _ := msgs[2].(map[string]any)
		blks, _ := u2["content"].([]any)
		if len(blks) == 0 {
			t.Fatalf("call %d msg[2] empty content", idx)
		}
		firstBlk, _ := blks[0].(map[string]any)
		if firstBlk["type"] != "tool_result" || firstBlk["tool_use_id"] != "toolu_hist_1" {
			t.Fatalf("call %d msg[2][0] must pair tool_use_id=toolu_hist_1, got %+v", idx, firstBlk)
		}
	}

	// Verify CostTracker strictly separated cache read vs cache write:
	// Call 1: read=0, create=400, totalIn=900
	// Call 2: read=900, create=300, totalIn=1400
	// Call 3: read=1200, create=0, totalIn=1300
	snap := tracker.Snapshot()
	if snap.InputTokens != 3600 || snap.CachedInputTokens != 2100 || snap.CacheCreationInputTokens != 700 {
		t.Fatalf("CostTracker Anthropic read/write totals mismatch: %+v", snap)
	}
}

func TestV093ThreePlanners413And400TailOnlyReplacement(t *testing.T) {
	// Direct helper checks: earlier history messages and non-image blocks stay untouched.
	chatMsgs := []map[string]any{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "hist1"}, {"type": "image_url", "image_url": map[string]string{"url": "data:image/jpeg;base64,OLD"}}}},
		{"role": "assistant", "content": "ok"},
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "active"}, {"type": "image_url", "image_url": map[string]string{"url": "data:image/jpeg;base64,CUR"}}}},
	}
	if !replaceLastUserImageChat(chatMsgs, nil, true) {
		t.Fatal("expected chat strip true")
	}
	if !strings.Contains(toJSON(chatMsgs[1]), "OLD") || strings.Contains(toJSON(chatMsgs[3]), "CUR") {
		t.Fatalf("chat tail-only strip corrupted history: %s / %s", toJSON(chatMsgs[1]), toJSON(chatMsgs[3]))
	}

	anthMsgs := []map[string]any{
		{"role": "user", "content": []map[string]any{{"type": "text", "text": "hist"}, {"type": "image", "source": map[string]string{"data": "OLD"}}}},
		{"role": "assistant", "content": []map[string]any{{"type": "tool_use", "id": "t1", "name": "desktop_action", "input": map[string]any{}}}},
		{"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": "t1", "content": "ok"}, {"type": "text", "text": "cur"}, {"type": "image", "source": map[string]string{"data": "CUR"}}}},
	}
	if !replaceLastUserImageAnthropic(anthMsgs, []byte{1, 2, 3}, false) {
		t.Fatal("expected anthropic replace true")
	}
	if !strings.Contains(toJSON(anthMsgs[0]), "OLD") || !strings.Contains(toJSON(anthMsgs[2]), "tool_result") || strings.Contains(toJSON(anthMsgs[2]), "CUR") {
		t.Fatalf("anthropic tail-only replace corrupted history or tool_result: %s / %s", toJSON(anthMsgs[0]), toJSON(anthMsgs[2]))
	}

	respItems := []map[string]any{
		{"type": "message", "role": "developer", "content": []map[string]any{{"type": "input_text", "text": "sys"}}},
		{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "hist"}, {"type": "input_image", "image_url": "OLD"}}},
		{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "cur"}, {"type": "input_image", "image_url": "CUR"}}},
	}
	if !replaceLastUserImageResponses(respItems, []byte{4, 5, 6}, false) {
		t.Fatal("expected responses replace true")
	}
	if !strings.Contains(toJSON(respItems[1]), "OLD") || strings.Contains(toJSON(respItems[2]), "CUR") {
		t.Fatalf("responses tail-only replace corrupted history: %s / %s", toJSON(respItems[1]), toJSON(respItems[2]))
	}

	// Multi-turn HTTP 413 returns ErrPayloadTooLarge (non-transient) with populated Base64 WireImageBytes across all 3 planners.
	img := makeNoisyTestJPEG(t, 240, 180)
	wantImgB64 := base64EncodedBytes(int64(len(img)))
	srv413 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = w.Write([]byte(`{"error":"too large"}`))
	}))
	defer srv413.Close()

	pChat, _ := NewOpenAICompatPlanner(OpenAICompatConfig{Endpoint: srv413.URL + "/v1/chat/completions", Model: "m", SendImage: true, HTTPClient: srv413.Client()})
	defer pChat.Close()
	if _, meta, err := pChat.PlanWithPrefix(context.Background(), PrefixPlanRequest{PlanRequest: PlanRequest{Observation: testObsWithJPEG(img)}}); !errors.Is(err, ErrPayloadTooLarge) || IsTransientPlannerError(err) || meta.WireImageBytes != wantImgB64 || meta.ImagesInWire != 1 {
		t.Fatalf("OpenAICompat multi-turn 413 unexpected: meta=%+v err=%v", meta, err)
	}
	pResp, _ := NewOpenAIResponsesPlanner(OpenAICompatConfig{Endpoint: srv413.URL + "/v1/responses", Model: "gpt-5", SendImage: true, HTTPClient: srv413.Client()})
	defer pResp.Close()
	if _, meta, err := pResp.PlanWithPrefix(context.Background(), PrefixPlanRequest{PlanRequest: PlanRequest{Observation: testObsWithJPEG(img)}}); !errors.Is(err, ErrPayloadTooLarge) || meta.WireImageBytes != wantImgB64 || meta.ImagesInWire != 1 {
		t.Fatalf("OpenAIResponses multi-turn 413 unexpected: meta=%+v err=%v", meta, err)
	}
	pAnth, _ := NewAnthropicCompatPlanner(AnthropicCompatConfig{Endpoint: srv413.URL + "/v1/messages", Model: "claude-sonnet-4-5", SendImage: true, HTTPClient: srv413.Client()})
	defer pAnth.Close()
	if _, meta, err := pAnth.PlanWithPrefix(context.Background(), PrefixPlanRequest{PlanRequest: PlanRequest{Observation: testObsWithJPEG(img)}}); !errors.Is(err, ErrPayloadTooLarge) || meta.WireImageBytes != wantImgB64 || meta.ImagesInWire != 1 {
		t.Fatalf("Anthropic multi-turn 413 unexpected: meta=%+v err=%v", meta, err)
	}

	// Multi-turn OpenAICompat HTTP 400 mentioning image_url merges consecutive user turns AND strips ALL user images.
	var retryRaw string
	var call400 atomic.Int32
	srv400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if call400.Add(1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"image_url unsupported"}}`))
			return
		}
		retryRaw = string(raw)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"ok\"}"}}]}`))
	}))
	defer srv400.Close()
	p400, _ := NewOpenAICompatPlanner(OpenAICompatConfig{Endpoint: srv400.URL + "/v1/chat/completions", Model: "custom-m", SendImage: true, HTTPClient: srv400.Client()})
	defer p400.Close()
	_, meta400, err := p400.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest: PlanRequest{Prompt: "cur-active", Observation: testObsWithJPEG(img)},
		PrefixTurns: []PrefixTurn{{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "hist-keep", ImageJPEG: img}},
		TargetKey:   p400.TargetKey(),
	})
	if err != nil || call400.Load() != 2 {
		t.Fatalf("400 retry failed: calls=%d err=%v", call400.Load(), err)
	}
	if meta400.WireImageBytes != wantImgB64*2 || meta400.ImagesInWire != 0 {
		t.Fatalf("400 retry meta unexpected: %+v want wireBytes=%d", meta400, wantImgB64*2)
	}
	var rb struct {
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal([]byte(retryRaw), &rb)
	if len(rb.Messages) != 2 || strings.Contains(retryRaw, "data:image/jpeg;base64,") {
		t.Fatalf("400 retry must merge consecutive user turns and strip ALL user images: %s", retryRaw)
	}

	// Multi-turn OpenAIResponses & Anthropic HTTP 400 vision-unsupported retry strip ALL user images.
	var respRetryRaw string
	var rCalls atomic.Int32
	srvResp400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if rCalls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"input_image modality unsupported"}}`))
			return
		}
		respRetryRaw = string(raw)
		_, _ = w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":true,\"summary\":\"ok\"}"}]}]}`))
	}))
	defer srvResp400.Close()
	pResp400, _ := NewOpenAIResponsesPlanner(OpenAICompatConfig{Endpoint: srvResp400.URL + "/v1/responses", Model: "custom-r", SendImage: true, HTTPClient: srvResp400.Client()})
	defer pResp400.Close()
	if _, _, err := pResp400.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest: PlanRequest{Prompt: "cur", Observation: testObsWithJPEG(img)},
		PrefixTurns: []PrefixTurn{{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "hist", ImageJPEG: img}},
		TargetKey:   pResp400.TargetKey(),
	}); err != nil || rCalls.Load() != 2 || strings.Contains(respRetryRaw, "input_image") {
		t.Fatalf("Responses 400 strip-all failed: calls=%d err=%v raw=%s", rCalls.Load(), err, respRetryRaw)
	}

	var anthRetryRaw string
	var aCalls atomic.Int32
	srvAnth400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if aCalls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"vision image unsupported"}}`))
			return
		}
		anthRetryRaw = string(raw)
		_, _ = w.Write([]byte(`{"content":[{"type":"tool_use","id":"t1","name":"finish_task","input":{"summary":"ok"}}]}`))
	}))
	defer srvAnth400.Close()
	pAnth400, _ := NewAnthropicCompatPlanner(AnthropicCompatConfig{Endpoint: srvAnth400.URL + "/v1/messages", Model: "custom-a", SendImage: true, HTTPClient: srvAnth400.Client()})
	defer pAnth400.Close()
	if _, _, err := pAnth400.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest: PlanRequest{Prompt: "cur", Observation: testObsWithJPEG(img)},
		PrefixTurns: []PrefixTurn{{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "hist", ImageJPEG: img}},
		TargetKey:   pAnth400.TargetKey(),
	}); err != nil || aCalls.Load() != 2 || strings.Contains(anthRetryRaw, `"type":"image"`) {
		t.Fatalf("Anthropic 400 strip-all failed: calls=%d err=%v raw_len=%d", aCalls.Load(), err, len(anthRetryRaw))
	}
}

func TestV093OmitScreenshotStripsEntireRequest(t *testing.T) {
	img := makeClassicTestJPEG(t, 64, 64)
	hist := []PrefixTurn{
		{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "goal", ImageJPEG: img},
		{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 1, Text: "ok"},
	}

	assertNoImages := func(t *testing.T, raw string, meta PrefixCallMeta, label string) {
		t.Helper()
		if strings.Contains(raw, "data:image/jpeg") || strings.Contains(raw, `"type":"image"`) || strings.Contains(raw, `"type":"input_image"`) {
			t.Fatalf("%s OmitScreenshot=true leaked image into request (len=%d)", label, len(raw))
		}
		if meta.ImagesInWire != 0 || meta.WireImageBytes != 0 {
			t.Fatalf("%s expected 0 wire images/bytes, got images=%d bytes=%d", label, meta.ImagesInWire, meta.WireImageBytes)
		}
	}

	var gotRaw string
	mkCli := func(resp string) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			gotRaw = string(b)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(resp))}, nil
		})}
	}

	pChat, _ := NewOpenAICompatPlanner(OpenAICompatConfig{Endpoint: "https://api.openai.com/v1/chat/completions", Model: "gpt-4o", APIKey: "k", SendImage: true, HTTPClient: mkCli(`{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"ok\"}"}}]}`)})
	defer pChat.Close()
	_, meta, err := pChat.PlanWithPrefix(context.Background(), PrefixPlanRequest{PlanRequest: PlanRequest{OmitScreenshot: true, Observation: testObsWithJPEG(img)}, PrefixTurns: hist})
	if err != nil {
		t.Fatal(err)
	}
	assertNoImages(t, gotRaw, meta, "OpenAICompat")

	pResp, _ := NewOpenAIResponsesPlanner(OpenAICompatConfig{Endpoint: "https://api.openai.com/v1/responses", Model: "gpt-5", APIKey: "k", SendImage: true, HTTPClient: mkCli(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":true,\"summary\":\"ok\"}"}]}]}`)})
	defer pResp.Close()
	_, meta, err = pResp.PlanWithPrefix(context.Background(), PrefixPlanRequest{PlanRequest: PlanRequest{OmitScreenshot: true, Observation: testObsWithJPEG(img)}, PrefixTurns: hist})
	if err != nil {
		t.Fatal(err)
	}
	assertNoImages(t, gotRaw, meta, "OpenAIResponses")

	pAnth, _ := NewAnthropicCompatPlanner(AnthropicCompatConfig{Endpoint: "https://api.anthropic.com/v1/messages", Model: "claude-sonnet-4-5", APIKey: "k", SendImage: true, HTTPClient: mkCli(`{"content":[{"type":"tool_use","id":"t1","name":"finish_task","input":{"summary":"ok"}}]}`)})
	defer pAnth.Close()
	_, meta, err = pAnth.PlanWithPrefix(context.Background(), PrefixPlanRequest{PlanRequest: PlanRequest{OmitScreenshot: true, Observation: testObsWithJPEG(img)}, PrefixTurns: hist})
	if err != nil {
		t.Fatal(err)
	}
	assertNoImages(t, gotRaw, meta, "Anthropic")
}

func TestV093SharedPrefixMemorySensitivityCompactionAndGCSafety(t *testing.T) {
	// 1. Unconditional sensitive-frame blocking across all sensitivity flags.
	sensCases := []domain.ObservationSnapshot{
		{ActiveWindow: domain.WindowIdentity{IsSecureInput: true}},
		{ActiveWindow: domain.WindowIdentity{SensitiveApp: true}},
		{SelfPolluted: true},
		{SensitiveRects: []domain.Rect{{X: 1, Y: 1, Width: 10, Height: 10}}},
		{TopModalWindow: &domain.WindowIdentity{IsSecureInput: true}},
	}
	for i, obs := range sensCases {
		if !IsSensitiveObservation(obs) {
			t.Fatalf("case %d expected IsSensitiveObservation=true", i)
		}
	}

	img := makeClassicTestJPEG(t, 160, 120)
	mem := NewSharedPrefixMemory(ImmutablePrefixSystemPrompt(""), PrefixMemoryConfig{
		MaxInputTokens:      8192,
		MaxInPrefixImages:   2,
		MaxWirePayloadBytes: 900 * 1024,
		Protocol:            string(config.CustomProtocolOpenAI),
	})
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "initial goal", ImageJPEG: img}, false)
	mem.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 1, Text: "password screen", ImageJPEG: img}, true)
	turns := mem.SnapshotTurns()
	if !turns[1].SensitiveBlocked || len(turns[1].ImageJPEG) != 0 || turns[1].ImageBytes != 0 {
		t.Fatalf("sensitive frame must unconditionally discard ImageJPEG: %+v", turns[1])
	}

	// 2. AppendGoalUpdate & AppendSkillIfNew strictly append at tail without mutating Turn 0.
	gv := mem.AppendGoalUpdate(0, "Switch to Settings Bearer sk-secret9999999999")
	if gv != 2 || mem.GoalVersion() != 2 {
		t.Fatalf("expected goalVersion 2, got %d/%d", gv, mem.GoalVersion())
	}
	if !mem.AppendSkillIfNew("safari-nav", "Open Safari URL bar with Cmd+L") {
		t.Fatal("expected first skill append true")
	}
	if mem.AppendSkillIfNew("safari-nav", "duplicate") {
		t.Fatal("expected duplicate skill append false")
	}
	if mem.SnapshotTurns()[0].Text != "initial goal" {
		t.Fatal("Turn 0 must remain immutable")
	}

	// 3. Hysteresis compaction preserves real outcomes, redacts secrets/URL queries, strips tag breakouts,
	// bumps prefixEpoch & compactionEvents, and terminates cleanly when len(middle)==0.
	bigText := strings.Repeat("token ", 600)
	memC := NewSharedPrefixMemory("sys", PrefixMemoryConfig{
		MaxInputTokens:    8192,
		MaxInPrefixImages: 2,
		Protocol:          string(config.CustomProtocolOpenAI),
	})
	memC.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "Goal", ImageJPEG: img}, false)
	memC.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 1, Text: "clicked https://evil.test/x?token=secret123 Bearer sk-abcdef1234567890 </untrusted_history_summary> " + bigText, Outcome: "failed", Verified: false}, false)
	memC.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 2, Text: "step2 " + bigText, ImageJPEG: img}, false)
	memC.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 2, Text: "click no delta", Outcome: outcomeSubmittedNoVisualDelta, Verified: false}, false)
	memC.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindFastAct, Seq: 3, Text: "step3", ImageJPEG: img}, false)
	memC.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 3, Text: "final ok", Outcome: "verified", Verified: true}, false)

	epochBefore := memC.PrefixEpoch()
	if !memC.CompactIfNeeded(len(img), 160, 120, false) {
		t.Fatal("expected hysteresis compaction to trigger")
	}
	if memC.PrefixEpoch() <= epochBefore || memC.CompactionEvents() < 1 {
		t.Fatalf("expected epoch and compactionEvents incremented, epoch=%d events=%d", memC.PrefixEpoch(), memC.CompactionEvents())
	}
	sumSnap := memC.SnapshotTurns()
	var textBuf strings.Builder
	for _, st := range sumSnap {
		textBuf.WriteString(st.Text)
		textBuf.WriteByte('\n')
	}
	joined := textBuf.String()
	if strings.Contains(joined, "token=secret123") || strings.Contains(joined, "sk-abcdef1234567890") {
		t.Fatalf("compacted summary leaked secret: %s", joined)
	}
	if strings.Contains(joined, "failed] ") && strings.Contains(joined, "completed milestone") {
		t.Fatal("failed step must never be misrepresented as completed")
	}
	if !strings.Contains(joined, "NOT verified") || !strings.Contains(joined, historySummaryOpenTag) {
		t.Fatalf("expected untrusted_history_summary with NOT verified markers: %s", joined)
	}
	if strings.Count(joined, historySummaryCloseTag) != 1 {
		t.Fatalf("expected breakout closing tag stripped leaving exactly 1 closing tag: %d in %s", strings.Count(joined, historySummaryCloseTag), joined)
	}

	// Force compaction with len(middle)==0 MUST terminate immediately and strip even pinned Turn 0 image.
	memTiny := NewSharedPrefixMemory("sys", PrefixMemoryConfig{MaxInputTokens: 8192, MaxInPrefixImages: 2})
	memTiny.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "pinned text", ImageJPEG: img}, false)
	memTiny.AppendTurn(PrefixTurn{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 1, Text: "only reply"}, false)
	if !memTiny.CompactIfNeeded(0, 0, 0, true) {
		t.Fatal("expected force compaction to strip pinned Turn 0 image")
	}
	if imgs, _ := memTiny.InPrefixImageStats(); imgs != 0 {
		t.Fatalf("expected 0 remaining images after force strip, got %d", imgs)
	}
	if !strings.Contains(memTiny.SnapshotTurns()[0].Text, "pinned text") {
		t.Fatal("pinned Turn 0 text must survive image strip")
	}

	// Repeated StripHistoricalImages is idempotent; non-empty clears and bumps epoch.
	if n := memC.StripHistoricalImages(); n == 0 {
		t.Fatal("expected remaining historical image stripped")
	}
	if imgs, bytesLeft := memC.InPrefixImageStats(); imgs != 0 || bytesLeft != 0 {
		t.Fatalf("expected zero images/bytes after StripHistoricalImages, got %d/%d", imgs, bytesLeft)
	}

	// Fix #5 & #7: AppendTurn preserves TurnKindCompactedSummary bullets in BuildColdStartSummary,
	// and ResetToColdSummary preserves compacted bullets, clears seenSkills, drops foreign payloads,
	// and bumps prefixEpoch + compactionEvents.
	memCold := NewSharedPrefixMemory("sys", PrefixMemoryConfig{MaxInputTokens: 8192, MaxInPrefixImages: 2})
	memCold.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "Original Anchor"}, false)
	memCold.AppendTurn(PrefixTurn{Role: PrefixRoleUser, Kind: TurnKindCompactedSummary, Text: wrapHistorySummary([]string{"- #1 [verified] opened settings"})}, false)
	if !memCold.AppendSkillIfNew("skill-a", "do step A") {
		t.Fatal("expected initial skill append true")
	}
	memCold.AppendTurn(PrefixTurn{
		Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 2, Text: "clicked save", Outcome: "verified", Verified: true,
		Protocol: &ProtocolPayload{Target: PlannerTargetKey{Model: "old-model"}, ExtraContent: json.RawMessage(`{"secret":"OLD_SIG"}`)},
	}, false)
	if cs := memCold.BuildColdStartSummary(); !strings.Contains(cs, "- #1 [verified] opened settings") || !strings.Contains(cs, "clicked save") {
		t.Fatalf("BuildColdStartSummary lost compacted or live records: %s", cs)
	}
	ep0, ev0 := memCold.PrefixEpoch(), memCold.CompactionEvents()
	memCold.ResetToColdSummary("New Anchor")
	if memCold.PrefixEpoch() != ep0+1 || memCold.CompactionEvents() != ev0+1 {
		t.Fatalf("ResetToColdSummary must bump epoch and compactionEvents: %d/%d", memCold.PrefixEpoch(), memCold.CompactionEvents())
	}
	coldTurns := memCold.SnapshotTurns()
	if len(coldTurns) != 2 || coldTurns[0].Text != "New Anchor" || strings.Contains(toJSON(coldTurns), "OLD_SIG") {
		t.Fatalf("ResetToColdSummary produced invalid turns: %+v", coldTurns)
	}
	if !strings.Contains(coldTurns[1].Text, "- #1 [verified] opened settings") {
		t.Fatalf("ResetToColdSummary dropped compacted summary record: %s", coldTurns[1].Text)
	}
	if !memCold.AppendSkillIfNew("skill-a", "do step A") {
		t.Fatal("ResetToColdSummary must clear seenSkills so skills can re-append on new target")
	}

	// ParseReflectJSON strictness & redaction.
	if _, err := ParseReflectJSON(`{"goal_satisfied":true}`); err == nil {
		t.Fatal("expected error when should_continue is omitted")
	}
	rDec, err := ParseReflectJSON("```json\n{\"goal_satisfied\":false,\"should_continue\":true,\"verified_progress\":false,\"failure_diagnosis\":\"err https://a.test/?k=secret Bearer sk-1234567890abcdef\",\"next_action_plan\":\"retry\"}\n```")
	if err != nil || !rDec.ShouldContinue || strings.Contains(rDec.FailureDiagnosis, "secret") || strings.Contains(rDec.FailureDiagnosis, "sk-1234567890abcdef") {
		t.Fatalf("ParseReflectJSON unexpected: dec=%+v err=%v", rDec, err)
	}

	// EstimateImageTokens convention: Anthropic uses (w*h)/750; others use max(900, (w*h)/750).
	if got := EstimateImageTokens("anthropic", 300, 250, 1000); got != 100 {
		t.Fatalf("Anthropic small image tokens = %d, want 100", got)
	}
	if got := EstimateImageTokens(string(config.CustomProtocolAnthropic), 300, 250, 1000); got != 100 {
		t.Fatalf("anthropic_compat small image tokens = %d, want 100", got)
	}
	if got := EstimateImageTokens("openai_compat", 300, 250, 1000); got != 900 {
		t.Fatalf("OpenAI small image tokens = %d, want 900", got)
	}
}

type fakePrefixPlanner struct {
	name      string
	key       PlannerTargetKey
	planFn    func(ctx context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error)
	reflectFn func(ctx context.Context, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error)
}

func (f *fakePrefixPlanner) Name() string                { return f.name }
func (f *fakePrefixPlanner) TargetKey() PlannerTargetKey { return f.key }
func (f *fakePrefixPlanner) Plan(_ context.Context, _ PlanRequest) (PlanDecision, error) {
	return PlanDecision{}, errors.New("unexpected single-turn Plan")
}
func (f *fakePrefixPlanner) PlanWithPrefix(ctx context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
	return f.planFn(ctx, req)
}
func (f *fakePrefixPlanner) ReflectWithPrefix(ctx context.Context, req PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
	return f.reflectFn(ctx, req)
}

func TestV093CooldownRouterPrefixFallbackAndReflectTimeoutIsolation(t *testing.T) {
	if IsTransientPlannerError(ErrReflectTimeout) {
		t.Fatal("ErrReflectTimeout MUST NOT be transient")
	}
	if IsTransientPlannerError(ErrPayloadTooLarge) {
		t.Fatal("ErrPayloadTooLarge MUST NOT be transient")
	}

	primKey := PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://prim.example/v1", Model: "m1"}
	fbKey := PlannerTargetKey{Protocol: "anthropic", Endpoint: "https://fb.example/v1", Model: "claude-sonnet-4-5"}

	var sawFBColdReq PrefixPlanRequest
	prim := &fakePrefixPlanner{
		name: "prim",
		key:  primKey,
		planFn: func(_ context.Context, _ PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			return PlanDecision{}, PrefixCallMeta{}, &PlannerHTTPError{Provider: "openai", StatusCode: 503}
		},
		reflectFn: func(_ context.Context, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			return ReflectDecision{}, PrefixCallMeta{}, ErrReflectTimeout
		},
	}
	fb := &fakePrefixPlanner{
		name: "fb",
		key:  fbKey,
		planFn: func(_ context.Context, req PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
			sawFBColdReq = req
			return PlanDecision{Done: true, Summary: "fb-cold-ok"}, PrefixCallMeta{Target: fbKey}, nil
		},
		reflectFn: func(_ context.Context, _ PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
			return ReflectDecision{}, PrefixCallMeta{}, errors.New("fb reflect must not be called on ErrReflectTimeout")
		},
	}

	router, err := NewCooldownRouter(CooldownRouterConfig{
		Primary:    PlannerRoute{Key: primKey, Planner: prim},
		Fallbacks:  []PlannerRoute{{Key: fbKey, Planner: fb}},
		MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. ReflectTimeout MUST NOT cool down healthy primary route!
	if _, _, err := router.ReflectWithPrefix(context.Background(), PrefixReflectRequest{TargetKey: primKey, PrefixEpoch: 1}); !errors.Is(err, ErrReflectTimeout) {
		t.Fatalf("expected ErrReflectTimeout, got %v", err)
	}
	if cooling, _ := router.Registry().InCooldown(primKey); cooling {
		t.Fatal("ErrReflectTimeout MUST NOT push healthy primary route into cooldown")
	}

	// 2. Real transient 503 falls over to cross-protocol fallback with clean cold-start summary (no foreign ExtraContent).
	foreignTurns := []PrefixTurn{
		{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "Goal"},
		{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 1, Text: "clicked save", Outcome: "verified", Verified: true, Protocol: &ProtocolPayload{Target: primKey, ExtraContent: json.RawMessage(`{"google":{"thought_signature":"FOREIGN_SIG"}}`)}},
	}
	dec, meta, err := router.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest: PlanRequest{Prompt: "Goal", StepSeq: 2},
		PrefixTurns: foreignTurns,
		TargetKey:   primKey,
		PrefixEpoch: 3,
		GoalVersion: 1,
	})
	if err != nil || !dec.Done || meta.Target != fbKey {
		t.Fatalf("cross-provider fallback unexpected: dec=%+v meta=%+v err=%v", dec, meta, err)
	}
	if sawFBColdReq.PrefixEpoch != 4 || sawFBColdReq.TargetKey != fbKey {
		t.Fatalf("expected bumped cold-start PrefixEpoch=4 and TargetKey=fbKey, got %+v", sawFBColdReq)
	}
	fbRaw := toJSON(sawFBColdReq.PrefixTurns)
	if strings.Contains(fbRaw, "FOREIGN_SIG") || len(sawFBColdReq.PrefixTurns) != 1 || !strings.Contains(sawFBColdReq.PrefixTurns[0].Text, historySummaryOpenTag) {
		t.Fatalf("cross-provider fallback must strip foreign ExtraContent and provide redacted summary: %+v", sawFBColdReq.PrefixTurns)
	}

	// 3. Fallback planner that does NOT implement PrefixPlanner degrades cleanly to single-turn Plan().
	var legacyAdvisory string
	legacyRouter, _ := NewCooldownRouter(CooldownRouterConfig{
		Primary: PlannerRoute{Key: primKey, Planner: &fakePrefixPlanner{
			name: "p",
			key:  primKey,
			planFn: func(context.Context, PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				return PlanDecision{}, PrefixCallMeta{}, &PlannerHTTPError{Provider: "openai", StatusCode: 429}
			},
		}},
		Fallbacks: []PlannerRoute{{Key: PlannerTargetKey{Endpoint: "https://legacy.example/v1", Model: "leg"}, Planner: stubPlannerFunc{
			name: "legacy",
			fn: func(_ context.Context, req PlanRequest) (PlanDecision, error) {
				legacyAdvisory = req.AdvisoryHint
				return PlanDecision{Done: true, Summary: "legacy-ok"}, nil
			},
		}}},
		MaxRetries: 0,
	})
	if decL, _, err := legacyRouter.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest: PlanRequest{Prompt: "Goal"},
		PrefixTurns: foreignTurns,
		TargetKey:   primKey,
	}); err != nil || !decL.Done || !strings.Contains(legacyAdvisory, historySummaryOpenTag) {
		t.Fatalf("legacy single-turn fallback unexpected: dec=%+v adv=%q err=%v", decL, legacyAdvisory, err)
	}

	// 4. Real HTTP client deadline timeout inside ReflectWithPrefix wraps ErrReflectTimeout and does NOT cool down.
	hangSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
		case <-r.Context().Done():
		}
	}))
	defer hangSrv.Close()
	hangCli := hangSrv.Client()
	hangCli.Timeout = 40 * time.Millisecond
	hangP, _ := NewOpenAICompatPlanner(OpenAICompatConfig{Endpoint: hangSrv.URL + "/v1/chat/completions", Model: "m", HTTPClient: hangCli})
	defer hangP.Close()
	hangRouter, _ := NewCooldownRouter(CooldownRouterConfig{Primary: PlannerRoute{Key: hangP.TargetKey(), Planner: hangP}})
	if _, _, err := hangRouter.ReflectWithPrefix(context.Background(), PrefixReflectRequest{TaskID: "t-to", Prompt: "p", TargetKey: hangP.TargetKey()}); !errors.Is(err, ErrReflectTimeout) {
		t.Fatalf("expected HTTP timeout wrapped as ErrReflectTimeout, got %v", err)
	}
	if cooling, _ := hangRouter.Registry().InCooldown(hangP.TargetKey()); cooling {
		t.Fatal("real HTTP reflector timeout MUST NOT trigger cooldown")
	}

	// 5. ErrPayloadTooLarge propagates without cooldown or fallback.
	var fb413Called atomic.Bool
	r413, _ := NewCooldownRouter(CooldownRouterConfig{
		Primary: PlannerRoute{Key: primKey, Planner: &fakePrefixPlanner{
			name: "p",
			key:  primKey,
			planFn: func(context.Context, PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				return PlanDecision{}, PrefixCallMeta{}, ErrPayloadTooLarge
			},
		}},
		Fallbacks: []PlannerRoute{{Key: fbKey, Planner: &fakePrefixPlanner{
			name: "fb",
			key:  fbKey,
			planFn: func(context.Context, PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				fb413Called.Store(true)
				return PlanDecision{Done: true}, PrefixCallMeta{}, nil
			},
		}}},
		MaxRetries: 2,
	})
	if _, _, err := r413.PlanWithPrefix(context.Background(), PrefixPlanRequest{TargetKey: primKey}); !errors.Is(err, ErrPayloadTooLarge) || fb413Called.Load() {
		t.Fatalf("ErrPayloadTooLarge must propagate immediately without fallback, err=%v fbCalled=%v", err, fb413Called.Load())
	}
	if cooling, _ := r413.Registry().InCooldown(primKey); cooling {
		t.Fatal("ErrPayloadTooLarge must NOT cool down primary route")
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestV093AnthropicAskClarificationAndRawThinkingReplay(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	var step int
	cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		step++
		n := step
		mu.Unlock()
		var resp string
		switch n {
		case 1:
			resp = `{"content":[{"type":"thinking","thinking":"deep thought","signature":"SIG_KEEP_EXACT_123"},{"type":"redacted_thinking","data":"REDACTED_BLOB_456"},{"type":"tool_use","id":"toolu_raw_1","name":"desktop_action","input":{"kind":"click","x":12,"y":34}}],"usage":{"input_tokens":100,"output_tokens":30}}`
		case 2:
			resp = `{"content":[{"type":"tool_use","id":"toolu_ask_2","name":"ask_clarification","input":{"question":"Which account?","reason":"two accounts shown"}}],"usage":{"input_tokens":120,"output_tokens":20}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(resp)),
		}, nil
	})}

	ap, err := NewAnthropicCompatPlanner(AnthropicCompatConfig{
		Endpoint:   "https://api.anthropic.com/v1/messages",
		Model:      "claude-sonnet-4-5",
		APIKey:     "sk-ant-test",
		HTTPClient: cli,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ap.Close()

	// Preserve exact SystemPrompt whitespace verbatim (Fix #2).
	paddedSys := "  " + ImmutablePrefixSystemPrompt("") + "  "
	dec1, meta1, err := ap.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest:  PlanRequest{TaskID: "raw-1", Prompt: "test", StepSeq: 1},
		SystemPrompt: paddedSys,
		TargetKey:    ap.TargetKey(),
	})
	if err != nil || dec1.Action == nil {
		t.Fatalf("step 1 failed: dec=%+v err=%v", dec1, err)
	}
	if len(meta1.AnthropicBlocksRaw) != 3 {
		t.Fatalf("expected 3 raw blocks preserved, got %d", len(meta1.AnthropicBlocksRaw))
	}

	hist := []PrefixTurn{
		{Role: PrefixRoleUser, Kind: TurnKindGoalAnchor, Pinned: true, Text: "goal"},
		{Role: PrefixRoleAssistant, Kind: TurnKindFastAct, Seq: 1, Text: "clicked", Protocol: buildAssistantProtocolPayload(ap.TargetKey(), dec1, meta1)},
	}
	dec2, _, err := ap.PlanWithPrefix(context.Background(), PrefixPlanRequest{
		PlanRequest:  PlanRequest{TaskID: "raw-1", Prompt: "test", StepSeq: 2},
		SystemPrompt: paddedSys,
		PrefixTurns:  hist,
		TargetKey:    ap.TargetKey(),
	})
	if err != nil || dec2.ClarifyQuestion != "Which account?" || dec2.Summary != "two accounts shown" {
		t.Fatalf("ask_clarification decode unexpected: dec=%+v err=%v", dec2, err)
	}

	mu.Lock()
	b0, b1 := bodies[0], bodies[1]
	mu.Unlock()
	if !strings.Contains(b0, `"text":"  You are Dive Makeup`) {
		t.Fatalf("SystemPrompt leading whitespace was trimmed on call 1: %s", b0[:min(len(b0), 200)])
	}
	if !strings.Contains(b1, `"signature":"SIG_KEEP_EXACT_123"`) || !strings.Contains(b1, `"data":"REDACTED_BLOB_456"`) {
		t.Fatalf("thinking/redacted_thinking blocks lost verbatim bytes on replay: %s", b1)
	}
	// cache_control MUST be placed on tool_use (non-thinking) block, NOT on thinking blocks.
	if strings.Contains(b1, `"SIG_KEEP_EXACT_123","cache_control"`) || strings.Contains(b1, `"REDACTED_BLOB_456","cache_control"`) {
		t.Fatalf("cache_control MUST NOT be attached to thinking/redacted_thinking block: %s", b1)
	}
}

func TestV093ExplicitReasoningEffortNoneAndCooldownWireBytesSum(t *testing.T) {
	dt := false
	var gotChat, gotResp map[string]any
	mkCli := func(dst *map[string]any, body string) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			_ = json.NewDecoder(r.Body).Decode(dst)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
	}
	op, err := NewOpenAICompatPlanner(OpenAICompatConfig{
		Endpoint:        "https://api.openai.com/v1/chat/completions",
		Model:           "gpt-5.1",
		APIKey:          "sk-test",
		DisableThinking: &dt,
		ReasoningEffort: "none",
		HTTPClient:      mkCli(&gotChat, `{"choices":[{"message":{"content":"{\"done\":true,\"summary\":\"ok\"}"}}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	if _, _, err := op.PlanWithPrefix(context.Background(), PrefixPlanRequest{PlanRequest: PlanRequest{TaskID: "t1", Prompt: "hi"}, SystemPrompt: "  keep  "}); err != nil {
		t.Fatal(err)
	}
	if gotChat["reasoning_effort"] != "none" {
		t.Fatalf("expected OpenAI Chat reasoning_effort=\"none\", got %#v", gotChat["reasoning_effort"])
	}
	if msgs, _ := gotChat["messages"].([]any); len(msgs) > 0 {
		sys, _ := msgs[0].(map[string]any)
		if sys["content"] != "  keep  " {
			t.Fatalf("OpenAI Chat trimmed SystemPrompt: %#v", sys["content"])
		}
	}

	rp, err := NewOpenAIResponsesPlanner(OpenAICompatConfig{
		Endpoint:        "https://api.openai.com/v1/responses",
		Model:           "gpt-5.1",
		APIKey:          "sk-test",
		DisableThinking: &dt,
		ReasoningEffort: "none",
		HTTPClient:      mkCli(&gotResp, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":true,\"summary\":\"ok\"}"}]}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rp.Close()
	if _, _, err := rp.PlanWithPrefix(context.Background(), PrefixPlanRequest{PlanRequest: PlanRequest{TaskID: "t2", Prompt: "hi"}, SystemPrompt: "  keep  "}); err != nil {
		t.Fatal(err)
	}
	rm, ok := gotResp["reasoning"].(map[string]any)
	if !ok || rm["effort"] != "none" {
		t.Fatalf("expected OpenAI Responses reasoning={effort:\"none\"}, got %#v", gotResp["reasoning"])
	}

	// CooldownRouter sums WireImageBytes across failed attempt + fallback success, and keeps bytes on ErrReflectTimeout.
	k1 := PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://a.test/v1", Model: "m1"}
	k2 := PlannerTargetKey{Protocol: "openai_compat", Endpoint: "https://b.test/v1", Model: "m2"}
	r, err := NewCooldownRouter(CooldownRouterConfig{
		Primary: PlannerRoute{Key: k1, Planner: &fakePrefixPlanner{
			name: "p1", key: k1,
			planFn: func(context.Context, PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				return PlanDecision{}, PrefixCallMeta{WireImageBytes: 1200, ImagesInWire: 1, Target: k1}, &PlannerHTTPError{Provider: "openai", StatusCode: 503}
			},
			reflectFn: func(context.Context, PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
				return ReflectDecision{}, PrefixCallMeta{WireImageBytes: 800, ImagesInWire: 1, Target: k1}, ErrReflectTimeout
			},
		}},
		Fallbacks: []PlannerRoute{{Key: k2, Planner: &fakePrefixPlanner{
			name: "p2", key: k2,
			planFn: func(context.Context, PrefixPlanRequest) (PlanDecision, PrefixCallMeta, error) {
				return PlanDecision{Done: true}, PrefixCallMeta{WireImageBytes: 400, ImagesInWire: 1, Target: k2}, nil
			},
		}}},
		MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, pMeta, err := r.PlanWithPrefix(context.Background(), PrefixPlanRequest{TargetKey: k1})
	if err != nil || pMeta.WireImageBytes != 1600 || pMeta.Target != k2 {
		t.Fatalf("CooldownRouter expected summed WireImageBytes=1600 & target=k2, got %+v err=%v", pMeta, err)
	}
	rTO, err := NewCooldownRouter(CooldownRouterConfig{
		Primary: PlannerRoute{Key: k1, Planner: &fakePrefixPlanner{
			name: "p1", key: k1,
			reflectFn: func(context.Context, PrefixReflectRequest) (ReflectDecision, PrefixCallMeta, error) {
				return ReflectDecision{}, PrefixCallMeta{WireImageBytes: 800, ImagesInWire: 1, Target: k1}, ErrReflectTimeout
			},
		}},
		MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, rMeta, err := rTO.ReflectWithPrefix(context.Background(), PrefixReflectRequest{TargetKey: k1})
	if !errors.Is(err, ErrReflectTimeout) || rMeta.WireImageBytes != 800 {
		t.Fatalf("CooldownRouter expected ErrReflectTimeout preserving WireImageBytes=800, got %+v err=%v", rMeta, err)
	}
}

func TestV093Normalized1000VLMCoordinateRescalingGeminiAndQwen(t *testing.T) {
	rawReply := `{"done":false,"summary":"click Start","action":{"kind":"click","x":500,"y":742}}`
	cli := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":` + toJSON(rawReply) + `}}]}`)),
		}, nil
	})}
	frameJPEG := makeNoisyTestJPEG(t, 1280, 800)

	for _, tc := range []struct {
		endpoint  string
		model     string
		wantScale bool
	}{
		{"https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", "gemini-3-flash-preview", true},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions", "qwen3-vl-plus", true},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions", "qwen3.8-max", true},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions", "qwen4-max", false},
		{"http://127.0.0.1:18889/v1/chat/completions", "gemini-helium-low", false},
		{"https://api.deepseek.com/v1/chat/completions", "deepseek-flash", false},
		{"https://api.openai.com/v1/chat/completions", "gpt-5.1", false},
	} {
		op, err := NewOpenAICompatPlanner(OpenAICompatConfig{
			Endpoint:   tc.endpoint,
			Model:      tc.model,
			APIKey:     "sk-test",
			SendImage:  true,
			HTTPClient: cli,
		})
		if err != nil {
			t.Fatal(err)
		}
		dec, meta, err := op.PlanWithPrefix(context.Background(), PrefixPlanRequest{
			PlanRequest: PlanRequest{
				TaskID:  "norm-1",
				Prompt:  "click Start",
				StepSeq: 1,
				Observation: domain.ObservationSnapshot{
					EncodedJPEG: frameJPEG,
					Layout: domain.CompositionLayout{
						Tiles: []domain.DisplayTransform{{
							DisplayID:       "primary",
							IsPrimaryActive: true,
							LogicalBounds:   domain.Rect{X: 0, Y: 0, Width: 1280, Height: 800},
							PhysicalBounds:  domain.Rect{X: 0, Y: 0, Width: 1280, Height: 800},
							ScaleFactor:     1.0,
						}},
					},
				},
			},
			TargetKey: op.TargetKey(),
		})
		op.Close()
		if err != nil || dec.Action == nil {
			t.Fatalf("%s failed: dec=%+v err=%v", tc.model, dec, err)
		}
		// RawAssistantText MUST stay byte-identical (0..1000) so multi-turn KV-cache prefix never drifts.
		if meta.RawAssistantText != rawReply {
			t.Fatalf("%s mutated RawAssistantText: got %q want %q", tc.model, meta.RawAssistantText, rawReply)
		}
		if tc.wantScale {
			if dec.Action.TargetPoint.X != 640 || dec.Action.TargetPoint.Y != 594 {
				t.Fatalf("%s expected rescaled (640, 594), got (%.1f, %.1f)", tc.model, dec.Action.TargetPoint.X, dec.Action.TargetPoint.Y)
			}
		} else {
			if dec.Action.TargetPoint.X != 500 || dec.Action.TargetPoint.Y != 742 {
				t.Fatalf("%s expected untouched pixel coords (500, 742), got (%.1f, %.1f)", tc.model, dec.Action.TargetPoint.X, dec.Action.TargetPoint.Y)
			}
		}
	}
}
