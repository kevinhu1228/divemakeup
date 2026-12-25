package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestV093PlannerPrefixAndReflectConfig(t *testing.T) {
	// Legacy JSON without new fields remains 100% compatible and uses safe defaults.
	legacy := `{"schema_version":1,"provider":{"active":"mock","qwen_region":"cn","qwen_model":"qwen-omni-turbo","gemini_model":"gemini-2.5-flash"},"planner":{"enabled":true,"protocol":"openai_compat","base_url":"https://api.deepseek.com/v1","model":"deepseek-chat"},"share":{"default_share_mode":1,"authorized_display_ids":null},"audio":{"mic_enabled":true,"max_toggle_ptt_duration_sec":30},"privacy":{"protect_terminals":true,"max_jpeg_bytes":524288},"budget":{"max_session_minutes":60,"soft_cost_warning_usd":1,"hard_cost_limit_usd":5},"ui":{"language":"system","theme":"light"}}`
	var cfg Config
	if err := json.Unmarshal([]byte(legacy), &cfg); err != nil {
		t.Fatalf("unmarshal legacy config: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("legacy config Validate() failed: %v", err)
	}
	if got := cfg.Planner.EffectiveConversationMode(); got != PlannerConversationPrefixCache {
		t.Fatalf("EffectiveConversationMode() = %q, want %q", got, PlannerConversationPrefixCache)
	}
	if got := cfg.Planner.EffectiveReflectMode(); got != PlannerReflectSmart {
		t.Fatalf("EffectiveReflectMode() = %q, want %q", got, PlannerReflectSmart)
	}
	if got := cfg.Planner.EffectiveMaxInPrefixImages(); got != DefaultPlannerMaxInPrefixImages {
		t.Fatalf("EffectiveMaxInPrefixImages() = %d, want %d", got, DefaultPlannerMaxInPrefixImages)
	}

	// Explicit valid values validate and clone cleanly by value.
	cfg2 := DefaultConfig()
	cfg2.Planner.ConversationMode = PlannerConversationSingleTurn
	cfg2.Planner.ReflectMode = PlannerReflectAlways
	cfg2.Planner.MaxInPrefixImages = 4
	if err := cfg2.Validate(); err != nil {
		t.Fatalf("valid v093 config Validate() failed: %v", err)
	}
	cloned := cfg2.Clone()
	cloned.Planner.ConversationMode = PlannerConversationPrefixCache
	cloned.Planner.ReflectMode = PlannerReflectOff
	cloned.Planner.MaxInPrefixImages = 6
	if cfg2.Planner.ConversationMode != PlannerConversationSingleTurn ||
		cfg2.Planner.ReflectMode != PlannerReflectAlways ||
		cfg2.Planner.MaxInPrefixImages != 4 {
		t.Fatalf("Clone() did not isolate PlannerConfig value fields: orig=%+v cloned=%+v", cfg2.Planner, cloned.Planner)
	}

	// Case-insensitive valid enums and upper/lower valid bounds.
	cfg3 := DefaultConfig()
	cfg3.Planner.ConversationMode = "PREFIX_CACHE"
	cfg3.Planner.ReflectMode = "OFF"
	cfg3.Planner.MaxInPrefixImages = 1
	if err := cfg3.Validate(); err != nil {
		t.Fatalf("expected valid case-insensitive enums and MaxInPrefixImages=1, got %v", err)
	}
	if cfg3.Planner.EffectiveConversationMode() != PlannerConversationPrefixCache ||
		cfg3.Planner.EffectiveReflectMode() != PlannerReflectOff ||
		cfg3.Planner.EffectiveMaxInPrefixImages() != 1 {
		t.Fatalf("unexpected effective values: %+v", cfg3.Planner)
	}

	// Invalid enum values and out-of-range MaxInPrefixImages must fail Validate().
	badCases := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"bad_conversation_mode", func(c *Config) { c.Planner.ConversationMode = "sliding_window" }, "conversation_mode"},
		{"bad_reflect_mode", func(c *Config) { c.Planner.ReflectMode = "never" }, "reflect_mode"},
		{"neg_max_in_prefix_images", func(c *Config) { c.Planner.MaxInPrefixImages = -1 }, "max_in_prefix_images"},
		{"high_max_in_prefix_images", func(c *Config) { c.Planner.MaxInPrefixImages = 7 }, "max_in_prefix_images"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			c := DefaultConfig()
			tc.mutate(&c)
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}

	// Unrecognized values fail closed in Effective* helpers if Validate was bypassed.
	raw := PlannerConfig{ConversationMode: "bogus", ReflectMode: "bogus", MaxInPrefixImages: 99}
	if got := raw.EffectiveConversationMode(); got != PlannerConversationSingleTurn {
		t.Fatalf("unknown ConversationMode effective = %q, want %q", got, PlannerConversationSingleTurn)
	}
	if got := raw.EffectiveReflectMode(); got != PlannerReflectOff {
		t.Fatalf("unknown ReflectMode effective = %q, want %q", got, PlannerReflectOff)
	}
	if got := raw.EffectiveMaxInPrefixImages(); got != MaxPlannerInPrefixImagesCeiling {
		t.Fatalf("oversized MaxInPrefixImages effective = %d, want %d", got, MaxPlannerInPrefixImagesCeiling)
	}
}
