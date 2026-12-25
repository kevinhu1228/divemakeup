package main

import (
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
)

func TestV093ClassicProviderFlagHelpMentionsOpenAIResponses(t *testing.T) {
	for _, want := range []string{"openai", "openai_responses", "anthropic"} {
		if !strings.Contains(classicProviderFlagHelp, want) {
			t.Fatalf("classicProviderFlagHelp %q missing %q", classicProviderFlagHelp, want)
		}
	}
}

func TestV093ResolveClassicPrefixOptions(t *testing.T) {
	pCfg := config.PlannerConfig{
		ConversationMode:  config.PlannerConversationSingleTurn,
		ReflectMode:       config.PlannerReflectAlways,
		MaxInPrefixImages: 4,
	}

	// Empty CLI flags fall back to persisted PlannerConfig.
	cm, rm, mi, err := resolveClassicPrefixOptions(classicPrefixCLIOpts{}, pCfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cm != config.PlannerConversationSingleTurn || rm != config.PlannerReflectAlways || mi != 4 {
		t.Fatalf("unexpected fallback values: %q %q %d", cm, rm, mi)
	}

	// Explicit valid CLI overrides take precedence.
	cm, rm, mi, err = resolveClassicPrefixOptions(classicPrefixCLIOpts{
		ConversationMode: "PREFIX_CACHE",
		ReflectMode:      "OFF",
		MaxPrefixImages:  6,
	}, pCfg)
	if err != nil {
		t.Fatalf("unexpected override error: %v", err)
	}
	if cm != config.PlannerConversationPrefixCache || rm != config.PlannerReflectOff || mi != 6 {
		t.Fatalf("unexpected override values: %q %q %d", cm, rm, mi)
	}

	// Invalid CLI values fail closed.
	badCases := []struct {
		name string
		opts classicPrefixCLIOpts
	}{
		{"bad_conversation_mode", classicPrefixCLIOpts{ConversationMode: "sliding"}},
		{"bad_reflect_mode", classicPrefixCLIOpts{ReflectMode: "maybe"}},
		{"negative_max_images", classicPrefixCLIOpts{MaxPrefixImages: -1}},
		{"oversized_max_images", classicPrefixCLIOpts{MaxPrefixImages: 7}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := resolveClassicPrefixOptions(tc.opts, pCfg); err == nil {
				t.Fatalf("expected error for %+v", tc.opts)
			}
		})
	}
}

func TestV093ResolveClassicThinkingOptions(t *testing.T) {
	// Default/unset preserves nil (Classic default DisableThinking=true).
	cfg := config.DefaultConfig()
	dt, effort := resolveClassicThinkingOptions(cfg)
	if dt != nil || effort != "" {
		t.Fatalf("expected (nil, \"\"), got (%v, %q)", dt, effort)
	}

	// Planner.Enabled=true honors Planner.DisableThinking=true.
	cfg.Planner.Enabled = true
	cfg.Planner.DisableThinking = true
	cfg.Planner.ReasoningEffort = "high"
	dt, effort = resolveClassicThinkingOptions(cfg)
	if dt == nil || !*dt || effort != "" {
		t.Fatalf("expected (true, \"\"), got (%v, %q)", dt, effort)
	}

	// Planner.ReasoningEffort="none" keeps DisableThinking=false and forwards explicit "none".
	cfg.Planner.DisableThinking = false
	cfg.Planner.ReasoningEffort = "NONE"
	dt, effort = resolveClassicThinkingOptions(cfg)
	if dt == nil || *dt || effort != "none" {
		t.Fatalf("expected (false, \"none\"), got (%v, %q)", dt, effort)
	}

	// Planner.ReasoningEffort="low" enables thinking with effort="low".
	cfg.Planner.ReasoningEffort = "low"
	dt, effort = resolveClassicThinkingOptions(cfg)
	if dt == nil || *dt || effort != "low" {
		t.Fatalf("expected (false, \"low\"), got (%v, %q)", dt, effort)
	}

	// Planner.Enabled=false falls back to Provider settings.
	cfg.Planner.Enabled = false
	cfg.Provider.ReasoningEffort = "medium"
	dt, effort = resolveClassicThinkingOptions(cfg)
	if dt == nil || *dt || effort != "medium" {
		t.Fatalf("expected (false, \"medium\"), got (%v, %q)", dt, effort)
	}
}
