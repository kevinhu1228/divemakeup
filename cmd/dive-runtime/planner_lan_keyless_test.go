package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/classic"
)

func TestResolveClassicPlannerKeylessLAN(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.Planner.Enabled = true
	cfg.Planner.Protocol = config.CustomProtocolOpenAI
	cfg.Planner.BaseURL = "http://192.168.1.50:11434/v1"
	cfg.Planner.Model = "qwen3:8b"
	cfg.Privacy.AllowLANPlaintextHTTP = true

	st, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := st.Save(cfg); err != nil {
		t.Fatalf("Save config: %v", err)
	}

	resolved, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath: cfgPath,
		Secrets:    config.NewMemorySecretStore(),
	})
	if err != nil {
		t.Fatalf("expected keyless RFC1918 LAN planner to resolve, got err=%v", err)
	}
	if len(resolved.APIKey) != 0 || resolved.Endpoint != "http://192.168.1.50:11434/v1/chat/completions" {
		t.Fatalf("unexpected resolved LAN planner: %+v", resolved)
	}

	// Reject when AllowLANPlaintextHTTP=false.
	cfg.Privacy.AllowLANPlaintextHTTP = false
	if err := st.Save(cfg); err == nil {
		// If store accepted it (shouldn't), resolver still fails closed.
		if _, _, rErr := resolveClassicPlannerSettings(classicPlannerResolveOpts{
			ConfigPath: cfgPath,
			Secrets:    config.NewMemorySecretStore(),
		}); rErr == nil {
			t.Fatal("expected RFC1918 HTTP planner rejected when AllowLANPlaintextHTTP=false")
		}
	}

	// Public HTTP rejected even when AllowLANPlaintextHTTP=true via CLI override.
	cfg.Privacy.AllowLANPlaintextHTTP = true
	if err := st.Save(cfg); err != nil {
		t.Fatalf("Save LAN config: %v", err)
	}
	// Write a valid dummy config without secrets and test CLI override to public HTTP fails.
	if _, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath:   cfgPath,
		FlagEndpoint: "http://8.8.8.8:11434/v1",
		FlagModel:    "qwen3:8b",
		Secrets:      config.NewMemorySecretStore(),
	}); err == nil {
		t.Fatal("expected public HTTP CLI override rejected without API key")
	}
	_ = os.Remove(cfgPath)
}

func TestCLIBridgePromptIncludesRedactedUserInstructions(t *testing.T) {
	secret := "sk-proj-1234567890abcdefghijklmnop"
	prompt := buildCLIBridgePlanPromptWithInstructions(classic.PlanRequest{
		TaskID:  "task-cli",
		Prompt:  "Open calculator",
		StepSeq: 1,
		Observation: domain.ObservationSnapshot{
			ActiveWindow: domain.WindowIdentity{WindowID: "w1", Title: "Desktop"},
		},
	}, "Always use keyboard shortcuts. key="+secret)
	if !strings.Contains(prompt, "<user_preferences>") || !strings.Contains(prompt, "Always use keyboard shortcuts.") {
		t.Fatalf("CLI bridge prompt missing user_preferences: %s", prompt)
	}
	if strings.Contains(prompt, secret) {
		t.Fatalf("CLI bridge prompt leaked raw secret: %s", prompt)
	}
}
