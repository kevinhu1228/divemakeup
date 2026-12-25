package config

import "testing"

func TestIsOpenAIMaxCompletionTokensModel(t *testing.T) {
	cases := []struct {
		model string
		want  bool
	}{
		{"gpt-6.1-terra", true},
		{"openai/gpt-6.1-terra", true},
		{"  OPENAI/GPT-6.1-Terra  ", true},
		{"gpt-6", true},
		{"gpt-5", true},
		{"gpt-5.2", true},
		{"openai/gpt-5-mini", true},
		{"o1", true},
		{"o1-mini", true},
		{"o3", true},
		{"o3-mini", true},
		{"openai/o3-mini", true},
		{"o4-mini", true},
		{"openai/o4-mini", true},
		{"gpt-4o", false},
		{"gpt-4.1", false},
		{"openai/gpt-4o", false},
		{"qwen2.5-vl", false},
		{"qwen3-vl:4b", false},
		{"deepseek-v4.1-flash", false},
		{"o4", false},
		{"", false},
		{"   ", false},
	}
	for _, tc := range cases {
		if got := IsOpenAIMaxCompletionTokensModel(tc.model); got != tc.want {
			t.Errorf("IsOpenAIMaxCompletionTokensModel(%q) = %v, want %v", tc.model, got, tc.want)
		}
	}
}

func TestApplyOpenAICompatModelParams(t *testing.T) {
	// nil payload returns false.
	if ApplyOpenAICompatModelParams(nil, "https://api.openai.com/v1/chat/completions", "gpt-6.1-terra", 1024, true) {
		t.Fatal("expected nil payload to return false")
	}

	// Non-matching model leaves payload untouched.
	p4o := map[string]any{"model": "gpt-4o", "max_tokens": 512, "temperature": 0}
	if ApplyOpenAICompatModelParams(p4o, "https://api.openai.com/v1/chat/completions", "gpt-4o", 512, true) {
		t.Fatal("expected gpt-4o to return false")
	}
	if p4o["max_tokens"] != 512 || p4o["temperature"] != 0 {
		t.Fatalf("expected gpt-4o payload unchanged, got %+v", p4o)
	}
	if _, has := p4o["max_completion_tokens"]; has {
		t.Fatalf("unexpected max_completion_tokens on gpt-4o: %+v", p4o)
	}

	// gpt-6.1-terra with hasTools=true sets max_completion_tokens, deletes max_tokens/temperature, and sets reasoning_effort=none.
	p6Tools := map[string]any{"model": "gpt-6.1-terra", "max_tokens": 2048, "temperature": 0}
	if !ApplyOpenAICompatModelParams(p6Tools, "https://proxy.example/v1/chat/completions", "gpt-6.1-terra", 2048, true) {
		t.Fatal("expected gpt-6.1-terra to return true")
	}
	if _, has := p6Tools["max_tokens"]; has {
		t.Fatalf("expected max_tokens removed, got %+v", p6Tools)
	}
	if _, has := p6Tools["temperature"]; has {
		t.Fatalf("expected temperature removed, got %+v", p6Tools)
	}
	if p6Tools["max_completion_tokens"] != 2048 {
		t.Fatalf("max_completion_tokens = %v, want 2048", p6Tools["max_completion_tokens"])
	}
	if p6Tools["reasoning_effort"] != "none" {
		t.Fatalf("reasoning_effort = %v, want none", p6Tools["reasoning_effort"])
	}

	// openai/gpt-6.1-terra with existing reasoning_effort preserves caller value.
	p6Preset := map[string]any{"model": "openai/gpt-6.1-terra", "max_tokens": 1024, "temperature": 0, "reasoning_effort": "low"}
	if !ApplyOpenAICompatModelParams(p6Preset, "https://openrouter.ai/api/v1/chat/completions", "openai/gpt-6.1-terra", 1024, true) {
		t.Fatal("expected openai/gpt-6.1-terra to return true")
	}
	if p6Preset["reasoning_effort"] != "low" {
		t.Fatalf("expected existing reasoning_effort=low preserved, got %v", p6Preset["reasoning_effort"])
	}

	// gpt-6.1-terra with hasTools=false does NOT set reasoning_effort.
	p6NoTools := map[string]any{"model": "gpt-6.1-terra", "max_tokens": 1024, "temperature": 0}
	if !ApplyOpenAICompatModelParams(p6NoTools, "https://api.openai.com/v1/chat/completions", "gpt-6.1-terra", 1024, false) {
		t.Fatal("expected gpt-6.1-terra (hasTools=false) to return true")
	}
	if _, has := p6NoTools["reasoning_effort"]; has {
		t.Fatalf("did not expect reasoning_effort when hasTools=false, got %+v", p6NoTools)
	}

	// gpt-5 with hasTools=true does NOT inject reasoning_effort="none".
	p5 := map[string]any{"model": "gpt-5", "max_tokens": 1024, "temperature": 0}
	if !ApplyOpenAICompatModelParams(p5, "https://api.openai.com/v1/chat/completions", "gpt-5", 1024, true) {
		t.Fatal("expected gpt-5 to return true")
	}
	if p5["max_completion_tokens"] != 1024 {
		t.Fatalf("gpt-5 max_completion_tokens = %v, want 1024", p5["max_completion_tokens"])
	}
	if _, has := p5["reasoning_effort"]; has {
		t.Fatalf("did not expect reasoning_effort injected for gpt-5, got %+v", p5)
	}

	// maxTokens <= 0 deletes max_tokens and temperature without writing max_completion_tokens.
	pZero := map[string]any{"model": "o3-mini", "max_tokens": 100, "temperature": 0}
	if !ApplyOpenAICompatModelParams(pZero, "https://api.openai.com/v1/chat/completions", "o3-mini", 0, false) {
		t.Fatal("expected o3-mini to return true")
	}
	if _, has := pZero["max_tokens"]; has {
		t.Fatalf("expected max_tokens deleted, got %+v", pZero)
	}
	if _, has := pZero["max_completion_tokens"]; has {
		t.Fatalf("did not expect max_completion_tokens when maxTokens<=0, got %+v", pZero)
	}
	if _, has := pZero["temperature"]; has {
		t.Fatalf("expected temperature deleted, got %+v", pZero)
	}
}
