package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
)

func TestSelfCheckCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"self-check"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("self-check exited %d: stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "PASS") {
		t.Fatalf("unexpected self-check output: %s", out.String())
	}
}

func TestCapabilitiesJSONCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"capabilities", "--json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("capabilities --json exited %d: stderr=%s", code, errBuf.String())
	}
	var payload struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON from capabilities --json: %v", err)
	}
	if len(payload.Tasks) != 13 {
		t.Fatalf("expected 13 tasks, got %d", len(payload.Tasks))
	}
}

func TestUnknownSubcommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"nope"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit code 2, got %d", code)
	}
}

func TestEvalScriptIsolatedConfigValid(t *testing.T) {
	scriptPath := filepath.Join("..", "..", "scripts", "eval_skydive_arena.sh")
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}
	script := strings.ReplaceAll(string(data), "\r\n", "\n")
	const startMarker = `cat >"$ISOLATED_CFG" <<'JSON'` + "\n"
	const endMarker = "\nJSON\n"
	startIdx := strings.Index(script, startMarker)
	if startIdx < 0 {
		t.Fatalf("isolated config heredoc start marker not found in %s", scriptPath)
	}
	rest := script[startIdx+len(startMarker):]
	endIdx := strings.Index(rest, endMarker)
	if endIdx < 0 {
		t.Fatalf("isolated config heredoc end marker not found in %s", scriptPath)
	}
	rawCfg := []byte(rest[:endIdx])

	strictCfg, err := config.ParseStrictJSON(rawCfg)
	if err != nil {
		t.Fatalf("isolated config failed ParseStrictJSON: %v\nJSON:\n%s", err, string(rawCfg))
	}
	storeCfg, ignored, err := config.ParseStoreJSON(rawCfg)
	if err != nil {
		t.Fatalf("isolated config failed ParseStoreJSON: %v\nJSON:\n%s", err, string(rawCfg))
	}
	if len(ignored) != 0 {
		t.Fatalf("isolated config contained ignored unknown fields: %v", ignored)
	}

	tmpCfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(tmpCfgPath, rawCfg, 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	store, err := config.NewStore(tmpCfgPath)
	if err != nil {
		t.Fatalf("config.NewStore: %v", err)
	}
	res, err := store.Load()
	if err != nil {
		t.Fatalf("store.Load failed: %v", err)
	}
	if res.RecoveredFromCorrupt {
		t.Fatalf("store.Load recovered isolated config as corrupt: %s", res.RecoveryReason)
	}
	if len(res.IgnoredUnknownFields) != 0 {
		t.Fatalf("store.Load ignored unknown fields: %v", res.IgnoredUnknownFields)
	}

	for _, tc := range []struct {
		name string
		cfg  config.Config
	}{
		{"strict", strictCfg},
		{"store_parse", storeCfg},
		{"store_load", res.Config},
	} {
		if tc.cfg.SchemaVersion != config.CurrentSchemaVersion {
			t.Fatalf("%s: expected schema_version=%d, got %d", tc.name, config.CurrentSchemaVersion, tc.cfg.SchemaVersion)
		}
		if tc.cfg.Execution.StartupMode != config.ExecutionModeApproval {
			t.Fatalf("%s: expected execution.startup_mode=approval, got %q", tc.name, tc.cfg.Execution.StartupMode)
		}
		if tc.cfg.Execution.ApprovalTier != config.ApprovalPolicyStandard {
			t.Fatalf("%s: expected execution.approval_tier=standard, got %q", tc.name, tc.cfg.Execution.ApprovalTier)
		}
		if tc.cfg.Planner.ConversationMode != config.PlannerConversationPrefixCache {
			t.Fatalf("%s: expected planner.conversation_mode=prefix_cache, got %q", tc.name, tc.cfg.Planner.ConversationMode)
		}
		if tc.cfg.Planner.ReflectMode != config.PlannerReflectSmart {
			t.Fatalf("%s: expected planner.reflect_mode=smart, got %q", tc.name, tc.cfg.Planner.ReflectMode)
		}
		if tc.cfg.Planner.MaxInPrefixImages != 2 {
			t.Fatalf("%s: expected planner.max_in_prefix_images=2, got %d", tc.name, tc.cfg.Planner.MaxInPrefixImages)
		}
	}
}
