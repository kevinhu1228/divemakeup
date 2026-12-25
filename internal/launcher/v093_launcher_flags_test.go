package launcher

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
)

func TestV093BuildExecTaskArgsForwardsPrefixReflectFlags(t *testing.T) {
	params := execTaskLaunchParams{
		taskID:     "task-v093",
		shareMode:  "follow_active",
		maxSteps:   12,
		displayIDs: []string{"disp-1"},
	}
	got := buildExecTaskArgs(params, "/tmp/cfg.json", "zh", config.PlannerConversationSingleTurn, config.PlannerReflectAlways, 4, "10,20")
	want := []string{
		"-stdin-bootstrap",
		"-classic-task-id", "task-v093",
		"-classic-share-mode", "follow_active",
		"-classic-max-steps", "12",
		"-classic-conversation-mode", "single_turn",
		"-classic-reflect-mode", "always",
		"-classic-max-prefix-images", "4",
		"-config", "/tmp/cfg.json",
		"-classic-ui-lang", "zh",
		"-classic-display-ids", "disp-1",
		"-classic-exclude-pids", "10,20",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildExecTaskArgs mismatch:\n got: %v\nwant: %v", got, want)
	}
}

func TestV093ConfiguredPlannerRuntimeArgsReadsConfigAndDefaultsSafely(t *testing.T) {
	dir := t.TempDir()
	missingPath := filepath.Join(dir, "missing.json")
	oMissing := &Orchestrator{configPath: missingPath}
	cm, rm, mi := oMissing.configuredPlannerRuntimeArgs()
	if cm != config.PlannerConversationPrefixCache || rm != config.PlannerReflectSmart || mi != config.DefaultPlannerMaxInPrefixImages {
		t.Fatalf("unexpected missing-config defaults: %q %q %d", cm, rm, mi)
	}
	if _, err := os.Stat(missingPath); !os.IsNotExist(err) {
		t.Fatalf("configuredPlannerRuntimeArgs must not create missing config file, stat err=%v", err)
	}

	cfgPath := filepath.Join(dir, "config.json")
	cs, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("config.NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Planner.ConversationMode = config.PlannerConversationSingleTurn
	cfg.Planner.ReflectMode = config.PlannerReflectOff
	cfg.Planner.MaxInPrefixImages = 5
	if err := cs.Save(cfg); err != nil {
		t.Fatalf("cs.Save: %v", err)
	}
	o := &Orchestrator{configPath: cfgPath}
	cm, rm, mi = o.configuredPlannerRuntimeArgs()
	if cm != config.PlannerConversationSingleTurn || rm != config.PlannerReflectOff || mi != 5 {
		t.Fatalf("unexpected loaded planner args: %q %q %d", cm, rm, mi)
	}
}
